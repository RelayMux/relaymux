package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/guardrails"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
)

const maxInferenceBodyBytes = 20 << 20 // 20 MiB

func (s *Server) handleDataModels(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	models, err := s.fullStore.ListModels(r.Context(), true)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	data := make([]map[string]any, 0, len(models))
	for _, m := range models {
		if !auth.CheckModelAccess(m, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
			continue
		}
		entry := map[string]any{
			"id":       m.ID,
			"object":   "model",
			"created":  m.CreatedAt.Unix(),
			"owned_by": "relaymux",
			"modality": m.Modality,
		}
		if caps := domain.PublicModelCapabilities(m.CapabilitiesJSON); len(caps) > 0 {
			entry["capabilities"] = caps
		}
		data = append(data, entry)
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   data,
	})
}

func (s *Server) handleDataUsage(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	epoch, err := s.fullStore.LedgerCurrency(r.Context())
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	bal, err := s.ledger.BalanceSummary(r.Context(), ac.User.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	records, err := s.fullStore.ListUsageRecords(r.Context(), ac.User.ID, limit)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	// Preserve the legacy key set without exposing private routing identifiers.
	if epoch.BatchID != "" {
		for _, value := range []*int64{&bal.BalanceMicro, &bal.HeldMicro, &bal.DebtMicro} {
			*value, err = pricing.ProjectLegacyAmount(*value, epoch.RatePPM)
			if err != nil {
				writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
				return
			}
		}
		w.Header().Set("X-RelayMux-Compatibility-Currency", "CNY")
		w.Header().Set("X-RelayMux-Migration-Batch", epoch.BatchID)
	}
	for i := range records {
		currency, err := epoch.EventCurrency(records[i].LedgerGeneration)
		if err == nil && epoch.BatchID != "" && currency == domain.USD {
			err = pricing.ProjectLegacyUsage(&records[i], epoch.RatePPM)
		}
		if err != nil {
			writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
			return
		}
		records[i].ProviderID, records[i].RouteID = "", ""
		records[i].UpstreamModel = records[i].ModelID
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeJSON(w, http.StatusOK, map[string]any{
		"balance_micro": bal.BalanceMicro,
		"held_micro":    bal.HeldMicro,
		"debt_micro":    bal.DebtMicro,
		"records":       records,
	})
}

func (s *Server) handleOpenAIChat(w http.ResponseWriter, r *http.Request) {
	s.handleInference(w, r, domain.ProtocolOpenAIChat, "", false)
}

func (s *Server) handleOpenAIResponses(w http.ResponseWriter, r *http.Request) {
	s.handleInference(w, r, domain.ProtocolOpenAIResponses, "", false)
}

func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	s.handleInference(w, r, domain.ProtocolAnthropic, "", false)
}

func (s *Server) handleGeminiModels(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	// Pre-routing keyless 401 probe guard executes BEFORE parsing path model!
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolGemini, err, reqID)
		return
	}
	spec := strings.TrimPrefix(r.URL.Path, "/v1beta/models/")
	modelID, action, ok := strings.Cut(spec, ":")
	if !ok || strings.TrimSpace(modelID) == "" {
		writeProtocolError(w, domain.ProtocolGemini, http.StatusBadRequest, "invalid_request", "expected /v1beta/models/{model}:{action}", reqID)
		return
	}
	switch action {
	case "generateContent":
		s.handleInferenceWithAuth(w, r, ac, reqID, domain.ProtocolGemini, modelID, false, "")
	case "streamGenerateContent":
		s.handleInferenceWithAuth(w, r, ac, reqID, domain.ProtocolGemini, modelID, true, "")
	case "embedContent":
		s.handleInferenceWithAuth(w, r, ac, reqID, domain.ProtocolGemini, modelID, false, domain.OpEmbedContent)
	case "batchEmbedContents":
		s.handleInferenceWithAuth(w, r, ac, reqID, domain.ProtocolGemini, modelID, false, domain.OpBatchEmbed)
	default:
		writeProtocolError(w, domain.ProtocolGemini, http.StatusBadRequest, "unsupported_protocol", "unsupported gemini action "+action, reqID)
	}
}

func (s *Server) handleInference(w http.ResponseWriter, r *http.Request, clientProto domain.ProtocolType, pathModel string, pathStream bool) {
	s.handleInferenceOperation(w, r, clientProto, pathModel, pathStream, "")
}

func (s *Server) handleInferenceOperation(w http.ResponseWriter, r *http.Request, clientProto domain.ProtocolType, pathModel string, pathStream bool, op domain.OutboundOperation) {
	reqID := newRequestID()

	// 1. Keyless 401 probe guard (before catalog lookup or routing).
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	s.handleInferenceWithAuth(w, r, ac, reqID, clientProto, pathModel, pathStream, op)
}

func (s *Server) handleInferenceWithAuth(w http.ResponseWriter, r *http.Request, ac auth.AuthContext, reqID string, clientProto domain.ProtocolType, pathModel string, pathStream bool, op domain.OutboundOperation) {
	startedAt := time.Now()

	// 2. Bounded request body read and canonical request decode.
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxInferenceBodyBytes+1))
	_ = r.Body.Close()
	if err != nil || len(rawBody) == 0 {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", "request body is empty or unreadable", reqID)
		return
	}
	if len(rawBody) > maxInferenceBodyBytes {
		s.runtimeOps.RecordRequestOutcome(http.StatusRequestEntityTooLarge, 0)
		writeProtocolError(w, clientProto, http.StatusRequestEntityTooLarge, "invalid_request", "request body exceeds size limit", reqID)
		return
	}
	var canonReq protocol.CanonicalRequest
	if op != "" {
		canonReq, err = protocol.DecodeEmbeddingRequest(rawBody, pathModel, op)
	} else {
		canonReq, err = protocol.DecodeRequest(clientProto, rawBody, pathModel, pathStream)
	}
	if errors.Is(err, domain.ErrUnsupportedProtocol) || errors.Is(err, domain.ErrInvalidConfig) {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	if err != nil || canonReq.Model == "" {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", "valid JSON body with model is required", reqID)
		return
	}

	// 3. Model lookup (exact-first + controlled -nothinking suffix) & AccessTier ∩ KeyScope enforcement.
	model, requestedModel, forceNoThinking, ok := s.resolveInferenceModelAndReasoning(r.Context(), &canonReq, op)
	if !ok {
		s.runtimeOps.RecordRequestOutcome(http.StatusNotFound, 0)
		writeProtocolError(w, clientProto, http.StatusNotFound, "model_not_found", "requested model is not available", reqID)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		s.runtimeOps.RecordRequestOutcome(http.StatusForbidden, 0)
		writeProtocolError(w, clientProto, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model", reqID)
		return
	}
	protocol.ApplyModelReasoningPolicy(&canonReq, model.CapabilitiesJSON, forceNoThinking)

	estInputTokens := ledger.EstimateRequestInputTokens(canonReq.RawBodyMap, len(rawBody))
	if canonReq.Embedding != nil {
		estInputTokens = canonReq.Embedding.EstimateInputTokens()
	}

	// 4. Multi-layer model/tier/key rate & concurrency limits with bounded wait queue.
	lease, modelPolicy, remainingWaitBudget, err := s.acquireModelRateLimit(r.Context(), ac, model, estInputTokens)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	defer lease.Release()

	// 4b. Pre-dispatch content guardrails hook (default off; respects tier/model exemptions).
	grCfg, err := s.fullStore.GuardrailsSettingsWithSecret(r.Context(), true)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	grCtx := guardrails.EvalContext{TierSlug: ac.Limits.TierSlug, ModelID: model.ID, RequestID: reqID}
	if err := s.guardrails.CheckPreWithContext(r.Context(), grCfg, grCtx, canonReq); err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, clientProto, err, reqID)
		return
	}

	prices, err := s.prices(r.Context(), model)
	if err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	// 5. Model-First route selection (zone, failover/weighted, sticky, circuit-breaker).
	candidates, seeds, sessionHash, err := s.inferenceRoutes(r, model, canonReq, ac.Key.ID, prices)
	if err != nil {
		s.recordEarlyStatusFailure(r.Context(), model, reqID, err)
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, clientProto, err, reqID)
		return
	}

	// 6. Dynamic pre-hold calculation & atomic CAS Hold (lock matched request spec on admission).
	reqOpts := pricing.ExtractRequestOptions(canonReq.RawBodyMap)
	book, err := prices.Retail.Select(reqOpts)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	holdMicro, err := ledger.ComputeDynamicHoldMicro(model, book, canonReq.RawBodyMap, estInputTokens, s.ledger.HoldConfig())
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	estOutputTokens := ledger.EstimateHoldOutputTokens(model, canonReq.RawBodyMap, s.ledger.HoldConfig())
	requestedUnits := ledger.ExtractRequestedCount(canonReq.RawBodyMap)
	snapshot, err := prices.RetailSnapshot(book)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	claim, err := store.NewRequestClaim(ac.Key.ID, r.URL.Path, r.Header.Get("Idempotency-Key"), rawBody)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	holdRec, err := s.ledger.Hold(r.Context(), store.HoldRequest{
		Claim:            claim,
		RequestID:        reqID,
		UserID:           ac.User.ID,
		APIKeyID:         ac.Key.ID,
		ModelID:          model.ID,
		ModelBillingMode: model.BillingMode,
		Endpoint:         r.URL.Path,
		HoldMicro:        holdMicro,
		EstInputTokens:   estInputTokens,
		EstOutputTokens:  estOutputTokens,
		RequestedUnits:   requestedUnits,
		RetailSnapshot:   snapshot,
		RetailRevision:   model.RetailRevision,
		LedgerGeneration: prices.LedgerGeneration, PricePlanRevision: prices.ExpectedPlanRevision(),
	})
	if err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Funding-Source", holdRec.FundingSource)
	if holdRec.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}

	// 7. Priority-tiered failover dispatch with proactive shaping, bounded wait queue, and pre-first-byte retry.
	s.dispatchInferenceCandidates(w, r, inferenceDispatchInput{
		reqID:          reqID,
		ac:             ac,
		model:          model,
		requestedModel: requestedModel,
		clientProto:    clientProto,
		rawBody:        rawBody,
		canonReq:       canonReq,
		lease:          lease,
		grCfg:          grCfg,
		prices:         prices,
		book:           book,
		reqOpts:        reqOpts,
		candidates:     candidates,
		seeds:          seeds,
		sessionHash:    sessionHash,
		estInputTokens: estInputTokens,
		startedAt:      startedAt,
		modelPolicy:    modelPolicy,
		waitBudget:     remainingWaitBudget,
	})
}
