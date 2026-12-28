package router

import (
	"context"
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
	defer r.slotMu.Unlock()
	return r.tryAcquirePermitLocked(provider, estInputTokens)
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

	for {
		r.slotMu.Lock()
		permit, status := r.tryAcquirePermitLocked(provider, estInputTokens)
		if status != PermitSlotSaturated {
			r.slotMu.Unlock()
			return permit, status
		}
		if len(r.slotWaiters[provider.ID]) >= maxDepth {
			r.slotMu.Unlock()
			return nil, PermitQueueFull
		}
		w := &providerWaiter{ch: make(chan struct{}, 1)}
		r.slotWaiters[provider.ID] = append(r.slotWaiters[provider.ID], w)
		r.slotMu.Unlock()

		remaining := deadline.Sub(r.nowFn())
		if remaining <= 0 {
			r.removeSlotWaiter(provider.ID, w)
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
				return nil, PermitCanceled
			}
		case <-timer.C:
			r.removeSlotWaiter(provider.ID, w)
			return nil, PermitTimedOut
		case <-ctx.Done():
			timer.Stop()
			r.removeSlotWaiter(provider.ID, w)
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

func (r *Router) tryAcquirePermitLocked(provider domain.Provider, estInputTokens int64) (*ProviderPermit, PermitStatus) {
	nowSec := r.nowFn().Unix()
	if !r.providerRateAvailableLocked(provider, estInputTokens, nowSec) {
		return nil, PermitRateSaturated
	}
	if r.inFlight[provider.ID] >= providerSlotLimit(provider.MaxConcurrency) {
		return nil, PermitSlotSaturated
	}
	r.inFlight[provider.ID]++
	if provider.RPMLimit > 0 {
		ring := r.rpmRings[provider.ID]
		if ring == nil {
			ring = &minuteRing{lastSec: nowSec}
			r.rpmRings[provider.ID] = ring
		}
		ring.add(nowSec, 1)
	}
	if provider.TPMLimit > 0 && estInputTokens > 0 {
		ring := r.tpmRings[provider.ID]
		if ring == nil {
			ring = &minuteRing{lastSec: nowSec}
			r.tpmRings[provider.ID] = ring
		}
		ring.add(nowSec, estInputTokens)
	}

	provID := provider.ID
	permit := &ProviderPermit{
		release: func() {
			r.slotMu.Lock()
			r.releaseSlotLocked(provID)
			r.slotMu.Unlock()
		},
	}
	if provider.TPMLimit > 0 {
		recordedEst := estInputTokens
		permit.recordTokens = func(actualTotalTokens int64) {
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
		}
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
