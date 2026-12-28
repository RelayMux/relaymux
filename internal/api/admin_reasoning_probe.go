package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
)

const (
	reasoningProbeMaxTimeout   = 15 * time.Second
	reasoningProbeMaxBodyBytes = 16 << 10
	reasoningProbeMaxRespBytes = 256 << 10
)

type reasoningDisableProbeRequest struct {
	RouteID string `json:"route_id"`
}

// ReasoningDisableProbeResult reports one route's empirical test of forced reasoning-off parameters.
type ReasoningDisableProbeResult struct {
	RouteID          string                  `json:"route_id"`
	ProviderID       string                  `json:"provider_id"`
	ProviderName     string                  `json:"provider_name"`
	UpstreamModel    string                  `json:"upstream_model"`
	Protocol         domain.ProtocolType     `json:"protocol"`
	Dialect          domain.ReasoningDialect `json:"dialect"`
	Verdict          string                  `json:"verdict"` // "ok" | "ignored" | "rejected" | "error"
	StatusCode       int                     `json:"status_code"`
	LatencyMs        int64                   `json:"latency_ms"`
	ReasoningTokens  int64                   `json:"reasoning_tokens"`
	OutputTokens     int64                   `json:"output_tokens"`
	HasThinkingBlock bool                    `json:"has_thinking_block"`
	ContentOK        bool                    `json:"content_ok"`
	ContentPreview   string                  `json:"content_preview,omitempty"`
	Error            string                  `json:"error,omitempty"`
}

func decodeReasoningProbeRequest(w http.ResponseWriter, r *http.Request) (reasoningDisableProbeRequest, error) {
	if r.Body == nil {
		return reasoningDisableProbeRequest{}, nil
	}
	defer func() { _ = r.Body.Close() }()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, reasoningProbeMaxBodyBytes))
	if err != nil {
		return reasoningDisableProbeRequest{}, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return reasoningDisableProbeRequest{}, nil
	}
	if trimmed[0] != '{' {
		return reasoningDisableProbeRequest{}, errors.New("probe body must be a JSON object")
	}
	var req reasoningDisableProbeRequest
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return reasoningDisableProbeRequest{}, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return reasoningDisableProbeRequest{}, errors.New("unexpected trailing JSON")
	}
	req.RouteID = strings.TrimSpace(req.RouteID)
	return req, nil
}

func (s *Server) handleAdminProbeReasoningDisable(w http.ResponseWriter, r *http.Request) {
	req, err := decodeReasoningProbeRequest(w, r)
	if err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid probe payload", "")
		return
	}
	modelID := strings.TrimSpace(r.PathValue("id"))
	model, err := s.fullStore.GetModel(r.Context(), modelID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if model.Modality != domain.ModalityLLM {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "only LLM models support reasoning disable probes", "")
		return
	}
	allRoutes, err := s.fullStore.ListRoutesForModel(r.Context(), model.ID, true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	targets := make([]domain.RouteWithProvider, 0, len(allRoutes))
	for _, rp := range allRoutes {
		if req.RouteID != "" {
			if rp.Route.ID == req.RouteID {
				targets = append(targets, rp)
				break
			}
			continue
		}
		if rp.Route.Enabled && rp.Provider.Enabled {
			targets = append(targets, rp)
		}
	}
	if req.RouteID != "" && len(targets) == 0 {
		writeDomainError(w, "", domain.ErrNotFound, "")
		return
	}
	results := s.runReasoningDisableProbes(r.Context(), model, targets)
	s.logger.Info("admin reasoning disable probe completed",
		"actor", adminActor(r).UserID,
		"model_id", model.ID,
		"routes_tested", len(results),
	)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"model_id": model.ID,
		"results":  results,
	})
}

func (s *Server) runReasoningDisableProbes(ctx context.Context, model domain.Model, targets []domain.RouteWithProvider) []ReasoningDisableProbeResult {
	results := make([]ReasoningDisableProbeResult, len(targets))
	if len(targets) == 0 {
		return results
	}
	workers := len(targets)
	if workers > probeBatchMaxConcurrency {
		workers = probeBatchMaxConcurrency
	}
	jobs := make(chan int, len(targets))
	for i := range targets {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				results[idx] = s.probeSingleRouteReasoningDisable(ctx, model, targets[idx])
			}
		}()
	}
	wg.Wait()
	return results
}

func (s *Server) probeSingleRouteReasoningDisable(ctx context.Context, model domain.Model, rp domain.RouteWithProvider) ReasoningDisableProbeResult {
	outProto := protocol.ReplyProtocol(rp.Provider)
	res := ReasoningDisableProbeResult{
		RouteID:       rp.Route.ID,
		ProviderID:    rp.Provider.ID,
		ProviderName:  rp.Provider.Name,
		UpstreamModel: rp.Route.UpstreamModel,
		Protocol:      outProto,
		Dialect:       rp.Provider.OutboundProfile.ReasoningDialect,
		Verdict:       "error",
	}
	if ctx.Err() != nil {
		res.StatusCode = http.StatusServiceUnavailable
		res.Error = "probe canceled"
		return res
	}
	sem := s.probeSem
	if sem == nil {
		sem = make(chan struct{}, probeBatchMaxConcurrency)
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		res.StatusCode = http.StatusServiceUnavailable
		res.Error = "probe canceled"
		return res
	}

	timeout := reasoningProbeMaxTimeout
	if s.probeBatchTimeout > 0 && s.probeBatchTimeout < timeout {
		timeout = s.probeBatchTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	proxyRec, proxyErr := s.catalog.ResolveProxy(probeCtx, rp.Provider)
	if proxyErr != nil {
		res.StatusCode = http.StatusServiceUnavailable
		res.Error = egress.ScrubCredentials(proxyErr.Error(), rp.Provider.APIKey)
		return res
	}
	scrubSecrets := []string{rp.Provider.APIKey}
	if proxyRec != nil {
		if info, perr := egress.BuildProxyURL(*proxyRec); perr == nil {
			scrubSecrets = append(scrubSecrets, info.Secrets...)
		}
	}

	probeRaw := []byte(`{"model":"probe","messages":[{"role":"user","content":"Reply OK"}],"max_tokens":16,"stream":false}`)
	probeReq := protocol.CanonicalRequest{
		Model:                 model.ID,
		Stream:                false,
		Messages:              []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{{Type: "text", Text: "Reply OK"}}}},
		MaxTokens:             16,
		Reasoning:             &protocol.ReasoningConfig{Mode: "disabled"},
		ForceDisableReasoning: true,
		SourceProtocol:        domain.ProtocolOpenAIChat,
	}
	body, targetURL, headers, err := protocol.PrepareInferenceUpstream(rp.Provider, probeReq, probeRaw, rp.Route.UpstreamModel, protocol.OutboundSession{})
	if err != nil {
		res.StatusCode = http.StatusBadRequest
		res.Error = egress.ScrubCredentials(err.Error(), scrubSecrets...)
		return res
	}
	upReq, err := http.NewRequestWithContext(probeCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		res.Error = egress.ScrubCredentials(err.Error(), scrubSecrets...)
		return res
	}
	upReq.Header = headers

	started := time.Now()
	resp, err := s.egress.DoProvider(upReq, rp.Provider, egress.RequestOptions{
		Mode:                  rp.Provider.EgressMode,
		ProxyRecord:           proxyRec,
		ExtraSecrets:          scrubSecrets,
		ResponseHeaderTimeout: timeout,
	})
	res.LatencyMs = time.Since(started).Milliseconds()
	if err != nil {
		res.StatusCode = http.StatusBadGateway
		res.Error = egress.ScrubCredentials(err.Error(), scrubSecrets...)
		return res
	}
	rawResp, readErr := io.ReadAll(io.LimitReader(resp.Body, reasoningProbeMaxRespBytes))
	_ = resp.Body.Close()
	res.StatusCode = resp.StatusCode
	if readErr != nil {
		res.Error = egress.ScrubCredentials(readErr.Error(), scrubSecrets...)
		return res
	}
	if guard := egress.CloudResponseGuard(rp.Provider, resp.Request); guard != nil && !guard(string(rawResp)) {
		res.StatusCode = http.StatusBadGateway
		res.Error = "upstream response rejected by cloud guard"
		return res
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		res.Verdict = "rejected"
		res.Error = egress.ScrubCredentials(extractProbeErrorSummary(rawResp, resp.StatusCode), scrubSecrets...)
		return res
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Verdict = "error"
		res.Error = egress.ScrubCredentials(extractProbeErrorSummary(rawResp, resp.StatusCode), scrubSecrets...)
		return res
	}

	canon, decErr := protocol.DecodeResponse(outProto, rawResp)
	if decErr != nil {
		res.Verdict = "error"
		res.Error = "failed to decode upstream response"
		return res
	}
	if canon.Failed {
		res.Verdict = "error"
		res.Error = "upstream returned terminal failure"
		return res
	}
	text, thinking := emittedContent(canon)
	trimmedText := strings.TrimSpace(text)
	res.ReasoningTokens = canon.Usage.ReasoningTokens
	res.OutputTokens = canon.Usage.OutputTokens
	res.HasThinkingBlock = strings.TrimSpace(thinking) != ""
	res.ContentOK = trimmedText != ""
	if res.ContentOK {
		res.ContentPreview = egress.ScrubCredentials(truncateRunes(trimmedText, 64), scrubSecrets...)
	}

	switch {
	case res.ReasoningTokens > 0 || res.HasThinkingBlock || (!res.ContentOK && canon.StopReason == "length"):
		res.Verdict = "ignored"
	case !res.ContentOK:
		res.Verdict = "error"
		res.Error = "upstream returned empty content"
	default:
		res.Verdict = "ok"
	}
	return res
}

func extractProbeErrorSummary(raw []byte, status int) string {
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err == nil {
		if errObj, ok := envelope["error"].(map[string]any); ok {
			if msg, ok := errObj["message"].(string); ok && strings.TrimSpace(msg) != "" {
				return truncateRunes(strings.TrimSpace(msg), 240)
			}
		}
		if msg, ok := envelope["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return truncateRunes(strings.TrimSpace(msg), 240)
		}
	}
	if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
		return truncateRunes(trimmed, 240)
	}
	return fmt.Sprintf("upstream returned HTTP %d", status)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}
