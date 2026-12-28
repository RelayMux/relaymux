package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/guardrails"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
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
		writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", "request body is empty or unreadable", reqID)
		return
	}
	if len(rawBody) > maxInferenceBodyBytes {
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
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	if err != nil || canonReq.Model == "" {
		writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", "valid JSON body with model is required", reqID)
		return
	}

	// 3. Model lookup (exact-first + controlled -nothinking suffix) & AccessTier ∩ KeyScope enforcement.
	model, requestedModel, forceNoThinking, ok := s.resolveInferenceModelAndReasoning(r.Context(), &canonReq, op)
	if !ok {
		writeProtocolError(w, clientProto, http.StatusNotFound, "model_not_found", "requested model is not available", reqID)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		writeProtocolError(w, clientProto, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model", reqID)
		return
	}
	protocol.ApplyModelReasoningPolicy(&canonReq, model.CapabilitiesJSON, forceNoThinking)

	// 4. 3-layer rate & concurrency limits (honoring bypass_rate_limits).
	lease, err := s.ratelimit.Acquire(ac.User.ID, ac.Limits, ac.Key)
	if err != nil {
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
		writeDomainError(w, clientProto, err, reqID)
		return
	}

	prices, err := s.prices(r.Context(), model)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	// 5. Model-First route selection (zone, failover/weighted, sticky, circuit-breaker).
	candidates, seeds, sessionHash, err := s.inferenceRoutes(r, model, canonReq, ac.Key.ID, prices)
	if err != nil {
		s.recordEarlyStatusFailure(r.Context(), model, reqID, err)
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
	estInputTokens := ledger.EstimateRequestInputTokens(canonReq.RawBodyMap, len(rawBody))
	if canonReq.Embedding != nil {
		estInputTokens = canonReq.Embedding.EstimateInputTokens()
	}
	holdMicro, err := ledger.ComputeDynamicHoldMicro(model, book, canonReq.RawBodyMap, estInputTokens, s.ledger.HoldConfig())
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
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
		Endpoint:         r.URL.Path,
		HoldMicro:        holdMicro,
		RetailSnapshot:   snapshot,
		RetailRevision:   model.RetailRevision,
		LedgerGeneration: prices.LedgerGeneration, PricePlanRevision: prices.ExpectedPlanRevision(),
	})
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Funding-Source", holdRec.FundingSource)
	if holdRec.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}

	// 7. Failover dispatch across ordered candidates.
	var (
		lastBlockedErr error
		last           router.Candidate
		incompatible   error
		dispatched     bool
		badEmbedding   bool
	)
	for idx, cand := range candidates {
		if !dispatched {
			last = cand
		}
		releaseSlot := s.router.AcquireProviderSlot(cand.Provider.ID, cand.Provider.MaxConcurrency)
		if releaseSlot == nil {
			continue
		}

		proxyRec, proxyErr := s.catalog.ResolveProxy(r.Context(), cand.Provider)
		if proxyErr != nil {
			releaseSlot()
			lastBlockedErr = proxyErr
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusServiceUnavailable, "", proxyErr)
			continue
		}

		var (
			session      protocol.OutboundSession
			outBody      []byte
			targetURL    string
			upHeaders    http.Header
			upOp         domain.OutboundOperation
			vertexBodies [][]byte
		)
		if canonReq.Embedding != nil {
			outBody, targetURL, upHeaders, upOp, err = protocol.EncodeEmbeddingUpstream(cand.Provider, canonReq, cand.Route.UpstreamModel)
			if err == nil && upOp == domain.OpVertexPredict {
				vertexBodies, err = protocol.VertexPredictionRequests(canonReq)
			}
		} else {
			session = seeds.ForProvider(cand.Provider, canonReq.RawBodyMap)
			outBody, targetURL, upHeaders, err = protocol.PrepareInferenceUpstream(cand.Provider, canonReq, rawBody, cand.Route.UpstreamModel, session)
		}
		if err != nil {
			releaseSlot()
			if errors.Is(err, domain.ErrUnsupportedProtocol) {
				incompatible = err
			}
			continue
		}

		timeout := time.Duration(cand.Provider.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = 120 * time.Second
		}
		upCtx, cancel, stream := s.inferenceContext(r.Context(), canonReq.Stream, timeout)
		upReq, err := http.NewRequestWithContext(upCtx, http.MethodPost, targetURL, bytes.NewReader(outBody))
		if err != nil {
			cancel()
			releaseSlot()
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", err)
			continue
		}
		upReq.Header = upHeaders

		pinMargin := time.Minute
		if stream != nil {
			pinMargin = stream.limits.LeaseTTL
		}
		pinExpires := time.Now().Add(timeout + pinMargin)
		pinned, pinErr := s.fullStore.PinRouteCall(r.Context(), reqID, cand.Route.ID, pinExpires)
		if pinErr != nil {
			cancel()
			releaseSlot()
			if !errors.Is(pinErr, domain.ErrRouteDraining) {
				s.logger.Error("route admission failed", "error", pinErr)
			}
			continue
		}
		if pinned {
			if stream != nil {
				stream.pinnedUntil = pinExpires
			}
			releaseProvider := releaseSlot
			releaseSlot = func() {
				releaseProvider()
				done, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				if err := s.fullStore.UnpinRouteCall(done, reqID); err != nil {
					s.logger.Error("route release failed", "error", err)
				}
			}
		}
		dispatch, err := s.startAttempt(r.Context(), reqID, idx+1, cand.Route, prices, book, reqOpts)
		if err != nil {
			cancel()
			releaseSlot()
			if errors.Is(err, domain.ErrReferenceIncrease) {
				lastBlockedErr = err
				continue
			}
			s.logger.Error("cannot record purchase attempt", "request_id", reqID, "error", err)
			s.releaseAndRecordFailure(reqID, ac, model, last, clientProto, r.URL.Path, canonReq.Stream, startedAt, 503, "purchase_unavailable")
			writeProtocolError(w, clientProto, 503, "purchase_unavailable", "unable to process request", reqID)
			return
		}
		cand.SessionSource = session.Source
		last = cand
		dispatched = true
		opts := egress.RequestOptions{
			Mode:         cand.Provider.EgressMode,
			ProxyRecord:  proxyRec,
			ExtraSecrets: []string{cand.Provider.APIKey},
		}
		var resp *http.Response
		if len(vertexBodies) > 1 {
			resp, err = s.dispatchVertexPredictions(upReq, cand.Provider, opts, vertexBodies)
		} else {
			resp, err = s.dispatchInference(upReq, cand.Provider, opts, stream, timeout)
		}
		if err != nil {
			cancel()
			releaseSlot()
			if r.Context().Err() != nil {
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, canonReq.Stream, startedAt, 499, "client_aborted")
				return
			}
			if egress.IsBlocked(err) {
				lastBlockedErr = err
			}
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", err)
			continue
		}

		cls := router.ClassifyStatus(resp.StatusCode)
		if cand.Provider.OutboundProfile.CloudProvider != "" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", nil)
			continue
		}
		if cls == router.StatusRetryable || cls == router.StatusAuthCircuit {
			retryAfter := resp.Header.Get("Retry-After")
			if stream == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			}
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			s.router.RecordFailure(r.Context(), cand.Provider, resp.StatusCode, retryAfter, nil)
			continue
		}

		if cls == router.StatusClientError {
			errPayload := readInferenceRejection(resp.Body, stream, timeout)
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, canonReq.Stream, startedAt, resp.StatusCode, "upstream_client_error")
			message := "upstream rejected the request"
			if cand.Provider.OutboundProfile.CloudProvider == "" {
				message = sanitizeUpstreamError(errPayload, cand.Provider, cand.Route.UpstreamModel, requestedModel, session.ID)
			}
			writeProtocolError(w, clientProto, resp.StatusCode, "upstream_invalid_request", message, reqID)
			return
		}

		if canonReq.Embedding != nil {
			body, usage, responseErr := readEmbeddingResponse(resp, canonReq, upOp, dispatch, cand.Provider)
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			if responseErr != nil {
				badEmbedding = true
				s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", responseErr)
				continue
			}
			if !s.settleInference(r, reqID, ac, model, dispatch, cand, clientProto, false, startedAt, usage, 0, 0, http.StatusOK, "") {
				writeProtocolError(w, clientProto, http.StatusBadGateway, "upstream_error", "embedding settlement failed", reqID)
				return
			}
			s.router.RecordSuccess(r.Context(), cand, model, sessionHash)
			w.Header().Set("X-RelayMux-Request-Id", reqID)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write(body)
			return
		}

		// Relay response and settle exact usage; router health & sticky affinity are recorded after outcome is known.
		scrubSecrets := []string{cand.Provider.APIKey}
		if proxyRec != nil {
			if info, perr := egress.BuildProxyURL(*proxyRec); perr == nil {
				scrubSecrets = append(scrubSecrets, info.Secrets...)
			}
		}
		releaseAttempt := func() {
			cancel()
			_ = resp.Body.Close()
			releaseSlot()
			if stream != nil {
				lease.Release()
			}
		}
		s.relayAndSettle(w, r, resp, reqID, ac, model, requestedModel, dispatch, cand, clientProto, stream, releaseAttempt, estInputTokens, startedAt, grCfg, session, bindingHash(sessionHash, session), scrubSecrets)
		if stream == nil {
			releaseAttempt()
		}
		return
	}

	// Release the hold before returning the most specific client-safe failure.
	status, code := http.StatusServiceUnavailable, "upstream_unavailable"
	if badEmbedding {
		status, code = http.StatusBadGateway, "invalid_embedding_response"
	} else if !dispatched && lastBlockedErr == nil && incompatible != nil {
		status, code = http.StatusBadRequest, "unsupported_protocol"
	}
	s.releaseAndRecordFailure(reqID, ac, model, last, clientProto, r.URL.Path, canonReq.Stream, startedAt, status, code)

	if badEmbedding {
		writeProtocolError(w, clientProto, status, code, "upstream did not return valid metered embeddings", reqID)
		return
	}
	if code == "unsupported_protocol" {
		writeDomainError(w, clientProto, incompatible, reqID)
		return
	}

	if lastBlockedErr != nil && egress.IsBlocked(lastBlockedErr) {
		writeDomainError(w, clientProto, lastBlockedErr, reqID)
		return
	}
	writeDomainError(w, clientProto, domain.ErrUpstreamUnavailable, reqID)
}
