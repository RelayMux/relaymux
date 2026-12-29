package router

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	defaultCooldown      = 30 * time.Second
	authCooldown         = 60 * time.Second
	minRetryAfter        = 5 * time.Second
	maxCooldown          = 120 * time.Second
	maxStickyEntries     = 5000
	cooldownPersistDelta = 5 * time.Second
)

// StatusClass categorizes upstream HTTP status codes for failover & circuit breaking.
type StatusClass int

const (
	StatusSuccess StatusClass = iota
	StatusRetryable
	StatusAuthCircuit
	StatusClientError
)

// ClassifyStatus maps HTTP status codes into deterministic router actions.
func ClassifyStatus(status int) StatusClass {
	if status >= 200 && status < 300 {
		return StatusSuccess
	}
	switch status {
	case 401, 402, 403:
		return StatusAuthCircuit
	case 408, 429, 500, 502, 503, 504:
		return StatusRetryable
	default:
		if status >= 500 {
			return StatusRetryable
		}
		return StatusClientError
	}
}

// MarginDecision lets higher layers (e.g. M2 Margin Guard) plug in lossy/blocked classification
// without violating the L2 -> L3 DAG boundary.
type MarginDecision struct {
	Blocked bool
	IsLossy bool
}

// MarginEvaluator optionally scores a route before scheduling.
type MarginEvaluator func(model domain.Model, candidate domain.RouteWithProvider) MarginDecision

// SelectRequest specifies routing context for a single inference request.
type SelectRequest struct {
	Model           domain.Model
	Zone            string
	SessionHash     string
	FirstTurnHash   string
	FingerprintOnly bool
	Evaluate        MarginEvaluator
}

// Candidate wraps an ordered route candidate and router scheduling metadata.
type Candidate struct {
	SessionSource    string
	Route            domain.ModelRoute
	Provider         domain.Provider
	IsLossy          bool
	IsCooling        bool
	IsTopHealthyTier bool
}

type cooldownEntry struct {
	until  time.Time
	status int
	reason string
}

type stickyEntry struct {
	routeID    string
	providerID string
	expiresAt  time.Time
}

// Router implements Model-First route selection, zone affinity, sticky cache locality,
// per-provider concurrency caps, proactive RPM/TPM shaping, circuit breakers, and Retry-After cooldowns.
type Router struct {
	store                *store.Store
	mu                   sync.Mutex
	cooldowns            map[string]cooldownEntry
	sticky               map[string]stickyEntry
	slotMu               sync.Mutex
	inFlight             map[string]int
	slotWaiters          map[string][]*providerWaiter
	rpmRings             map[string]*minuteRing
	tpmRings             map[string]*minuteRing
	nowFn                func() time.Time
	randFloat            func() float64
	shapingRateSaturated atomic.Uint64
	shapingSlotSaturated atomic.Uint64
	queueAdmitted        atomic.Uint64
	queueTimedOut        atomic.Uint64
	queueFull            atomic.Uint64
	queueCanceled        atomic.Uint64
	circuitTrips         atomic.Uint64
}

// New creates a Model-First Router backed by Store.
func New(st *store.Store) *Router {
	return &Router{
		store:       st,
		cooldowns:   make(map[string]cooldownEntry),
		inFlight:    make(map[string]int),
		slotWaiters: make(map[string][]*providerWaiter),
		rpmRings:    make(map[string]*minuteRing),
		tpmRings:    make(map[string]*minuteRing),
		sticky:      make(map[string]stickyEntry),
		nowFn:       time.Now,
		randFloat:   rand.Float64,
	}
}

// ParseRetryAfter parses an upstream Retry-After header (seconds or HTTP-date) clamped to [5s, 120s].
func ParseRetryAfter(raw string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if sec, err := strconv.ParseFloat(trimmed, 64); err == nil && sec > 0 {
		d := time.Duration(sec * float64(time.Second))
		return clampDuration(d, minRetryAfter, maxCooldown)
	}
	if t, err := http.ParseTime(trimmed); err == nil && t.After(now) {
		return clampDuration(t.Sub(now), minRetryAfter, maxCooldown)
	}
	return 0
}

// SelectCandidates returns an ordered failover list for req.Model.
func (r *Router) SelectCandidates(ctx context.Context, req SelectRequest) ([]Candidate, error) {
	allRoutes, err := r.store.ListRoutesForModel(ctx, req.Model.ID, true)
	if err != nil {
		return nil, err
	}

	var enabled []domain.RouteWithProvider
	for _, rp := range allRoutes {
		if rp.Route.Enabled && rp.Provider.Enabled &&
			(rp.Route.DrainState == "" || rp.Route.DrainState == domain.RouteDrainActive) {
			enabled = append(enabled, rp)
		}
	}
	if len(enabled) == 0 {
		return nil, domain.ErrNoRoutes
	}

	now := r.nowFn()
	var healthySafe, healthyLossy, cooling []Candidate
	coolingUntil := make(map[string]time.Time)

	for _, rp := range enabled {
		var decision MarginDecision
		if req.Evaluate != nil {
			decision = req.Evaluate(req.Model, rp)
		}
		if decision.Blocked {
			continue
		}
		if decision.IsLossy && !rp.Route.AllowLossyFailover {
			continue
		}

		cand := Candidate{
			Route:    rp.Route,
			Provider: rp.Provider,
			IsLossy:  decision.IsLossy,
		}
		if until, ok := r.activeCooldown(rp.Provider.ID, rp.Provider.CircuitOpenUntil, now); ok {
			cand.IsCooling = true
			coolingUntil[rp.Route.ID] = until
			cooling = append(cooling, cand)
		} else if decision.IsLossy {
			healthyLossy = append(healthyLossy, cand)
		} else {
			healthySafe = append(healthySafe, cand)
		}
	}

	if len(healthySafe) == 0 && len(healthyLossy) == 0 && len(cooling) == 0 {
		return nil, domain.ErrMarginInversion
	}

	zone := strings.ToLower(strings.TrimSpace(req.Zone))
	orderedSafe := r.orderHealthy(req.Model, healthySafe, zone)
	orderedLossy := r.orderHealthy(req.Model, healthyLossy, zone)

	sort.SliceStable(cooling, func(i, j int) bool {
		return coolingUntil[cooling[i].Route.ID].Before(coolingUntil[cooling[j].Route.ID])
	})

	// Determine best healthy non-lossy priority for failover sticky validation.
	bestPri := 0
	if len(orderedSafe) > 0 {
		bestPri = orderedSafe[0].Route.Priority
		for _, c := range orderedSafe {
			if c.Route.Priority < bestPri {
				bestPri = c.Route.Priority
			}
		}
		for i := range orderedSafe {
			if req.Model.RoutingStrategy == domain.RoutingWeighted || orderedSafe[i].Route.Priority == bestPri {
				orderedSafe[i].IsTopHealthyTier = true
			}
		}
	}

	// Apply sticky affinity only to healthy non-lossy routes; evict stale backup locks in failover mode.
	if req.Model.StickyEnabled && req.SessionHash != "" && len(orderedSafe) > 0 {
		orderedSafe = r.applySticky(req, orderedSafe, cooling, bestPri, now)
	}

	out := make([]Candidate, 0, len(orderedSafe)+len(orderedLossy)+len(cooling))
	out = append(out, orderedSafe...)
	out = append(out, orderedLossy...)
	out = append(out, cooling...)
	return out, nil
}

func (r *Router) orderHealthy(model domain.Model, list []Candidate, zone string) []Candidate {
	if len(list) <= 1 {
		cp := make([]Candidate, len(list))
		copy(cp, list)
		return cp
	}
	if zone == "" {
		return r.orderPartition(model.RoutingStrategy, list)
	}
	var matchZone, otherZone []Candidate
	for _, c := range list {
		if strings.EqualFold(strings.TrimSpace(c.Route.Zone), zone) {
			matchZone = append(matchZone, c)
		} else {
			otherZone = append(otherZone, c)
		}
	}
	ordered := make([]Candidate, 0, len(list))
	ordered = append(ordered, r.orderPartition(model.RoutingStrategy, matchZone)...)
	ordered = append(ordered, r.orderPartition(model.RoutingStrategy, otherZone)...)
	return ordered
}

func (r *Router) orderPartition(strategy domain.RoutingStrategy, list []Candidate) []Candidate {
	if len(list) <= 1 {
		cp := make([]Candidate, len(list))
		copy(cp, list)
		return cp
	}
	if strategy == domain.RoutingWeighted {
		return r.weightedShuffle(list)
	}
	// Failover: sort ascending by Priority; weighted-shuffle routes sharing equal priority.
	groups := make(map[int][]Candidate)
	var pris []int
	for _, c := range list {
		if _, exists := groups[c.Route.Priority]; !exists {
			pris = append(pris, c.Route.Priority)
		}
		groups[c.Route.Priority] = append(groups[c.Route.Priority], c)
	}
	sort.Ints(pris)
	out := make([]Candidate, 0, len(list))
	for _, pri := range pris {
		out = append(out, r.weightedShuffle(groups[pri])...)
	}
	return out
}

func (r *Router) weightedShuffle(items []Candidate) []Candidate {
	pool := make([]Candidate, len(items))
	copy(pool, items)
	out := make([]Candidate, 0, len(pool))
	for len(pool) > 0 {
		total := 0
		for _, c := range pool {
			w := c.Route.Weight
			if w <= 0 {
				w = 1
			}
			total += w
		}
		pick := r.randFloat() * float64(total)
		idx := len(pool) - 1
		for i, c := range pool {
			w := c.Route.Weight
			if w <= 0 {
				w = 1
			}
			pick -= float64(w)
			if pick < 0 {
				idx = i
				break
			}
		}
		out = append(out, pool[idx])
		pool = append(pool[:idx], pool[idx+1:]...)
	}
	return out
}

func (r *Router) applySticky(req SelectRequest, safe, cooling []Candidate, bestPri int, now time.Time) []Candidate {
	model := req.Model
	stickyKey, hit, ok := r.lookupSticky(req, now)
	if !ok {
		return safe
	}

	idx := -1
	for i, c := range safe {
		if c.Route.ID == hit.routeID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		pinned := safe[idx]
		if req.FingerprintOnly && !acceptsFingerprint(pinned.Provider) {
			return safe
		}
		// In failover mode, release sticky lock on a lower-priority backup once a primary recovers.
		if model.RoutingStrategy != domain.RoutingWeighted && pinned.Route.Priority > bestPri {
			r.mu.Lock()
			delete(r.sticky, stickyKey)
			r.mu.Unlock()
			return safe
		}
		if idx > 0 {
			reordered := make([]Candidate, 0, len(safe))
			reordered = append(reordered, pinned)
			reordered = append(reordered, safe[:idx]...)
			reordered = append(reordered, safe[idx+1:]...)
			return reordered
		}
		return safe
	}

	if model.RoutingStrategy != domain.RoutingWeighted {
		inCooling := false
		for _, c := range cooling {
			if c.Route.ID == hit.routeID {
				inCooling = true
				break
			}
		}
		if !inCooling {
			r.mu.Lock()
			delete(r.sticky, stickyKey)
			r.mu.Unlock()
		}
	}
	return safe
}

// AcquireProviderSlot enforces providers.max_concurrency; returns nil when saturated.
func (r *Router) AcquireProviderSlot(providerID string, maxConcurrency int) func() {
	r.slotMu.Lock()
	if r.inFlight[providerID] >= providerSlotLimit(maxConcurrency) {
		r.slotMu.Unlock()
		r.shapingSlotSaturated.Add(1)
		return nil
	}
	r.inFlight[providerID]++
	r.recordRPMLocked(providerID, r.nowFn().Unix())
	r.slotMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.slotMu.Lock()
			r.releaseSlotLocked(providerID)
			r.slotMu.Unlock()
		})
	}
}

// ProviderSlotAvailable is an admission hint for work that will acquire a slot when dispatched.
func (r *Router) ProviderSlotAvailable(providerID string, maxConcurrency int) bool {
	r.slotMu.Lock()
	defer r.slotMu.Unlock()
	return r.inFlight[providerID] < providerSlotLimit(maxConcurrency)
}

func providerSlotLimit(maxConcurrency int) int {
	if maxConcurrency <= 0 {
		return 20
	}
	return maxConcurrency
}

// RecordSuccess resets provider circuit state and binds sticky affinity when eligible.
func (r *Router) RecordSuccess(ctx context.Context, cand Candidate, model domain.Model, sessionHash string) {
	r.mu.Lock()
	_, hadCooldown := r.cooldowns[cand.Provider.ID]
	delete(r.cooldowns, cand.Provider.ID)
	if model.StickyEnabled && sessionHash != "" && !cand.IsLossy && cand.IsTopHealthyTier {
		ttl := time.Duration(model.StickyTTLSec) * time.Second
		if ttl < time.Minute {
			ttl = 30 * time.Minute
		}
		now := r.nowFn()
		r.sticky[model.ID+":"+sessionHash] = stickyEntry{
			routeID:    cand.Route.ID,
			providerID: cand.Provider.ID,
			expiresAt:  now.Add(ttl),
		}
		if len(r.sticky) > maxStickyEntries {
			for k, v := range r.sticky {
				if !now.Before(v.expiresAt) {
					delete(r.sticky, k)
				}
			}
		}
	}
	r.mu.Unlock()

	if hadCooldown || cand.Provider.HealthStatus != "healthy" {
		_ = r.store.RecordProviderHealth(ctx, cand.Provider.ID, "healthy", "", nil)
	}
}

// RecordFailure trips provider circuit cooldown respecting Retry-After and credential scrubbing.
func (r *Router) RecordFailure(ctx context.Context, provider domain.Provider, statusCode int, retryAfterHeader string, err error) {
	now := r.nowFn()
	dur := defaultCooldown
	switch ClassifyStatus(statusCode) {
	case StatusAuthCircuit:
		dur = authCooldown
	case StatusRetryable:
		if statusCode == http.StatusTooManyRequests {
			if parsed := ParseRetryAfter(retryAfterHeader, now); parsed > 0 {
				dur = parsed
			}
		}
	}
	reason := fmt.Sprintf("HTTP %d", statusCode)
	if err != nil {
		reason = egress.ScrubCredentials(err.Error(), provider.APIKey)
	}
	if len(reason) > 240 {
		reason = reason[:240]
	}
	until := now.UTC().Add(dur)
	newClass := ClassifyStatus(statusCode)

	r.mu.Lock()
	prev, hadPrev := r.cooldowns[provider.ID]
	newlyTripped := !hadPrev || !prev.until.After(now)
	shouldPersist := true
	if hadPrev && prev.until.After(now) {
		upgradingAuth := newClass == StatusAuthCircuit && ClassifyStatus(prev.status) != StatusAuthCircuit
		extending := until.Sub(prev.until) >= cooldownPersistDelta
		if !upgradingAuth && !extending {
			shouldPersist = false
		}
		if prev.until.After(until) {
			until = prev.until
		}
	}
	r.cooldowns[provider.ID] = cooldownEntry{until: until, status: statusCode, reason: reason}
	if newlyTripped {
		r.circuitTrips.Add(1)
	}
	if len(r.sticky) > 0 {
		for k, v := range r.sticky {
			if v.providerID == provider.ID {
				delete(r.sticky, k)
			}
		}
	}
	r.mu.Unlock()

	if shouldPersist {
		_ = r.store.RecordProviderHealth(ctx, provider.ID, "circuit_open", reason, &until)
	}
}

// ResetProviderCircuit clears both in-memory and persisted circuit state.
func (r *Router) ResetProviderCircuit(ctx context.Context, providerID string) error {
	r.mu.Lock()
	delete(r.cooldowns, providerID)
	r.mu.Unlock()
	return r.store.ResetProviderCircuit(ctx, providerID)
}

func (r *Router) activeCooldown(providerID string, persistedUntil *time.Time, now time.Time) (time.Time, bool) {
	r.mu.Lock()
	if mem, ok := r.cooldowns[providerID]; ok {
		if mem.until.After(now) {
			r.mu.Unlock()
			return mem.until, true
		}
		delete(r.cooldowns, providerID)
	}
	r.mu.Unlock()

	if persistedUntil != nil && persistedUntil.After(now) {
		return *persistedUntil, true
	}
	return time.Time{}, false
}

func clampDuration(d, minD, maxD time.Duration) time.Duration {
	if d < minD {
		return minD
	}
	if d > maxD {
		return maxD
	}
	return d
}
