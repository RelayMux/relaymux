package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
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
		data = append(data, map[string]any{
			"id":       m.ID,
			"object":   "model",
			"created":  m.CreatedAt.Unix(),
			"owned_by": "relaymux",
			"modality": m.Modality,
		})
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
	if _, err := s.auth.AuthenticateAPIKey(r.Context(), r); err != nil {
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
		s.handleInference(w, r, domain.ProtocolGemini, modelID, false)
	case "streamGenerateContent":
		s.handleInference(w, r, domain.ProtocolGemini, modelID, true)
	default:
		writeProtocolError(w, domain.ProtocolGemini, http.StatusBadRequest, "unsupported_protocol", "unsupported gemini action "+action, reqID)
	}
}

func (s *Server) handleInference(w http.ResponseWriter, r *http.Request, clientProto domain.ProtocolType, pathModel string, pathStream bool) {
	reqID := newRequestID()
	startedAt := time.Now()

	// 1. Keyless 401 probe guard (before catalog lookup or routing).
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}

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
	canonReq, err := protocol.DecodeRequest(clientProto, rawBody, pathModel, pathStream)
	if err != nil || canonReq.Model == "" {
		writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", "valid JSON body with model is required", reqID)
		return
	}

	// 3. Model lookup & AccessTier ∩ KeyScope enforcement (whitelist_only ignores bare "*").
	model, err := s.fullStore.GetModel(r.Context(), canonReq.Model)
	if err != nil || !model.Enabled {
		writeProtocolError(w, clientProto, http.StatusNotFound, "model_not_found", "requested model is not available", reqID)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		writeProtocolError(w, clientProto, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model", reqID)
		return
	}

	// 4. 3-layer rate & concurrency limits (honoring bypass_rate_limits).
	lease, err := s.ratelimit.Acquire(ac.User.ID, ac.Limits, ac.Key)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	defer lease.Release()

	// 4b. Pre-dispatch content guardrails hook (default off).
	grCfg, _ := s.fullStore.GuardrailsSettings(r.Context())
	if err := s.guardrails.CheckPre(r.Context(), grCfg, canonReq); err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}

	prices, err := s.prices(r.Context(), model)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	// 5. Model-First route selection (zone, failover/weighted, sticky, circuit-breaker).
	sessionHash := router.ExtractSessionHash(r.Header, canonReq.PromptCacheKey, canonReq.MetadataUserID, ac.Key.ID)
	zone := strings.TrimSpace(r.Header.Get("X-RelayMux-Zone"))
	candidates, err := s.router.SelectCandidates(r.Context(), router.SelectRequest{
		Model:       model,
		Zone:        zone,
		SessionHash: sessionHash,
		Evaluate:    s.evaluator(prices),
	})
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}

	// 6. Dynamic pre-hold calculation & atomic CAS Hold (lock matched request spec on admission).
	reqOpts := pricing.ExtractRequestOptions(canonReq.RawBodyMap)
	book, err := prices.retail.Select(reqOpts)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	estInputTokens := ledger.EstimateRequestInputTokens(canonReq.RawBodyMap, len(rawBody))
	holdMicro, err := ledger.ComputeDynamicHoldMicro(model, book, canonReq.RawBodyMap, estInputTokens, s.ledger.HoldConfig())
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	snapshot, err := json.Marshal(book)
	if err != nil {
		writeDomainError(w, clientProto, err, reqID)
		return
	}
	holdRec, err := s.ledger.Hold(r.Context(), store.HoldRequest{
		RequestID:      reqID,
		UserID:         ac.User.ID,
		APIKeyID:       ac.Key.ID,
		ModelID:        model.ID,
		Endpoint:       r.URL.Path,
		HoldMicro:      holdMicro,
		RetailSnapshot: string(snapshot),
		RetailRevision: model.RetailRevision,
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
		lastProviderID string
		lastRouteID    string
		lastUpModel    string
	)
	for idx, cand := range candidates {
		lastProviderID = cand.Provider.ID
		lastRouteID = cand.Route.ID
		lastUpModel = cand.Route.UpstreamModel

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

		var outBody []byte
		if cand.Provider.ProtocolType == clientProto {
			outBody, err = protocol.PrepareSameProtocolBody(clientProto, rawBody, cand.Route.UpstreamModel, canonReq.Stream)
		} else {
			outBody, err = protocol.EncodeRequest(cand.Provider.ProtocolType, canonReq, cand.Route.UpstreamModel)
		}
		if err != nil {
			releaseSlot()
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, canonReq.Stream, startedAt, http.StatusBadRequest, "encode_error")
			writeProtocolError(w, clientProto, http.StatusBadRequest, "invalid_request", err.Error(), reqID)
			return
		}

		targetURL, upHeaders := protocol.BuildUpstreamEndpoint(cand.Provider, cand.Route.UpstreamModel, canonReq.Stream)
		timeout := time.Duration(cand.Provider.TimeoutMs) * time.Millisecond
		if timeout <= 0 {
			timeout = 120 * time.Second
		}
		upCtx, cancel := context.WithTimeout(r.Context(), timeout)
		upReq, err := http.NewRequestWithContext(upCtx, http.MethodPost, targetURL, bytes.NewReader(outBody))
		if err != nil {
			cancel()
			releaseSlot()
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", err)
			continue
		}
		upReq.Header = upHeaders

		dispatch, err := s.startAttempt(r.Context(), reqID, idx+1, cand.Route, prices, book, reqOpts)
		if err != nil {
			cancel()
			releaseSlot()
			s.logger.Error("cannot record purchase attempt", "request_id", reqID, "error", err)
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, canonReq.Stream, startedAt, 503, "purchase_unavailable")
			writeProtocolError(w, clientProto, 503, "purchase_unavailable", "unable to process request", reqID)
			return
		}
		resp, err := s.egress.Do(upReq, egress.RequestOptions{
			Mode:         cand.Provider.EgressMode,
			ProxyRecord:  proxyRec,
			ExtraSecrets: []string{cand.Provider.APIKey},
		})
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
		if cls == router.StatusRetryable || cls == router.StatusAuthCircuit {
			retryAfter := resp.Header.Get("Retry-After")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			s.router.RecordFailure(r.Context(), cand.Provider, resp.StatusCode, retryAfter, nil)
			continue
		}

		if cls == router.StatusClientError {
			errPayload, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			cancel()
			releaseSlot()
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, canonReq.Stream, startedAt, resp.StatusCode, "upstream_client_error")
			writeProtocolError(w, clientProto, resp.StatusCode, "upstream_invalid_request",
				sanitizeUpstreamError(errPayload, cand.Provider, cand.Route.UpstreamModel, model.ID), reqID)
			return
		}

		// 2xx success: mark healthy & bind sticky affinity, then relay response and settle exact usage.
		s.router.RecordSuccess(r.Context(), cand, model, sessionHash)
		s.relayAndSettle(w, r, resp, reqID, ac, model, dispatch, cand, clientProto, canonReq.Stream, estInputTokens, startedAt, grCfg)
		_ = resp.Body.Close()
		cancel()
		releaseSlot()
		return
	}

	// All candidates failed -> release hold cleanly and return safe 503.
	s.releaseAndRecordFailure(reqID, ac, model, router.Candidate{
		Route:    domain.ModelRoute{ID: lastRouteID, UpstreamModel: lastUpModel},
		Provider: domain.Provider{ID: lastProviderID},
	}, clientProto, r.URL.Path, canonReq.Stream, startedAt, http.StatusServiceUnavailable, "upstream_unavailable")

	if lastBlockedErr != nil && egress.IsBlocked(lastBlockedErr) {
		writeDomainError(w, clientProto, lastBlockedErr, reqID)
		return
	}
	writeDomainError(w, clientProto, domain.ErrUpstreamUnavailable, reqID)
}

func (s *Server) relayAndSettle(
	w http.ResponseWriter,
	r *http.Request,
	resp *http.Response,
	reqID string,
	ac auth.AuthContext,
	model domain.Model,
	dispatch dispatchPrice,
	cand router.Candidate,
	clientProto domain.ProtocolType,
	isStream bool,
	estInputTokens int64,
	startedAt time.Time,
	grCfg domain.GuardrailsSettings,
) {
	var (
		finalUsage protocol.Usage
		ttftMs     int
		statusCode = resp.StatusCode
		errCode    string
	)

	w.Header().Set("X-RelayMux-Request-Id", reqID)

	if isStream {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		if flusher != nil {
			flusher.Flush()
		}

		metrics, streamErr := protocol.RelayStream(
			r.Context(),
			w,
			flusher,
			resp.Body,
			clientProto,
			cand.Provider.ProtocolType,
			model.ID,
			startedAt,
		)
		ttftMs = metrics.TTFTMs
		if metrics.ClientAborted || errors.Is(streamErr, context.Canceled) {
			statusCode = 499
			errCode = "client_aborted"
		}
		finalUsage = protocol.FinalizeUsage(
			metrics.Usage,
			estInputTokens,
			metrics.EmittedText.String(),
			metrics.EmittedThinking.String(),
			metrics.EmittedToolArgs.String(),
		)
	} else {
		rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, maxInferenceBodyBytes))
		if readErr != nil {
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadGateway, "upstream_read_error")
			writeProtocolError(w, clientProto, http.StatusBadGateway, "upstream_error", "failed reading upstream response", reqID)
			return
		}
		var outBytes []byte
		if cand.Provider.ProtocolType == clientProto {
			rewritten, u, _ := protocol.RestoreModelAndExtractUsage(clientProto, rawResp, model.ID)
			outBytes = rewritten
			var text, thinking string
			if canon, decErr := protocol.DecodeResponse(clientProto, rawResp); decErr == nil {
				if postErr := s.guardrails.CheckPost(r.Context(), grCfg, canon); postErr != nil {
					s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadRequest, "content_blocked")
					writeDomainError(w, clientProto, postErr, reqID)
					return
				}
				text, thinking = emittedContent(canon)
			}
			finalUsage = protocol.FinalizeUsage(u, estInputTokens, text, thinking, "")
		} else {
			canonResp, decErr := protocol.DecodeResponse(cand.Provider.ProtocolType, rawResp)
			if decErr != nil {
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadGateway, "decode_error")
				writeProtocolError(w, clientProto, http.StatusBadGateway, "upstream_error", "failed decoding upstream response", reqID)
				return
			}
			if postErr := s.guardrails.CheckPost(r.Context(), grCfg, canonResp); postErr != nil {
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadRequest, "content_blocked")
				writeDomainError(w, clientProto, postErr, reqID)
				return
			}
			text, thinking := emittedContent(canonResp)
			finalUsage = protocol.FinalizeUsage(canonResp.Usage, estInputTokens, text, thinking, "")
			canonResp.Usage = finalUsage
			enc, encErr := protocol.EncodeResponse(clientProto, canonResp, model.ID)
			if encErr != nil {
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusInternalServerError, "encode_error")
				writeProtocolError(w, clientProto, http.StatusInternalServerError, "internal_error", "failed encoding client response", reqID)
				return
			}
			outBytes = enc
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(outBytes)
	}

	// Settle with an independent background timeout so client disconnect never aborts billing!
	settleCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	quantities := pricing.TokenUsage(finalUsage.InputTokens, finalUsage.OutputTokens, finalUsage.CachedInputTokens, finalUsage.CacheWriteTokens, finalUsage.ReasoningTokens)
	quantities[pricing.Write5m], quantities[pricing.Write1h] = finalUsage.CacheWrite5m, finalUsage.CacheWrite1h
	quantities[pricing.Searches] = finalUsage.SearchRequests
	quote, err := dispatch.book.RetailQuote(quantities)
	if err != nil {
		s.logger.Error("invalid usage for settlement", "request_id", reqID, "error", err)
		s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, isStream, startedAt, 502, "invalid_upstream_usage")
		return
	}
	lines, err := json.Marshal(quote.Lines)
	if err != nil {
		s.logger.Error("encode price lines", "request_id", reqID, "error", err)
		return
	}
	record := domain.UsageRecord{
		LineItems:         lines,
		EstimatedFields:   finalUsage.EstimatedFields(),
		RequestID:         reqID,
		UserID:            ac.User.ID,
		APIKeyID:          ac.Key.ID,
		ModelID:           model.ID,
		ProviderID:        cand.Provider.ID,
		RouteID:           cand.Route.ID,
		UpstreamModel:     cand.Route.UpstreamModel,
		Protocol:          clientProto,
		Endpoint:          r.URL.Path,
		IsStream:          isStream,
		InputTokens:       finalUsage.InputTokens,
		OutputTokens:      finalUsage.OutputTokens,
		CachedInputTokens: finalUsage.CachedInputTokens,
		CacheWriteTokens:  finalUsage.CacheWriteTokens,
		ReasoningTokens:   finalUsage.ReasoningTokens,
		ChargeMicro:       quote.Total,
		TTFTMs:            ttftMs,
		DurationMs:        int(time.Since(startedAt).Milliseconds()),
		StatusCode:        statusCode,
		ErrorCode:         errCode,
	}
	var cost *domain.SupplierCost
	if len(record.EstimatedFields) == 0 && errCode == "" {
		cost, err = dispatch.actualCost(quantities)
		if err != nil {
			s.logger.Error("purchase requires reconciliation", "request_id", reqID, "error", err)
		}
	}
	s.finishUsage(settleCtx, record, false, cost)
}

func (s *Server) releaseAndRecordFailure(
	reqID string,
	ac auth.AuthContext,
	model domain.Model,
	cand router.Candidate,
	proto domain.ProtocolType,
	endpoint string,
	isStream bool,
	startedAt time.Time,
	statusCode int,
	errCode string,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	record := domain.UsageRecord{
		RequestID:     reqID,
		UserID:        ac.User.ID,
		APIKeyID:      ac.Key.ID,
		ModelID:       model.ID,
		ProviderID:    cand.Provider.ID,
		RouteID:       cand.Route.ID,
		UpstreamModel: cand.Route.UpstreamModel,
		Protocol:      proto,
		Endpoint:      endpoint,
		IsStream:      isStream,
		DurationMs:    int(time.Since(startedAt).Milliseconds()),
		StatusCode:    statusCode,
		ErrorCode:     errCode,
	}
	s.finishUsage(ctx, record, true, nil)
}

func (s *Server) finishUsage(ctx context.Context, rec domain.UsageRecord, release bool, cost *domain.SupplierCost) {
	if err := s.ledger.FinalizeUsage(ctx, rec, release, cost); err != nil {
		s.logger.Error("usage settlement failed", "request_id", rec.RequestID, "release", release, "error", err)
	}
}
