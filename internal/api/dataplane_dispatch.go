package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/ratelimit"
	"github.com/RelayMux/relaymux/internal/router"
)

type dispatchOutcome int

const (
	outcomeDone dispatchOutcome = iota
	outcomeClientAborted
	outcomeTransientFailure
	outcomeTrippedFailure
	outcomeSkipped
)

type deferredProviderFailure struct {
	provider   domain.Provider
	statusCode int
	err        error
}

type inferenceDispatchInput struct {
	reqID          string
	ac             auth.AuthContext
	model          domain.Model
	requestedModel string
	clientProto    domain.ProtocolType
	rawBody        []byte
	canonReq       protocol.CanonicalRequest
	lease          *ratelimit.Lease
	grCfg          domain.GuardrailsSettings
	prices         priceContext
	book           pricing.Book
	reqOpts        pricing.Options
	candidates     []router.Candidate
	seeds          protocol.SessionSeeds
	sessionHash    string
	estInputTokens int64
	startedAt      time.Time
	modelPolicy    domain.ResolvedModelTrafficLimits
	waitBudget     time.Duration
}

type dispatchRunState struct {
	attemptSeq     int
	lastBlockedErr error
	last           router.Candidate
	incompatible   error
	dispatched     bool
	badEmbedding   bool
	tripped        map[string]bool
	deferred       map[string]deferredProviderFailure
}

func (s *Server) acquireModelRateLimit(
	ctx context.Context,
	ac auth.AuthContext,
	model domain.Model,
	estInputTokens int64,
) (*ratelimit.Lease, domain.ResolvedModelTrafficLimits, time.Duration, error) {
	policy := domain.ParseModelTrafficPolicyLenient(model.TrafficPolicyJSON).ResolveForTier(ac.Limits.TierSlug)
	ceiling, err := s.fullStore.TierTrafficCeiling(ctx, ac.Limits.TierSlug)
	if err != nil {
		return nil, policy, 0, err
	}
	totalBudget := time.Duration(domain.MaxTrafficQueueWaitMs) * time.Millisecond
	waitStart := time.Now()
	lease, err := s.ratelimit.AcquireWithPolicy(ctx, ratelimit.AcquireRequest{
		UserID:         ac.User.ID,
		Limits:         ac.Limits,
		Key:            ac.Key,
		ModelID:        model.ID,
		ModelPolicy:    policy,
		TierCeiling:    ceiling,
		EstInputTokens: estInputTokens,
		MaxWaitBudget:  totalBudget,
	})
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			s.runtimeOps.RecordClient499()
		} else if errors.Is(err, domain.ErrRateLimited) || errors.Is(err, domain.ErrConcurrencyLimited) {
			s.runtimeOps.RecordGateway429(err)
		}
		return nil, policy, 0, err
	}
	remaining := totalBudget - time.Since(waitStart)
	if remaining < 0 {
		remaining = 0
	}
	return lease, policy, remaining, nil
}

func usageTotalTokens(u protocol.Usage) int64 {
	total := u.InputTokens + u.OutputTokens + u.CachedInputTokens + u.CacheWriteTokens + u.ReasoningTokens
	if total < 0 {
		return 0
	}
	return total
}

func (s *Server) dispatchInferenceCandidates(w http.ResponseWriter, r *http.Request, in inferenceDispatchInput) {
	tiers := partitionCandidateTiers(in.model.RoutingStrategy, in.candidates)
	maxRounds := 1 + in.modelPolicy.RetryTimes
	state := &dispatchRunState{
		tripped:  make(map[string]bool),
		deferred: make(map[string]deferredProviderFailure),
	}
	if len(in.candidates) > 0 {
		state.last = in.candidates[0]
	}
	remainingBudget := in.waitBudget

	for round := 0; round < maxRounds; round++ {
		if round > 0 {
			s.runtimeOps.RecordPreFirstByteRetry()
		}
		canRetryAgain := round+1 < maxRounds
		roundTransient := false

		for _, tier := range tiers {
			var waitable []router.Candidate
			for _, cand := range tier {
				if state.tripped[cand.Provider.ID] {
					continue
				}
				s.runtimeOps.RecordProviderSeen(cand.Provider)
				permit, status := s.router.AcquireProviderPermit(cand.Provider, in.estInputTokens)
				switch status {
				case router.PermitRateSaturated:
					// Proactive upstream RPM/TPM reached: fail over immediately without tripping circuit.
					s.runtimeOps.RecordShapingSwitch(cand.Provider.ID)
					continue
				case router.PermitSlotSaturated:
					s.runtimeOps.RecordShapingSwitch(cand.Provider.ID)
					if cand.Provider.MaxQueueWaitMs > 0 && remainingBudget > 0 {
						waitable = append(waitable, cand)
					}
					continue
				case router.PermitAcquired:
					out := s.tryDispatchCandidate(w, r, in, state, cand, permit, canRetryAgain)
					if out == outcomeDone || out == outcomeClientAborted {
						return
					}
					if out == outcomeTransientFailure {
						roundTransient = true
					}
				}
			}

			// Bounded wait queue only when every fast-path candidate in this priority tier was exhausted.
			if len(waitable) > 0 && remainingBudget > 0 && r.Context().Err() == nil {
				best := pickShortestQueueCandidate(s.router, waitable)
				waitStart := time.Now()
				permit, status := s.router.AcquireProviderPermitWait(r.Context(), best.Provider, in.estInputTokens, remainingBudget)
				remainingBudget -= time.Since(waitStart)
				if remainingBudget < 0 {
					remainingBudget = 0
				}
				switch status {
				case router.PermitCanceled:
					s.releaseAndRecordFailure(in.reqID, in.ac, in.model, best, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, 499, "client_aborted")
					return
				case router.PermitAcquired:
					out := s.tryDispatchCandidate(w, r, in, state, best, permit, canRetryAgain)
					if out == outcomeDone || out == outcomeClientAborted {
						return
					}
					if out == outcomeTransientFailure {
						roundTransient = true
					}
				case router.PermitTimedOut, router.PermitQueueFull, router.PermitRateSaturated:
					// Never retry queue timeouts across rounds; proceed to lower priority tier instead.
					s.runtimeOps.RecordShapingSwitch(best.Provider.ID)
				}
			}
		}

		if canRetryAgain && roundTransient && r.Context().Err() == nil && remainingBudget > 0 {
			backoff := retryBackoffWithJitter(in.modelPolicy.RetryBackoffMs)
			if backoff > remainingBudget {
				backoff = remainingBudget
			}
			waitStart := time.Now()
			timer := time.NewTimer(backoff)
			select {
			case <-timer.C:
				remainingBudget -= time.Since(waitStart)
				if remainingBudget < 0 {
					remainingBudget = 0
				}
			case <-r.Context().Done():
				timer.Stop()
				s.releaseAndRecordFailure(in.reqID, in.ac, in.model, state.last, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, 499, "client_aborted")
				return
			}
			continue
		}
		break
	}

	// Retries exhausted: now record any deferred transient 5xx/network failures so broken providers enter cooldown.
	for _, df := range state.deferred {
		s.router.RecordFailure(r.Context(), df.provider, df.statusCode, "", df.err)
	}

	// Release the hold before returning the most specific client-safe failure.
	status, code := http.StatusServiceUnavailable, "upstream_unavailable"
	if state.badEmbedding {
		status, code = http.StatusBadGateway, "invalid_embedding_response"
	} else if !state.dispatched && state.lastBlockedErr == nil && state.incompatible != nil {
		status, code = http.StatusBadRequest, "unsupported_protocol"
	}
	s.releaseAndRecordFailure(in.reqID, in.ac, in.model, state.last, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, status, code)

	if state.badEmbedding {
		writeProtocolError(w, in.clientProto, status, code, "upstream did not return valid metered embeddings", in.reqID)
		return
	}
	if code == "unsupported_protocol" {
		writeDomainError(w, in.clientProto, state.incompatible, in.reqID)
		return
	}
	if state.lastBlockedErr != nil && egress.IsBlocked(state.lastBlockedErr) {
		writeDomainError(w, in.clientProto, state.lastBlockedErr, in.reqID)
		return
	}
	writeDomainError(w, in.clientProto, domain.ErrUpstreamUnavailable, in.reqID)
}

func (s *Server) tryDispatchCandidate(
	w http.ResponseWriter,
	r *http.Request,
	in inferenceDispatchInput,
	state *dispatchRunState,
	cand router.Candidate,
	permit *router.ProviderPermit,
	deferTransientCircuit bool,
) dispatchOutcome {
	if !state.dispatched {
		state.last = cand
	}
	releaseSlot := permit.Release

	proxyRec, proxyErr := s.catalog.ResolveProxy(r.Context(), cand.Provider)
	if proxyErr != nil {
		releaseSlot()
		state.lastBlockedErr = proxyErr
		state.tripped[cand.Provider.ID] = true
		s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErrNetwork)
		s.router.RecordFailure(r.Context(), cand.Provider, http.StatusServiceUnavailable, "", proxyErr)
		return outcomeTrippedFailure
	}

	var (
		session      protocol.OutboundSession
		outBody      []byte
		targetURL    string
		upHeaders    http.Header
		upOp         domain.OutboundOperation
		vertexBodies [][]byte
		err          error
	)
	if in.canonReq.Embedding != nil {
		outBody, targetURL, upHeaders, upOp, err = protocol.EncodeEmbeddingUpstream(cand.Provider, in.canonReq, cand.Route.UpstreamModel)
		if err == nil && upOp == domain.OpVertexPredict {
			vertexBodies, err = protocol.VertexPredictionRequests(in.canonReq)
		}
	} else {
		session = in.seeds.ForProvider(cand.Provider, in.canonReq.RawBodyMap)
		outBody, targetURL, upHeaders, err = protocol.PrepareInferenceUpstream(cand.Provider, in.canonReq, in.rawBody, cand.Route.UpstreamModel, session)
	}
	if err != nil {
		releaseSlot()
		if errors.Is(err, domain.ErrUnsupportedProtocol) {
			state.incompatible = err
		}
		return outcomeSkipped
	}

	timeout := time.Duration(cand.Provider.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	upCtx, cancel, stream := s.inferenceContext(r.Context(), in.canonReq.Stream, timeout)
	upReq, err := http.NewRequestWithContext(upCtx, http.MethodPost, targetURL, bytes.NewReader(outBody))
	if err != nil {
		cancel()
		releaseSlot()
		s.recordOrDeferTransient(r.Context(), state, cand.Provider, http.StatusBadGateway, err, deferTransientCircuit)
		return outcomeTransientFailure
	}
	upReq.Header = upHeaders

	pinMargin := time.Minute
	if stream != nil {
		pinMargin = stream.limits.LeaseTTL
	}
	pinExpires := time.Now().Add(timeout + pinMargin)
	pinned, pinErr := s.fullStore.PinRouteCall(r.Context(), in.reqID, cand.Route.ID, pinExpires)
	if pinErr != nil {
		cancel()
		releaseSlot()
		if !errors.Is(pinErr, domain.ErrRouteDraining) {
			s.logger.Error("route admission failed", "error", pinErr)
		}
		return outcomeSkipped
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
			if err := s.fullStore.UnpinRouteCall(done, in.reqID); err != nil {
				s.logger.Error("route release failed", "error", err)
			}
		}
	}

	state.attemptSeq++
	dispatch, err := s.startAttempt(r.Context(), in.reqID, state.attemptSeq, cand.Route, in.prices, in.book, in.reqOpts)
	if err != nil {
		cancel()
		releaseSlot()
		if errors.Is(err, domain.ErrReferenceIncrease) {
			state.lastBlockedErr = err
			return outcomeSkipped
		}
		s.logger.Error("cannot record purchase attempt", "request_id", in.reqID, "error", err)
		s.releaseAndRecordFailure(in.reqID, in.ac, in.model, state.last, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, 503, "purchase_unavailable")
		writeProtocolError(w, in.clientProto, 503, "purchase_unavailable", "unable to process request", in.reqID)
		return outcomeDone
	}
	cand.SessionSource = session.Source
	state.last = cand
	state.dispatched = true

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
			s.releaseAndRecordFailure(in.reqID, in.ac, in.model, cand, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, 499, "client_aborted")
			return outcomeClientAborted
		}
		s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErrNetwork)
		if egress.IsBlocked(err) {
			state.lastBlockedErr = err
			state.tripped[cand.Provider.ID] = true
			s.router.RecordFailure(r.Context(), cand.Provider, http.StatusBadGateway, "", err)
			return outcomeTrippedFailure
		}
		s.recordOrDeferTransient(r.Context(), state, cand.Provider, http.StatusBadGateway, err, deferTransientCircuit)
		return outcomeTransientFailure
	}

	cls := router.ClassifyStatus(resp.StatusCode)
	if cand.Provider.OutboundProfile.CloudProvider != "" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		_ = resp.Body.Close()
		cancel()
		releaseSlot()
		s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErr5xx)
		s.recordOrDeferTransient(r.Context(), state, cand.Provider, http.StatusBadGateway, nil, deferTransientCircuit)
		return outcomeTransientFailure
	}
	if cls == router.StatusRetryable || cls == router.StatusAuthCircuit {
		retryAfter := resp.Header.Get("Retry-After")
		if stream == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		}
		_ = resp.Body.Close()
		cancel()
		releaseSlot()
		if resp.StatusCode == http.StatusTooManyRequests {
			s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErr429)
		} else {
			s.runtimeOps.RecordUpstreamAttemptError(cand.Provider.ID, upstreamErr5xx)
		}
		// 401/402/403 and 429 trip circuit immediately and must never be hammered again in retries.
		if cls == router.StatusAuthCircuit || resp.StatusCode == http.StatusTooManyRequests {
			state.tripped[cand.Provider.ID] = true
			delete(state.deferred, cand.Provider.ID)
			s.router.RecordFailure(r.Context(), cand.Provider, resp.StatusCode, retryAfter, nil)
			return outcomeTrippedFailure
		}
		s.recordOrDeferTransient(r.Context(), state, cand.Provider, resp.StatusCode, nil, deferTransientCircuit)
		return outcomeTransientFailure
	}

	if cls == router.StatusClientError {
		errPayload := readInferenceRejection(resp.Body, stream, timeout)
		_ = resp.Body.Close()
		cancel()
		releaseSlot()
		s.releaseAndRecordFailure(in.reqID, in.ac, in.model, cand, in.clientProto, r.URL.Path, in.canonReq.Stream, in.startedAt, resp.StatusCode, "upstream_client_error")
		message := "upstream rejected the request"
		if cand.Provider.OutboundProfile.CloudProvider == "" {
			message = sanitizeUpstreamError(errPayload, cand.Provider, cand.Route.UpstreamModel, in.requestedModel, session.ID)
		}
		writeProtocolError(w, in.clientProto, resp.StatusCode, "upstream_invalid_request", message, in.reqID)
		return outcomeDone
	}

	recordTokens := func(actualTotal int64) {
		in.lease.RecordActualTokens(actualTotal)
		permit.RecordActualTokens(actualTotal)
	}

	if in.canonReq.Embedding != nil {
		body, usage, responseErr := readEmbeddingResponse(resp, in.canonReq, upOp, dispatch, cand.Provider)
		_ = resp.Body.Close()
		cancel()
		releaseSlot()
		if responseErr != nil {
			state.badEmbedding = true
			s.recordOrDeferTransient(r.Context(), state, cand.Provider, http.StatusBadGateway, responseErr, deferTransientCircuit)
			return outcomeTransientFailure
		}
		recordTokens(usageTotalTokens(usage))
		if !s.settleInference(r, in.reqID, in.ac, in.model, dispatch, cand, in.clientProto, false, in.startedAt, usage, 0, 0, http.StatusOK, "") {
			writeProtocolError(w, in.clientProto, http.StatusBadGateway, "upstream_error", "embedding settlement failed", in.reqID)
			return outcomeDone
		}
		s.router.RecordSuccess(r.Context(), cand, in.model, in.sessionHash)
		w.Header().Set("X-RelayMux-Request-Id", in.reqID)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
		return outcomeDone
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
			in.lease.Release()
		}
	}
	s.relayAndSettle(w, r, resp, in.reqID, in.ac, in.model, in.requestedModel, dispatch, cand, in.clientProto, stream, releaseAttempt, recordTokens, in.estInputTokens, in.startedAt, in.grCfg, session, bindingHash(in.sessionHash, session), scrubSecrets)
	if stream == nil {
		releaseAttempt()
	}
	return outcomeDone
}

func (s *Server) recordOrDeferTransient(ctx context.Context, state *dispatchRunState, provider domain.Provider, statusCode int, err error, deferCircuit bool) {
	if deferCircuit {
		state.deferred[provider.ID] = deferredProviderFailure{provider: provider, statusCode: statusCode, err: err}
		return
	}
	delete(state.deferred, provider.ID)
	s.router.RecordFailure(ctx, provider, statusCode, "", err)
}

func partitionCandidateTiers(strategy domain.RoutingStrategy, candidates []router.Candidate) [][]router.Candidate {
	if len(candidates) == 0 {
		return nil
	}
	var tiers [][]router.Candidate
	tierClass := func(c router.Candidate) (int, int) {
		if c.IsCooling {
			return 2, c.Route.Priority
		}
		if c.IsLossy {
			if strategy == domain.RoutingWeighted {
				return 1, 0
			}
			return 1, c.Route.Priority
		}
		if strategy == domain.RoutingWeighted {
			return 0, 0
		}
		return 0, c.Route.Priority
	}
	cur := []router.Candidate{candidates[0]}
	curCat, curPri := tierClass(candidates[0])
	for _, c := range candidates[1:] {
		cat, pri := tierClass(c)
		if cat == curCat && pri == curPri {
			cur = append(cur, c)
		} else {
			tiers = append(tiers, cur)
			cur = []router.Candidate{c}
			curCat, curPri = cat, pri
		}
	}
	tiers = append(tiers, cur)
	return tiers
}

func pickShortestQueueCandidate(rt *router.Router, list []router.Candidate) router.Candidate {
	best := list[0]
	bestDepth := rt.ProviderQueueDepth(best.Provider.ID)
	for _, c := range list[1:] {
		if d := rt.ProviderQueueDepth(c.Provider.ID); d < bestDepth {
			best = c
			bestDepth = d
		}
	}
	return best
}

func retryBackoffWithJitter(backoffMs int) time.Duration {
	if backoffMs < domain.MinModelRetryBackoffMs {
		backoffMs = domain.DefaultRetryBackoffMs
	}
	base := float64(backoffMs)
	// ±20% jitter avoids synchronized retry thundering herds.
	factor := 0.8 + rand.Float64()*0.4
	return time.Duration(base*factor) * time.Millisecond
}
