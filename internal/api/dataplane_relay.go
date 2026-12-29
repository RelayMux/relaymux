package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/guardrails"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
)

func (s *Server) relayAndSettle(
	w http.ResponseWriter,
	r *http.Request,
	resp *http.Response,
	reqID string,
	ac auth.AuthContext,
	model domain.Model,
	clientModel string,
	dispatch dispatchPrice,
	cand router.Candidate,
	clientProto domain.ProtocolType,
	stream *inferenceStream,
	releaseAttempt func(),
	onTokens func(int64),
	estInputTokens int64,
	startedAt time.Time,
	grCfg domain.GuardrailsSettings,
	session protocol.OutboundSession,
	stickyHash string,
	scrubSecrets []string,
) {
	if clientModel == "" {
		clientModel = model.ID
	}
	var (
		finalUsage   protocol.Usage
		ttftMs       int
		generationMs int
		statusCode   = resp.StatusCode
		errCode      string
		failureErr   error
	)

	w.Header().Set("X-RelayMux-Request-Id", reqID)

	grEvalCtx := guardrails.EvalContext{TierSlug: ac.Limits.TierSlug, ModelID: model.ID, RequestID: reqID}

	upstreamProto := protocol.ReplyProtocol(cand.Provider)
	cloudGuard := egress.CloudResponseGuard(cand.Provider, resp.Request)
	isStream := stream != nil
	if isStream {
		wire, err := protocol.InferenceStream(cand.Provider, resp.Body, resp.Header.Get("Content-Type"))
		if err != nil {
			releaseAttempt()
			s.recordRelayOutcome(cand, model, stickyHash, http.StatusBadGateway, "invalid_upstream_stream", err, scrubSecrets)
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, true, startedAt, 502, "invalid_upstream_stream")
			writeProtocolError(w, clientProto, 502, "upstream_error", "invalid upstream stream", reqID)
			return
		}
		streamGuard := s.guardrails.NewStreamGuard(stream.ctx, grCfg, grEvalCtx)
		metrics, streamStatus, streamCode, streamFailErr := s.relayInferenceStream(w, r, wire, stream, releaseAttempt,
			reqID, cand, clientProto, upstreamProto, clientModel, startedAt, streamGuard, session, cloudGuard, scrubSecrets)
		statusCode, errCode, failureErr = streamStatus, streamCode, streamFailErr
		ttftMs, generationMs = metrics.TTFTMs, metrics.GenerationMS
		if errCode == "" {
			s.guardrails.AuditStreamOutput(grCfg, grEvalCtx, metrics.EmittedText.String(), metrics.EmittedToolArgs.String())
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
		if readErr != nil || (cloudGuard != nil && !cloudGuard(string(rawResp))) {
			if readErr == nil {
				readErr = errors.New("upstream response rejected by cloud guard")
			}
			s.recordRelayOutcome(cand, model, stickyHash, http.StatusBadGateway, "upstream_read_error", readErr, scrubSecrets)
			s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadGateway, "upstream_read_error")
			writeProtocolError(w, clientProto, http.StatusBadGateway, "upstream_error", "failed reading upstream response", reqID)
			return
		}
		var outBytes []byte
		if upstreamProto == clientProto {
			rewritten, u, _ := protocol.RestoreModelAndExtractUsage(clientProto, rawResp, clientModel, session)
			outBytes = rewritten
			var text, thinking string
			if canon, decErr := protocol.DecodeResponse(clientProto, rawResp); decErr == nil {
				if postErr := s.guardrails.CheckPostWithContext(r.Context(), grCfg, grEvalCtx, canon); postErr != nil {
					s.recordRelayOutcome(cand, model, stickyHash, http.StatusBadRequest, "content_blocked", nil, scrubSecrets)
					s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadRequest, "content_blocked")
					writeDomainError(w, clientProto, postErr, reqID)
					return
				}
				if canon.Failed {
					statusCode, errCode, failureErr = http.StatusBadGateway, "upstream_terminal_error", errors.New("upstream terminal failure")
				}
				text, thinking = emittedContent(canon)
			}
			finalUsage = protocol.FinalizeUsage(u, estInputTokens, text, thinking, "")
		} else {
			canonResp, decErr := protocol.DecodeResponse(upstreamProto, rawResp)
			if decErr != nil {
				s.recordRelayOutcome(cand, model, stickyHash, http.StatusBadGateway, "decode_error", decErr, scrubSecrets)
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadGateway, "decode_error")
				writeProtocolError(w, clientProto, http.StatusBadGateway, "upstream_error", "failed decoding upstream response", reqID)
				return
			}
			if postErr := s.guardrails.CheckPostWithContext(r.Context(), grCfg, grEvalCtx, canonResp); postErr != nil {
				s.recordRelayOutcome(cand, model, stickyHash, http.StatusBadRequest, "content_blocked", nil, scrubSecrets)
				s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, false, startedAt, http.StatusBadRequest, "content_blocked")
				writeDomainError(w, clientProto, postErr, reqID)
				return
			}
			if canonResp.Failed {
				statusCode, errCode, failureErr = http.StatusBadGateway, "upstream_terminal_error", errors.New("upstream terminal failure")
			}
			text, thinking := emittedContent(canonResp)
			finalUsage = protocol.FinalizeUsage(canonResp.Usage, estInputTokens, text, thinking, "")
			canonResp.Usage = finalUsage
			enc, encErr := protocol.EncodeResponse(clientProto, canonResp, clientModel)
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

	if onTokens != nil {
		onTokens(usageTotalTokens(finalUsage))
	}
	s.recordRelayOutcome(cand, model, stickyHash, statusCode, errCode, failureErr, scrubSecrets)
	s.settleInference(r, reqID, ac, model, dispatch, cand, clientProto, isStream, startedAt, finalUsage, ttftMs, generationMs, statusCode, errCode)
}

func (s *Server) recordRelayOutcome(cand router.Candidate, model domain.Model, stickyHash string, statusCode int, errCode string, failureErr error, scrubSecrets []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if isUpstreamRelayFailure(statusCode, errCode) {
		if failureErr != nil && len(scrubSecrets) > 0 {
			failureErr = errors.New(egress.ScrubCredentials(failureErr.Error(), scrubSecrets...))
		}
		s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErr5xx)
		s.router.RecordFailure(ctx, cand.Provider, statusCode, "", failureErr)
		return
	}
	if statusCode < http.StatusInternalServerError {
		s.router.RecordSuccess(ctx, cand, model, stickyHash)
	}
}

func isUpstreamRelayFailure(statusCode int, errCode string) bool {
	if statusCode < http.StatusInternalServerError {
		return false
	}
	switch errCode {
	case "downstream_write_timeout", "encode_error", "upstream_route_lease_error":
		return false
	default:
		return true
	}
}

func (s *Server) settleInference(
	r *http.Request, reqID string, ac auth.AuthContext, model domain.Model,
	dispatch dispatchPrice, cand router.Candidate, clientProto domain.ProtocolType,
	isStream bool, startedAt time.Time, finalUsage protocol.Usage, ttftMs, generationMs, statusCode int, errCode string,
) bool {
	// Settle with an independent background timeout so client disconnect never aborts billing!
	settleCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if statusCode >= http.StatusInternalServerError {
		record := domain.UsageRecord{
			SessionSource:     cand.SessionSource,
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
			ChargeMicro:       0,
			TTFTMs:            ttftMs,
			GenerationMS:      generationMs,
			DurationMs:        int(time.Since(startedAt).Milliseconds()),
			StatusCode:        statusCode,
			ErrorCode:         errCode,
		}
		s.runtimeOps.RecordRequestOutcome(statusCode, ttftMs)
		return s.finishUsage(settleCtx, record, true, nil) == nil
	}

	quantities := pricing.TokenUsage(finalUsage.InputTokens, finalUsage.OutputTokens, finalUsage.CachedInputTokens, finalUsage.CacheWriteTokens, finalUsage.ReasoningTokens)
	quantities[pricing.Write5m], quantities[pricing.Write1h] = finalUsage.CacheWrite5m, finalUsage.CacheWrite1h
	quantities[pricing.Searches] = finalUsage.SearchRequests
	quote, err := dispatch.book.RetailQuote(quantities)
	if err != nil {
		s.logger.Error("invalid usage for settlement", "request_id", reqID, "error", err)
		s.releaseAndRecordFailure(reqID, ac, model, cand, clientProto, r.URL.Path, isStream, startedAt, 502, "invalid_upstream_usage")
		return false
	}
	lines, err := json.Marshal(quote.Lines)
	if err != nil {
		s.logger.Error("encode price lines", "request_id", reqID, "error", err)
		return false
	}
	replay, err := pricing.EncodeReplayUsage(quantities, dispatch.options)
	if err != nil {
		s.logger.Error("encode replay quantities", "request_id", reqID, "error", err)
		return false
	}
	record := domain.UsageRecord{
		SessionSource:     cand.SessionSource,
		ReplayUsage:       replay,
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
		GenerationMS:      generationMs,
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
	s.runtimeOps.RecordRequestOutcome(statusCode, ttftMs)
	return s.finishUsage(settleCtx, record, false, cost) == nil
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
		SessionSource: cand.SessionSource,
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
	s.runtimeOps.RecordRequestOutcome(statusCode, 0)
	s.finishUsage(ctx, record, true, nil)
}

func (s *Server) finishUsage(ctx context.Context, rec domain.UsageRecord, release bool, cost *domain.SupplierCost) error {
	err := s.ledger.FinalizeUsage(ctx, rec, release, cost)
	if err != nil {
		s.logger.Error("usage settlement failed", "request_id", rec.RequestID, "release", release, "error", err)
	}
	return err
}
