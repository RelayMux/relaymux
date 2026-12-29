package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

const rerankEndpoint = "/v1/rerank"
const rerankProtocol = domain.ProtocolOpenAIChat

func (s *Server) handleRerank(w http.ResponseWriter, r *http.Request) {
	ctx, id, started := r.Context(), newRequestID(), time.Now()
	fail := func(err error) { writeDomainError(w, rerankProtocol, err, id) }
	ac, err := s.auth.AuthenticateAPIKey(ctx, r)
	if err != nil {
		s.recordDataPlaneDomainErr(ctx, err, false)
		fail(err)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxInferenceBodyBytes))
	if err != nil {
		s.runtimeOps.RecordRequestOutcome(http.StatusBadRequest, 0)
		fail(domain.ErrInvalidConfig)
		return
	}
	req, err := protocol.DecodeRerank(raw)
	if err != nil {
		s.recordDataPlaneDomainErr(ctx, err, false)
		fail(err)
		return
	}
	model, err := s.fullStore.GetModel(ctx, req.Model)
	if err != nil || !model.Enabled || model.Modality != domain.ModalityRerank {
		s.runtimeOps.RecordRequestOutcome(http.StatusNotFound, 0)
		writeProtocolError(w, rerankProtocol, 404, "model_not_found", "requested model is not available", id)
		return
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		s.runtimeOps.RecordRequestOutcome(http.StatusForbidden, 0)
		writeProtocolError(w, rerankProtocol, 403, "model_not_allowed", "key or access tier is not permitted to invoke this model", id)
		return
	}
	lease, _, remainingWait, err := s.acquireModelRateLimit(ctx, ac, model, 0)
	if err != nil {
		fail(err)
		return
	}
	defer lease.Release()
	prices, err := s.prices(ctx, model)
	if err != nil {
		fail(err)
		return
	}
	session := router.ExtractSessionHash(r.Header, "", "", ac.Key.ID)
	candidates, err := s.router.SelectCandidates(ctx, router.SelectRequest{Model: model, Zone: strings.TrimSpace(r.Header.Get("X-RelayMux-Zone")), SessionHash: session, Evaluate: s.evaluator(ctx, prices)})
	if err != nil {
		s.recordEarlyStatusFailure(ctx, model, id, err)
		s.recordDataPlaneDomainErr(ctx, err, false)
		fail(err)
		return
	}
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	options := pricing.ExtractRequestOptions(fields)
	book, err := prices.Retail.Select(options)
	if err != nil {
		fail(err)
		return
	}
	reserve, err := book.RetailQuote(pricing.Quantities{pricing.Calls: 1, pricing.Documents: int64(len(req.Documents)), pricing.Input: int64(len(raw)), pricing.Searches: 1})
	if err != nil {
		fail(err)
		return
	}
	hold := max(reserve.Total, model.MinHoldMicro, s.ledger.HoldConfig().GlobalMinMicro)
	claim, err := store.NewRequestClaim(ac.Key.ID, rerankEndpoint, r.Header.Get("Idempotency-Key"), raw)
	if err != nil {
		fail(err)
		return
	}
	snapshot, err := prices.RetailSnapshot(book)
	if err != nil {
		fail(err)
		return
	}
	funding, err := s.ledger.Hold(ctx, store.HoldRequest{Claim: claim, RequestID: id, UserID: ac.User.ID, APIKeyID: ac.Key.ID,
		ModelID: model.ID, ModelBillingMode: model.BillingMode, Endpoint: rerankEndpoint, HoldMicro: hold,
		EstInputTokens: int64(len(raw)) / 4, RequestedUnits: 1,
		RetailSnapshot: snapshot, RetailRevision: model.RetailRevision,
		LedgerGeneration: prices.LedgerGeneration, PricePlanRevision: prices.ExpectedPlanRevision()})
	if err != nil {
		fail(err)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", id)
	w.Header().Set("X-RelayMux-Funding-Source", funding.FundingSource)
	if funding.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}
	var last router.Candidate
	for i, cand := range candidates {
		last = cand
		cfg := rerankDispatch{req, id, i + 1, book, prices, options, remainingWait}
		waitStart := time.Now()
		body, usage, d, err := s.callRerank(ctx, cand, cfg)
		remainingWait -= time.Since(waitStart)
		if remainingWait < 0 {
			remainingWait = 0
		}
		if err != nil {
			if ctx.Err() != nil {
				s.releaseAndRecordFailure(id, ac, model, cand, rerankProtocol, rerankEndpoint, false, started, 499, "client_aborted")
				return
			}
			continue
		}
		if err := s.settleRerank(id, ac, model, cand, started, req, usage, d); err != nil {
			s.releaseAndRecordFailure(id, ac, model, cand, rerankProtocol, rerankEndpoint, false, started, 502, "rerank_settlement_failed")
			fail(err)
			return
		}
		s.runtimeOps.RecordRequestOutcome(http.StatusOK, 0)
		s.router.RecordSuccess(ctx, cand, model, session)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
		return
	}
	s.releaseAndRecordFailure(id, ac, model, last, rerankProtocol, rerankEndpoint, false, started, 503, "rerank_unavailable")
	fail(domain.ErrUpstreamUnavailable)
}

type rerankDispatch struct {
	request    protocol.RerankRequest
	id         string
	attempt    int
	book       pricing.Book
	prices     priceContext
	options    pricing.Options
	waitBudget time.Duration
}

func (s *Server) callRerank(ctx context.Context, c router.Candidate, in rerankDispatch) ([]byte, protocol.RerankUsage, dispatchPrice, error) {
	var usage protocol.RerankUsage
	var d dispatchPrice
	send, target, headers, err := protocol.EncodeRerank(c.Provider, in.request, c.Route.UpstreamModel)
	if err != nil {
		return nil, usage, d, err
	}
	s.runtimeOps.RecordProviderSeen(c.Provider)
	permit, status := s.router.AcquireProviderPermitWait(ctx, c.Provider, 0, in.waitBudget)
	if status != router.PermitAcquired {
		if status == router.PermitCanceled {
			return nil, usage, d, ctx.Err()
		}
		s.runtimeOps.RecordShapingSwitch(c.Provider.ID)
		return nil, usage, d, domain.ErrUpstreamUnavailable
	}
	defer permit.Release()
	proxy, err := s.catalog.ResolveProxy(ctx, c.Provider)
	if err != nil {
		s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErrNetwork)
		s.router.RecordFailure(ctx, c.Provider, 503, "", err)
		return nil, usage, d, err
	}
	timeout := time.Duration(c.Provider.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	upCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(upCtx, http.MethodPost, target, bytes.NewReader(send))
	if err != nil {
		return nil, usage, d, err
	}
	req.Header = headers
	pinned, err := s.fullStore.PinRouteCall(ctx, in.id, c.Route.ID, time.Now().Add(timeout+time.Minute))
	if err != nil {
		return nil, usage, d, err
	}
	if pinned {
		defer func() {
			done, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if err := s.fullStore.UnpinRouteCall(done, in.id); err != nil {
				s.logger.Error("rerank route release failed", "error", err)
			}
		}()
	}
	d, err = s.startAttempt(ctx, in.id, in.attempt, c.Route, in.prices, in.book, in.options)
	if err != nil {
		return nil, usage, d, err
	}
	resp, err := s.egress.Do(req, egress.RequestOptions{Mode: c.Provider.EgressMode, ProxyRecord: proxy, ExtraSecrets: []string{c.Provider.APIKey}, NoRedirect: true})
	if err != nil {
		if ctx.Err() == nil {
			s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErrNetwork)
		}
		s.router.RecordFailure(ctx, c.Provider, 502, "", err)
		return nil, usage, d, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErr429)
		} else {
			s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErr5xx)
		}
		s.router.RecordFailure(ctx, c.Provider, resp.StatusCode, resp.Header.Get("Retry-After"), nil)
		return nil, usage, d, domain.ErrUpstreamUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxInferenceBodyBytes+1))
	if err != nil || len(raw) > maxInferenceBodyBytes {
		s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErr5xx)
		s.router.RecordFailure(ctx, c.Provider, 502, "", nil)
		return nil, usage, d, domain.ErrUpstreamUnavailable
	}
	body, usage, err := protocol.RewriteRerank(raw, in.request)
	if err == nil && (!rerankMetered(d.book, pricing.Input, usage.InputTokens) || !rerankMetered(d.book, pricing.Searches, usage.Searches)) {
		err = domain.ErrUpstreamUnavailable
	}
	if err != nil {
		s.runtimeOps.RecordUpstreamAttemptError(c.Provider.ID, upstreamErr5xx)
		s.router.RecordFailure(ctx, c.Provider, 502, "", err)
	}
	return body, usage, d, err
}

func (s *Server) settleRerank(id string, ac auth.AuthContext, m domain.Model, c router.Candidate, start time.Time, req protocol.RerankRequest, u protocol.RerankUsage, d dispatchPrice) error {
	q := pricing.Quantities{pricing.Documents: int64(len(req.Documents)), pricing.Calls: 1, pricing.Input: u.InputTokens, pricing.Searches: u.Searches}

	quote, err := d.book.RetailQuote(q)
	if err != nil {
		return err
	}
	lines, err := json.Marshal(quote.Lines)
	if err != nil {
		return err
	}
	replay, err := pricing.EncodeReplayUsage(q, d.options)
	if err != nil {
		return err
	}
	cost, err := d.actualCost(q)
	if err != nil {
		s.logger.Error("rerank purchase requires reconciliation", "request_id", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.finishUsage(ctx, domain.UsageRecord{RequestID: id, UserID: ac.User.ID, APIKeyID: ac.Key.ID, ModelID: m.ID, ProviderID: c.Provider.ID, RouteID: c.Route.ID,
		UpstreamModel: c.Route.UpstreamModel, Protocol: rerankProtocol, Endpoint: rerankEndpoint, LineItems: lines, InputTokens: u.InputTokens, ReplayUsage: replay,
		ChargeMicro: quote.Total, DurationMs: int(time.Since(start).Milliseconds()), StatusCode: 200}, false, cost)
}

func rerankMetered(book pricing.Book, meter pricing.Meter, quantity int64) bool {
	if quantity > 0 {
		return true
	}
	for _, item := range book.Items {
		if item.Meter != meter {
			continue
		}
		for _, tier := range item.Tiers {
			if tier.Price != nil && *tier.Price > 0 {
				return false
			}
		}
	}
	return true
}
