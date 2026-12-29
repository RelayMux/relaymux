package ratelimit

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const maxUserWaitBudget = time.Duration(domain.MaxTrafficQueueWaitMs) * time.Millisecond

// AcquireRequest carries multi-layer user, tier, key, and model-scoped traffic policy inputs.
type AcquireRequest struct {
	UserID         string
	Limits         domain.EffectiveUserLimits
	Key            domain.APIKey
	ModelID        string
	ModelPolicy    domain.ResolvedModelTrafficLimits
	TierCeiling    domain.TierTrafficCeiling
	EstInputTokens int64
	MaxWaitBudget  time.Duration
}

type concGate struct {
	shard  *limitShard
	bucket string
	limit  int
	scope  string
	msg    string
}

type rpmGate struct {
	shard  *limitShard
	bucket string
	limit  int
	scope  string
	msg    string
}

// AcquireWithPolicy enforces the non-poisoning three-bucket model (model-specific / user-default /
// stable per-tier user ceiling), optional explicit API key hard limits (nil = skip key bucket),
// 60s ring-buffer TPM accounting, and bounded FIFO waiting when concurrency slots are full.
func (e *Enforcer) AcquireWithPolicy(ctx context.Context, req AcquireRequest) (*Lease, error) {
	if req.Limits.BypassRateLimits {
		return &Lease{Bypassed: true}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	waitBudget := time.Duration(req.ModelPolicy.UserQueueWaitMs) * time.Millisecond
	if waitBudget > maxUserWaitBudget {
		waitBudget = maxUserWaitBudget
	}
	if req.MaxWaitBudget > 0 && waitBudget > req.MaxWaitBudget {
		waitBudget = req.MaxWaitBudget
	}
	if waitBudget < 0 {
		waitBudget = 0
	}

	var deadline time.Time
	if waitBudget > 0 {
		deadline = e.nowFn().Add(waitBudget)
	}

	waited := false
	for {
		lease, waiter, waitShard, waitBucket, limitErr := e.tryAcquireWithPolicy(req, waitBudget > 0)
		if limitErr == nil {
			if waited {
				e.queueAdmitted.Add(1)
			}
			return lease, nil
		}
		if waiter == nil {
			if limitErr.Reason == "queue_full" {
				e.queueFull.Add(1)
			}
			e.recordDenial(limitErr)
			return nil, limitErr
		}
		waited = true
		e.queuedWaiters.Add(1)
		remaining := deadline.Sub(e.nowFn())
		if remaining <= 0 {
			waitShard.removeWaiter(waitBucket, waiter)
			e.queuedWaiters.Add(-1)
			e.queueTimedOut.Add(1)
			limitErr.Reason = "queue_timeout"
			e.recordDenial(limitErr)
			return nil, limitErr
		}
		timer := time.NewTimer(remaining)
		select {
		case <-waiter.ch:
			timer.Stop()
			e.queuedWaiters.Add(-1)
			if err := ctx.Err(); err != nil {
				waitShard.wakeNextWaiterLockedSafe(waitBucket)
				e.queueCanceled.Add(1)
				return nil, err
			}
		case <-timer.C:
			waitShard.removeWaiter(waitBucket, waiter)
			e.queuedWaiters.Add(-1)
			e.queueTimedOut.Add(1)
			limitErr.Reason = "queue_timeout"
			e.recordDenial(limitErr)
			return nil, limitErr
		case <-ctx.Done():
			timer.Stop()
			waitShard.removeWaiter(waitBucket, waiter)
			e.queuedWaiters.Add(-1)
			e.queueCanceled.Add(1)
			return nil, ctx.Err()
		}
	}
}

func (s *limitShard) wakeNextWaiterLockedSafe(bucket string) {
	s.mu.Lock()
	s.wakeNextWaiterLocked(bucket)
	s.mu.Unlock()
}

func (e *Enforcer) tryAcquireWithPolicy(req AcquireRequest, allowWait bool) (*Lease, *concWaiter, *limitShard, string, *LimitError) {
	modelID := strings.TrimSpace(req.ModelID)
	keyConc := 0
	if req.Key.MaxConcurrency != nil && *req.Key.MaxConcurrency > 0 {
		keyConc = *req.Key.MaxConcurrency
	}
	keyRPM := 0
	if req.Key.RPMLimit != nil && *req.Key.RPMLimit > 0 {
		keyRPM = *req.Key.RPMLimit
	}

	uIdx := shardIndex(req.UserID)
	kIdx := uIdx
	needKeyShard := (keyConc > 0 || keyRPM > 0) && req.Key.ID != ""
	if needKeyShard {
		kIdx = shardIndex(req.Key.ID)
	}
	unlock := e.lockPair(uIdx, kIdx)
	defer unlock()

	uShard := &e.shards[uIdx]
	kShard := &e.shards[kIdx]
	now := e.nowFn()
	uShard.maybeCleanupLocked(now)
	if kIdx != uIdx {
		kShard.maybeCleanupLocked(now)
	}

	// Build concurrency gates (primary model-or-default + stable user total ceiling + optional explicit key cap).
	var concGates []concGate
	if modelID != "" && req.ModelPolicy.UserMaxConcurrency > 0 {
		concGates = append(concGates, concGate{
			shard:  uShard,
			bucket: "user-model-conc:" + req.UserID + ":" + modelID,
			limit:  req.ModelPolicy.UserMaxConcurrency,
			scope:  "model",
			msg:    fmt.Sprintf("model max concurrency limit reached (%d)", req.ModelPolicy.UserMaxConcurrency),
		})
	} else if req.Limits.MaxConcurrency > 0 {
		concGates = append(concGates, concGate{
			shard:  uShard,
			bucket: "user-default-conc:" + req.UserID,
			limit:  req.Limits.MaxConcurrency,
			scope:  "user",
			msg:    fmt.Sprintf("user max concurrency limit reached (%d)", req.Limits.MaxConcurrency),
		})
	}
	userTotalConc := max(req.Limits.MaxConcurrency, req.TierCeiling.MaxConcurrency)
	if req.ModelPolicy.UserMaxConcurrency > userTotalConc {
		userTotalConc = req.ModelPolicy.UserMaxConcurrency
	}
	if userTotalConc > 0 {
		concGates = append(concGates, concGate{
			shard:  uShard,
			bucket: "user-total-conc:" + req.UserID,
			limit:  userTotalConc,
			scope:  "user",
			msg:    fmt.Sprintf("user max concurrency limit reached (%d)", userTotalConc),
		})
	}
	if keyConc > 0 && req.Key.ID != "" {
		concGates = append(concGates, concGate{
			shard:  kShard,
			bucket: "key-conc:" + req.Key.ID,
			limit:  keyConc,
			scope:  "key",
			msg:    fmt.Sprintf("api key max concurrency limit reached (%d)", keyConc),
		})
	}

	// Build RPM gates with the same non-poisoning three-bucket structure.
	var rpmGates []rpmGate
	if modelID != "" && req.ModelPolicy.UserRPMLimit > 0 {
		rpmGates = append(rpmGates, rpmGate{
			shard:  uShard,
			bucket: "user-model-rpm:" + req.UserID + ":" + modelID,
			limit:  req.ModelPolicy.UserRPMLimit,
			scope:  "model",
			msg:    fmt.Sprintf("model RPM limit reached (%d/min)", req.ModelPolicy.UserRPMLimit),
		})
	} else if req.Limits.RPMLimit > 0 {
		rpmGates = append(rpmGates, rpmGate{
			shard:  uShard,
			bucket: "user-default-rpm:" + req.UserID,
			limit:  req.Limits.RPMLimit,
			scope:  "user",
			msg:    fmt.Sprintf("user RPM limit reached (%d/min)", req.Limits.RPMLimit),
		})
	}
	userTotalRPM := max(req.Limits.RPMLimit, req.TierCeiling.RPMLimit)
	if req.ModelPolicy.UserRPMLimit > userTotalRPM {
		userTotalRPM = req.ModelPolicy.UserRPMLimit
	}
	if userTotalRPM > 0 {
		rpmGates = append(rpmGates, rpmGate{
			shard:  uShard,
			bucket: "user-total-rpm:" + req.UserID,
			limit:  userTotalRPM,
			scope:  "user",
			msg:    fmt.Sprintf("user RPM limit reached (%d/min)", userTotalRPM),
		})
	}
	if keyRPM > 0 && req.Key.ID != "" {
		rpmGates = append(rpmGates, rpmGate{
			shard:  kShard,
			bucket: "key-rpm:" + req.Key.ID,
			limit:  keyRPM,
			scope:  "key",
			msg:    fmt.Sprintf("api key RPM limit reached (%d/min)", keyRPM),
		})
	}

	// 1. Check RPM & TPM FIRST so rate-limited requests fail fast without queueing.
	for _, g := range rpmGates {
		if ok, retrySec := g.shard.checkWindowLocked(g.bucket, g.limit, now, false); !ok {
			return nil, nil, nil, "", &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "rate_limit_exceeded",
				Scope:         g.scope,
				Reason:        "rpm",
				RetryAfterSec: retrySec,
				Message:       g.msg,
			}
		}
	}

	tpmBucket := ""
	estTokens := req.EstInputTokens
	if estTokens < 0 {
		estTokens = 0
	}
	if modelID != "" && req.ModelPolicy.UserTPMLimit > 0 {
		tpmBucket = "user-model-tpm:" + req.UserID + ":" + modelID
		limit := int64(req.ModelPolicy.UserTPMLimit)
		if ok, retrySec := uShard.checkTPMLocked(tpmBucket, limit, estTokens, now.Unix()); !ok {
			return nil, nil, nil, "", &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "token_rate_limit_exceeded",
				Scope:         "model",
				Reason:        "tpm",
				RetryAfterSec: retrySec,
				Message:       fmt.Sprintf("model TPM limit reached (%d/min)", req.ModelPolicy.UserTPMLimit),
			}
		}
	}

	// 2. Check concurrency gates; enqueue on the first saturated bucket when waiting is enabled.
	for _, g := range concGates {
		if g.shard.inFlight[g.bucket] >= g.limit {
			limErr := &LimitError{
				Err:           domain.ErrConcurrencyLimited,
				Code:          "concurrency_limit_exceeded",
				Scope:         g.scope,
				Reason:        "concurrency",
				RetryAfterSec: 1,
				Message:       g.msg,
			}
			if !allowWait {
				return nil, nil, nil, "", limErr
			}
			maxDepth := max(4, g.limit*2)
			if len(g.shard.waiters[g.bucket]) >= maxDepth {
				limErr.Reason = "queue_full"
				return nil, nil, nil, "", limErr
			}
			w := &concWaiter{ch: make(chan struct{}, 1)}
			g.shard.waiters[g.bucket] = append(g.shard.waiters[g.bucket], w)
			return nil, w, g.shard, g.bucket, limErr
		}
	}

	// 3. Commit all gates atomically under the held shard lock(s).
	for _, g := range rpmGates {
		g.shard.checkWindowLocked(g.bucket, g.limit, now, true)
	}
	if tpmBucket != "" && estTokens > 0 {
		uShard.addTPMLocked(tpmBucket, estTokens, now.Unix())
	}
	for _, g := range concGates {
		g.shard.inFlight[g.bucket]++
	}
	e.activeInFlight.Add(1)

	var uBuckets []string
	var kBuckets []string
	for _, g := range concGates {
		if g.shard == uShard {
			uBuckets = append(uBuckets, g.bucket)
		} else {
			kBuckets = append(kBuckets, g.bucket)
		}
	}

	lease := &Lease{
		release: func() {
			defer e.activeInFlight.Add(-1)
			if len(uBuckets) > 0 {
				uShard.mu.Lock()
				for _, b := range uBuckets {
					uShard.decrementLocked(b)
				}
				uShard.mu.Unlock()
			}
			if len(kBuckets) > 0 {
				kShard.mu.Lock()
				for _, b := range kBuckets {
					kShard.decrementLocked(b)
				}
				kShard.mu.Unlock()
			}
		},
	}
	if tpmBucket != "" {
		recordedEst := estTokens
		lease.recordTokens = func(actualTotalTokens int64) {
			if actualTotalTokens < 0 {
				actualTotalTokens = 0
			}
			delta := actualTotalTokens - recordedEst
			if delta == 0 {
				return
			}
			uShard.mu.Lock()
			uShard.addTPMLocked(tpmBucket, delta, e.nowFn().Unix())
			uShard.mu.Unlock()
		}
	}
	return lease, nil, nil, "", nil
}

func (r *tokenRing) advance(nowSec int64) {
	if r.lastSec == 0 {
		r.lastSec = nowSec
		return
	}
	if nowSec <= r.lastSec {
		return
	}
	diff := nowSec - r.lastSec
	if diff >= 60 {
		clear(r.buckets[:])
	} else {
		for s := r.lastSec + 1; s <= nowSec; s++ {
			r.buckets[s%60] = 0
		}
	}
	r.lastSec = nowSec
}

func (r *tokenRing) sum(nowSec int64) (total int64, oldestAge int64) {
	r.advance(nowSec)
	oldestAge = -1
	for age := int64(59); age >= 0; age-- {
		sec := nowSec - age
		if sec < 0 {
			continue
		}
		v := r.buckets[sec%60]
		if v > 0 {
			total += v
			if oldestAge < 0 {
				oldestAge = age
			}
		}
	}
	return total, oldestAge
}

func (r *tokenRing) add(nowSec int64, delta int64) {
	r.advance(nowSec)
	if delta >= 0 {
		r.buckets[nowSec%60] += delta
		return
	}
	rem := -delta
	for age := int64(0); age < 60 && rem > 0; age++ {
		sec := nowSec - age
		if sec < 0 {
			break
		}
		idx := sec % 60
		if r.buckets[idx] >= rem {
			r.buckets[idx] -= rem
			rem = 0
		} else {
			rem -= r.buckets[idx]
			r.buckets[idx] = 0
		}
	}
}

func (s *limitShard) checkTPMLocked(bucket string, limit, estTokens, nowSec int64) (bool, int) {
	ring := s.tpmRings[bucket]
	if ring == nil {
		if estTokens > limit {
			return false, 60
		}
		return true, 0
	}
	used, oldestAge := ring.sum(nowSec)
	if used >= limit || (estTokens > 0 && used+estTokens > limit) {
		waitSec := 1
		if oldestAge >= 0 {
			if w := int(60 - oldestAge); w > waitSec {
				waitSec = w
			}
		}
		return false, waitSec
	}
	return true, 0
}

func (s *limitShard) addTPMLocked(bucket string, delta, nowSec int64) {
	ring := s.tpmRings[bucket]
	if ring == nil {
		if delta <= 0 {
			return
		}
		ring = &tokenRing{lastSec: nowSec}
		s.tpmRings[bucket] = ring
	}
	ring.add(nowSec, delta)
}
