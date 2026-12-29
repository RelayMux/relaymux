package router

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const maxProviderWaitBudget = time.Duration(domain.MaxTrafficQueueWaitMs) * time.Millisecond

// PermitStatus reports the outcome of acquiring a provider dispatch permit.
type PermitStatus int

const (
	PermitAcquired PermitStatus = iota
	PermitSlotSaturated
	PermitRateSaturated
	PermitQueueFull
	PermitTimedOut
	PermitCanceled
)

// ProviderPermit holds a provider concurrency slot and optional TPM settlement hook.
type ProviderPermit struct {
	release      func()
	once         sync.Once
	recordTokens func(actualTotalTokens int64)
	tokensOnce   sync.Once
}

// Release frees the provider concurrency slot idempotently and wakes the next queued waiter.
func (p *ProviderPermit) Release() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		if p.release != nil {
			p.release()
		}
	})
}

// RecordActualTokens reconciles estimated input tokens against settled total tokens in the
// provider's proactive TPM ring. Safe to call after Release().
func (p *ProviderPermit) RecordActualTokens(actualTotalTokens int64) {
	if p == nil {
		return
	}
	p.tokensOnce.Do(func() {
		if p.recordTokens != nil {
			p.recordTokens(actualTotalTokens)
		}
	})
}

type providerWaiter struct {
	ch chan struct{}
}

type minuteRing struct {
	buckets [60]int64
	lastSec int64
}

func (m *minuteRing) advance(nowSec int64) {
	if m.lastSec == 0 {
		m.lastSec = nowSec
		return
	}
	if nowSec <= m.lastSec {
		return
	}
	if nowSec-m.lastSec >= 60 {
		clear(m.buckets[:])
	} else {
		for s := m.lastSec + 1; s <= nowSec; s++ {
			m.buckets[s%60] = 0
		}
	}
	m.lastSec = nowSec
}

func (m *minuteRing) sum(nowSec int64) int64 {
	m.advance(nowSec)
	var total int64
	for _, v := range m.buckets {
		total += v
	}
	return total
}

func (m *minuteRing) add(nowSec int64, delta int64) {
	m.advance(nowSec)
	if delta >= 0 {
		m.buckets[nowSec%60] += delta
		return
	}
	rem := -delta
	for age := int64(0); age < 60 && rem > 0; age++ {
		sec := nowSec - age
		if sec < 0 {
			break
		}
		idx := sec % 60
		if m.buckets[idx] >= rem {
			m.buckets[idx] -= rem
			rem = 0
		} else {
			rem -= m.buckets[idx]
			m.buckets[idx] = 0
		}
	}
}

// ProviderShapingAvailable is a non-blocking hint checking both concurrency and proactive RPM/TPM capacity.
func (r *Router) ProviderShapingAvailable(provider domain.Provider, estInputTokens int64) bool {
	if estInputTokens < 0 {
		estInputTokens = 0
	}
	r.slotMu.Lock()
	defer r.slotMu.Unlock()
	if r.inFlight[provider.ID] >= providerSlotLimit(provider.MaxConcurrency) {
		return false
	}
	return r.providerRateAvailableLocked(provider, estInputTokens, r.nowFn().Unix())
}

// ProviderQueueDepth returns the current bounded wait queue depth for a provider.
func (r *Router) ProviderQueueDepth(providerID string) int {
	r.slotMu.Lock()
	defer r.slotMu.Unlock()
	return len(r.slotWaiters[providerID])
}

// AcquireProviderPermit atomically checks proactive RPM/TPM and concurrency slots without waiting.
// Proactive RPM/TPM saturation returns PermitRateSaturated so callers fail over without tripping the circuit breaker.
func (r *Router) AcquireProviderPermit(provider domain.Provider, estInputTokens int64) (*ProviderPermit, PermitStatus) {
	if estInputTokens < 0 {
		estInputTokens = 0
	}
	r.slotMu.Lock()
	permit, status := r.tryAcquirePermitLocked(provider, estInputTokens)
	r.slotMu.Unlock()
	switch status {
	case PermitRateSaturated:
		r.shapingRateSaturated.Add(1)
	case PermitSlotSaturated:
		r.shapingSlotSaturated.Add(1)
	}
	return permit, status
}

// AcquireProviderPermitWait acquires a provider permit, waiting in a bounded FIFO queue when only
// concurrency slots are saturated and provider.MaxQueueWaitMs > 0. Never queues on proactive RPM/TPM limits.
func (r *Router) AcquireProviderPermitWait(ctx context.Context, provider domain.Provider, estInputTokens int64, maxWait time.Duration) (*ProviderPermit, PermitStatus) {
	if err := ctx.Err(); err != nil {
		return nil, PermitCanceled
	}
	if estInputTokens < 0 {
		estInputTokens = 0
	}
	wait := time.Duration(provider.MaxQueueWaitMs) * time.Millisecond
	if wait > maxProviderWaitBudget {
		wait = maxProviderWaitBudget
	}
	if maxWait > 0 && wait > maxWait {
		wait = maxWait
	}
	if wait <= 0 {
		return r.AcquireProviderPermit(provider, estInputTokens)
	}

	maxDepth := provider.MaxQueueDepth
	if maxDepth <= 0 {
		maxDepth = max(4, providerSlotLimit(provider.MaxConcurrency)*2)
	}
	deadline := r.nowFn().Add(wait)
	waited := false

	for {
		r.slotMu.Lock()
		permit, status := r.tryAcquirePermitLocked(provider, estInputTokens)
		if status != PermitSlotSaturated {
			r.slotMu.Unlock()
			switch status {
			case PermitAcquired:
				if waited {
					r.queueAdmitted.Add(1)
				}
			case PermitRateSaturated:
				r.shapingRateSaturated.Add(1)
			}
			return permit, status
		}
		if len(r.slotWaiters[provider.ID]) >= maxDepth {
			r.slotMu.Unlock()
			r.queueFull.Add(1)
			return nil, PermitQueueFull
		}
		w := &providerWaiter{ch: make(chan struct{}, 1)}
		r.slotWaiters[provider.ID] = append(r.slotWaiters[provider.ID], w)
		r.slotMu.Unlock()
		waited = true

		remaining := deadline.Sub(r.nowFn())
		if remaining <= 0 {
			r.removeSlotWaiter(provider.ID, w)
			r.queueTimedOut.Add(1)
			return nil, PermitTimedOut
		}
		timer := time.NewTimer(remaining)
		select {
		case <-w.ch:
			timer.Stop()
			if ctx.Err() != nil {
				r.slotMu.Lock()
				r.wakeNextSlotWaiterLocked(provider.ID)
				r.slotMu.Unlock()
				r.queueCanceled.Add(1)
				return nil, PermitCanceled
			}
		case <-timer.C:
			r.removeSlotWaiter(provider.ID, w)
			r.queueTimedOut.Add(1)
			return nil, PermitTimedOut
		case <-ctx.Done():
			timer.Stop()
			r.removeSlotWaiter(provider.ID, w)
			r.queueCanceled.Add(1)
			return nil, PermitCanceled
		}
	}
}

func (r *Router) providerRateAvailableLocked(provider domain.Provider, estInputTokens, nowSec int64) bool {
	if provider.RPMLimit > 0 {
		if ring := r.rpmRings[provider.ID]; ring != nil && ring.sum(nowSec) >= int64(provider.RPMLimit) {
			return false
		}
	}
	if provider.TPMLimit > 0 {
		limit := int64(provider.TPMLimit)
		var used int64
		if ring := r.tpmRings[provider.ID]; ring != nil {
			used = ring.sum(nowSec)
		}
		if used >= limit || (estInputTokens > 0 && used+estInputTokens > limit) {
			return false
		}
	}
	return true
}

func (r *Router) recordRPMLocked(providerID string, nowSec int64) {
	ring := r.rpmRings[providerID]
	if ring == nil {
		ring = &minuteRing{lastSec: nowSec}
		r.rpmRings[providerID] = ring
	}
	ring.add(nowSec, 1)
}

func (r *Router) tryAcquirePermitLocked(provider domain.Provider, estInputTokens int64) (*ProviderPermit, PermitStatus) {
	nowSec := r.nowFn().Unix()
	if !r.providerRateAvailableLocked(provider, estInputTokens, nowSec) {
		return nil, PermitRateSaturated
	}
	if r.inFlight[provider.ID] >= providerSlotLimit(provider.MaxConcurrency) {
		return nil, PermitSlotSaturated
	}
	r.inFlight[provider.ID]++
	// Always record 1m RPM and TPM rings even when limits are unset (0) for live runtime visibility.
	r.recordRPMLocked(provider.ID, nowSec)
	if estInputTokens > 0 {
		ring := r.tpmRings[provider.ID]
		if ring == nil {
			ring = &minuteRing{lastSec: nowSec}
			r.tpmRings[provider.ID] = ring
		}
		ring.add(nowSec, estInputTokens)
	}

	provID := provider.ID
	recordedEst := estInputTokens
	permit := &ProviderPermit{
		release: func() {
			r.slotMu.Lock()
			r.releaseSlotLocked(provID)
			r.slotMu.Unlock()
		},
		recordTokens: func(actualTotalTokens int64) {
			if actualTotalTokens < 0 {
				actualTotalTokens = 0
			}
			delta := actualTotalTokens - recordedEst
			if delta == 0 {
				return
			}
			r.slotMu.Lock()
			sec := r.nowFn().Unix()
			ring := r.tpmRings[provID]
			if ring == nil && delta > 0 {
				ring = &minuteRing{lastSec: sec}
				r.tpmRings[provID] = ring
			}
			if ring != nil {
				ring.add(sec, delta)
			}
			r.slotMu.Unlock()
		},
	}
	return permit, PermitAcquired
}

func (r *Router) releaseSlotLocked(providerID string) {
	next := r.inFlight[providerID] - 1
	if next <= 0 {
		delete(r.inFlight, providerID)
	} else {
		r.inFlight[providerID] = next
	}
	r.wakeNextSlotWaiterLocked(providerID)
}

func (r *Router) wakeNextSlotWaiterLocked(providerID string) {
	q := r.slotWaiters[providerID]
	if len(q) == 0 {
		return
	}
	head := q[0]
	if len(q) == 1 {
		delete(r.slotWaiters, providerID)
	} else {
		copy(q, q[1:])
		q[len(q)-1] = nil
		r.slotWaiters[providerID] = q[:len(q)-1]
	}
	select {
	case head.ch <- struct{}{}:
	default:
	}
}

func (r *Router) removeSlotWaiter(providerID string, target *providerWaiter) {
	r.slotMu.Lock()
	defer r.slotMu.Unlock()
	q := r.slotWaiters[providerID]
	for i, w := range q {
		if w == target {
			if len(q) == 1 {
				delete(r.slotWaiters, providerID)
			} else {
				copy(q[i:], q[i+1:])
				q[len(q)-1] = nil
				r.slotWaiters[providerID] = q[:len(q)-1]
			}
			return
		}
	}
	// Target was already popped by a concurrent release; forward wakeup to the next waiter.
	r.wakeNextSlotWaiterLocked(providerID)
}

// ProviderRuntimeSnapshot captures live in-memory utilization and circuit state for one provider.
type ProviderRuntimeSnapshot struct {
	ProviderID          string `json:"provider_id"`
	InFlight            int    `json:"in_flight"`
	QueueDepth          int    `json:"queue_depth"`
	RPM1m               int64  `json:"rpm_1m"`
	TPM1m               int64  `json:"tpm_1m"`
	CircuitOpen         bool   `json:"circuit_open"`
	CircuitRemainingSec int    `json:"circuit_remaining_sec"`
	CircuitStatusCode   int    `json:"circuit_status_code,omitempty"`
	CircuitReason       string `json:"circuit_reason,omitempty"`
}

// QueueMetrics summarizes provider wait-queue outcomes since process start.
type QueueMetrics struct {
	Admitted  uint64 `json:"admitted"`
	TimedOut  uint64 `json:"timed_out"`
	QueueFull uint64 `json:"queue_full"`
	Canceled  uint64 `json:"canceled"`
}

// Snapshot exposes pure in-memory router pressure, proactive shaping counts, and active circuits.
type Snapshot struct {
	OpenCircuitsCount    int                       `json:"open_circuits_count"`
	CircuitTrips         uint64                    `json:"circuit_trips"`
	ShapingRateSaturated uint64                    `json:"shaping_rate_saturated"`
	ShapingSlotSaturated uint64                    `json:"shaping_slot_saturated"`
	Queue                QueueMetrics              `json:"queue"`
	Providers            []ProviderRuntimeSnapshot `json:"providers"`
}

// Snapshot collects live provider pressure and router counters without database I/O.
func (r *Router) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{}
	}
	now := r.nowFn()
	nowSec := now.Unix()
	byID := make(map[string]*ProviderRuntimeSnapshot)
	ensure := func(id string) *ProviderRuntimeSnapshot {
		p, ok := byID[id]
		if !ok {
			p = &ProviderRuntimeSnapshot{ProviderID: id}
			byID[id] = p
		}
		return p
	}

	r.slotMu.Lock()
	for id, n := range r.inFlight {
		if n > 0 {
			ensure(id).InFlight = n
		}
	}
	for id, q := range r.slotWaiters {
		if len(q) > 0 {
			ensure(id).QueueDepth = len(q)
		}
	}
	for id, ring := range r.rpmRings {
		if ring == nil {
			continue
		}
		if sum := ring.sum(nowSec); sum > 0 {
			ensure(id).RPM1m = sum
		} else if nowSec-ring.lastSec >= 300 {
			delete(r.rpmRings, id)
		}
	}
	for id, ring := range r.tpmRings {
		if ring == nil {
			continue
		}
		if sum := ring.sum(nowSec); sum > 0 {
			ensure(id).TPM1m = sum
		} else if nowSec-ring.lastSec >= 300 {
			delete(r.tpmRings, id)
		}
	}
	r.slotMu.Unlock()

	openCircuits := 0
	r.mu.Lock()
	for id, cd := range r.cooldowns {
		if cd.until.After(now) {
			p := ensure(id)
			p.CircuitOpen = true
			rem := int(math.Ceil(cd.until.Sub(now).Seconds()))
			if rem < 1 {
				rem = 1
			}
			p.CircuitRemainingSec = rem
			p.CircuitStatusCode = cd.status
			p.CircuitReason = cd.reason
			openCircuits++
		} else {
			delete(r.cooldowns, id)
		}
	}
	r.mu.Unlock()

	providers := make([]ProviderRuntimeSnapshot, 0, len(byID))
	for _, p := range byID {
		providers = append(providers, *p)
	}
	sort.Slice(providers, func(i, j int) bool {
		return providers[i].ProviderID < providers[j].ProviderID
	})
	return Snapshot{
		OpenCircuitsCount:    openCircuits,
		CircuitTrips:         r.circuitTrips.Load(),
		ShapingRateSaturated: r.shapingRateSaturated.Load(),
		ShapingSlotSaturated: r.shapingSlotSaturated.Load(),
		Queue: QueueMetrics{
			Admitted:  r.queueAdmitted.Load(),
			TimedOut:  r.queueTimedOut.Load(),
			QueueFull: r.queueFull.Load(),
			Canceled:  r.queueCanceled.Load(),
		},
		Providers: providers,
	}
}
