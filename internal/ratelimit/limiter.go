package ratelimit

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	defaultKeyRPM         = 60
	defaultKeyConcurrency = 10
	rpmWindow             = time.Minute
	enforcerShardCount    = 64
	windowCleanupInterval = 256
	windowStaleTTL        = 2 * time.Minute
)

// LimitError carries structured 429 scope and Retry-After metadata.
type LimitError struct {
	Err           error
	Code          string
	Scope         string
	Reason        string // "concurrency", "rpm", "tpm", "queue_timeout", "queue_full", "async_task"
	RetryAfterSec int
	Message       string
}

// ScopeDenials tracks cumulative rate-limit denials broken down by enforcement scope.
type ScopeDenials struct {
	User  uint64 `json:"user"`
	Key   uint64 `json:"key"`
	Model uint64 `json:"model"`
}

// DenialSnapshot groups cumulative 429 denials by limit class.
type DenialSnapshot struct {
	Concurrency ScopeDenials `json:"concurrency"`
	RPM         ScopeDenials `json:"rpm"`
	TPM         struct {
		Model uint64 `json:"model"`
	} `json:"tpm"`
	AsyncTask uint64 `json:"async_task"`
}

// QueueSnapshot summarizes user-slot bounded queue outcomes since process start.
type QueueSnapshot struct {
	Admitted  uint64 `json:"admitted"`
	TimedOut  uint64 `json:"timed_out"`
	QueueFull uint64 `json:"queue_full"`
	Canceled  uint64 `json:"canceled"`
}

// Snapshot exposes lock-free live concurrency/queue watermarks and cumulative counters.
type Snapshot struct {
	ActiveInFlight int64          `json:"active_in_flight"`
	QueuedWaiters  int64          `json:"queued_waiters"`
	Denials        DenialSnapshot `json:"denials"`
	Queue          QueueSnapshot  `json:"queue"`
}

func (e *LimitError) Error() string { return e.Message }
func (e *LimitError) Unwrap() error { return e.Err }

// Lease represents active concurrency slots that must be released once the request completes.
type Lease struct {
	Bypassed     bool
	release      func()
	once         sync.Once
	recordTokens func(actualTotalTokens int64)
	tokensOnce   sync.Once
}

// Release frees all held concurrency slots idempotently.
func (l *Lease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.release != nil {
			l.release()
		}
	})
}

// RecordActualTokens reconciles estimated input tokens against final actual total tokens in the TPM ring.
// Safe to invoke after Release() (e.g. streaming settlement).
func (l *Lease) RecordActualTokens(actualTotalTokens int64) {
	if l == nil || l.Bypassed {
		return
	}
	l.tokensOnce.Do(func() {
		if l.recordTokens != nil {
			l.recordTokens(actualTotalTokens)
		}
	})
}

type concWaiter struct {
	ch chan struct{}
}

type tokenRing struct {
	buckets [60]int64
	lastSec int64
}

type limitShard struct {
	mu       sync.Mutex
	inFlight map[string]int
	windows  map[string][]time.Time
	tpmRings map[string]*tokenRing
	waiters  map[string][]*concWaiter
	ops      uint64
}

// Enforcer applies multi-layer local quotas (Model, User Default, User Ceiling, Key, TPM, Async cap)
// while honoring user_tier_overrides.bypass_rate_limits.
type Enforcer struct {
	shards         [enforcerShardCount]limitShard
	nowFn          func() time.Time
	activeInFlight atomic.Int64
	queuedWaiters  atomic.Int64
	concDenyUser   atomic.Uint64
	concDenyKey    atomic.Uint64
	concDenyModel  atomic.Uint64
	rpmDenyUser    atomic.Uint64
	rpmDenyKey     atomic.Uint64
	rpmDenyModel   atomic.Uint64
	tpmDenyModel   atomic.Uint64
	asyncDenyUser  atomic.Uint64
	queueAdmitted  atomic.Uint64
	queueTimedOut  atomic.Uint64
	queueFull      atomic.Uint64
	queueCanceled  atomic.Uint64
}

// Snapshot returns lock-free live concurrency/waiter gauges and cumulative denial/queue counters.
func (e *Enforcer) Snapshot() Snapshot {
	if e == nil {
		return Snapshot{}
	}
	var snap Snapshot
	snap.ActiveInFlight = max(0, e.activeInFlight.Load())
	snap.QueuedWaiters = max(0, e.queuedWaiters.Load())
	snap.Denials.Concurrency = ScopeDenials{
		User:  e.concDenyUser.Load(),
		Key:   e.concDenyKey.Load(),
		Model: e.concDenyModel.Load(),
	}
	snap.Denials.RPM = ScopeDenials{
		User:  e.rpmDenyUser.Load(),
		Key:   e.rpmDenyKey.Load(),
		Model: e.rpmDenyModel.Load(),
	}
	snap.Denials.TPM.Model = e.tpmDenyModel.Load()
	snap.Denials.AsyncTask = e.asyncDenyUser.Load()
	snap.Queue = QueueSnapshot{
		Admitted:  e.queueAdmitted.Load(),
		TimedOut:  e.queueTimedOut.Load(),
		QueueFull: e.queueFull.Load(),
		Canceled:  e.queueCanceled.Load(),
	}
	return snap
}

func (e *Enforcer) recordDenial(err *LimitError) {
	if e == nil || err == nil {
		return
	}
	switch err.Reason {
	case "concurrency", "queue_timeout", "queue_full":
		switch err.Scope {
		case "key":
			e.concDenyKey.Add(1)
		case "model":
			e.concDenyModel.Add(1)
		default:
			e.concDenyUser.Add(1)
		}
	case "rpm":
		switch err.Scope {
		case "key":
			e.rpmDenyKey.Add(1)
		case "model":
			e.rpmDenyModel.Add(1)
		default:
			e.rpmDenyUser.Add(1)
		}
	case "tpm":
		e.tpmDenyModel.Add(1)
	case "async_task":
		e.asyncDenyUser.Add(1)
	}
}

// NewEnforcer creates a thread-safe sharded in-memory rate and concurrency enforcer.
func NewEnforcer() *Enforcer {
	e := &Enforcer{nowFn: time.Now}
	for i := range e.shards {
		e.shards[i].inFlight = make(map[string]int)
		e.shards[i].windows = make(map[string][]time.Time)
		e.shards[i].tpmRings = make(map[string]*tokenRing)
		e.shards[i].waiters = make(map[string][]*concWaiter)
	}
	return e
}

func shardIndex(id string) int {
	var h uint32 = 2166136261
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return int(h % enforcerShardCount)
}

func (e *Enforcer) lockPair(a, b int) func() {
	if a == b {
		e.shards[a].mu.Lock()
		return e.shards[a].mu.Unlock
	}
	if a > b {
		a, b = b, a
	}
	e.shards[a].mu.Lock()
	e.shards[b].mu.Lock()
	return func() {
		e.shards[b].mu.Unlock()
		e.shards[a].mu.Unlock()
	}
}

// Acquire checks concurrency and RPM across both user and virtual key buckets with atomic rollback on denial.
func (e *Enforcer) Acquire(userID string, limits domain.EffectiveUserLimits, key domain.APIKey) (*Lease, error) {
	if limits.BypassRateLimits {
		return &Lease{Bypassed: true}, nil
	}

	keyRPM := defaultKeyRPM
	if key.RPMLimit != nil && *key.RPMLimit > 0 {
		keyRPM = *key.RPMLimit
	}
	keyConc := defaultKeyConcurrency
	if key.MaxConcurrency != nil && *key.MaxConcurrency > 0 {
		keyConc = *key.MaxConcurrency
	}

	userConcBucket := "user-conc:" + userID
	keyConcBucket := "key-conc:" + key.ID
	userRPMBucket := "user-rpm:" + userID
	keyRPMBucket := "key-rpm:" + key.ID

	uIdx := shardIndex(userID)
	kIdx := shardIndex(key.ID)
	unlock := e.lockPair(uIdx, kIdx)
	defer unlock()

	uShard := &e.shards[uIdx]
	kShard := &e.shards[kIdx]
	now := e.nowFn()
	uShard.maybeCleanupLocked(now)
	if kIdx != uIdx {
		kShard.maybeCleanupLocked(now)
	}

	if limits.MaxConcurrency > 0 && uShard.inFlight[userConcBucket] >= limits.MaxConcurrency {
		limErr := &LimitError{
			Err:           domain.ErrConcurrencyLimited,
			Code:          "concurrency_limit_exceeded",
			Scope:         "user",
			Reason:        "concurrency",
			RetryAfterSec: 1,
			Message:       fmt.Sprintf("user max concurrency limit reached (%d)", limits.MaxConcurrency),
		}
		e.recordDenial(limErr)
		return nil, limErr
	}
	if keyConc > 0 && kShard.inFlight[keyConcBucket] >= keyConc {
		limErr := &LimitError{
			Err:           domain.ErrConcurrencyLimited,
			Code:          "concurrency_limit_exceeded",
			Scope:         "key",
			Reason:        "concurrency",
			RetryAfterSec: 1,
			Message:       fmt.Sprintf("api key max concurrency limit reached (%d)", keyConc),
		}
		e.recordDenial(limErr)
		return nil, limErr
	}

	if limits.RPMLimit > 0 {
		if ok, retrySec := uShard.checkWindowLocked(userRPMBucket, limits.RPMLimit, now, false); !ok {
			limErr := &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "rate_limit_exceeded",
				Scope:         "user",
				Reason:        "rpm",
				RetryAfterSec: retrySec,
				Message:       fmt.Sprintf("user RPM limit reached (%d/min)", limits.RPMLimit),
			}
			e.recordDenial(limErr)
			return nil, limErr
		}
	}
	if keyRPM > 0 {
		if ok, retrySec := kShard.checkWindowLocked(keyRPMBucket, keyRPM, now, false); !ok {
			limErr := &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "rate_limit_exceeded",
				Scope:         "key",
				Reason:        "rpm",
				RetryAfterSec: retrySec,
				Message:       fmt.Sprintf("api key RPM limit reached (%d/min)", keyRPM),
			}
			e.recordDenial(limErr)
			return nil, limErr
		}
	}

	// Commit both RPM hits and concurrency increments only after all 4 gates succeed.
	if limits.RPMLimit > 0 {
		uShard.checkWindowLocked(userRPMBucket, limits.RPMLimit, now, true)
	}
	if keyRPM > 0 {
		kShard.checkWindowLocked(keyRPMBucket, keyRPM, now, true)
	}
	if limits.MaxConcurrency > 0 {
		uShard.inFlight[userConcBucket]++
	}
	if keyConc > 0 {
		kShard.inFlight[keyConcBucket]++
	}
	e.activeInFlight.Add(1)

	return &Lease{
		release: func() {
			defer e.activeInFlight.Add(-1)
			if uIdx == kIdx {
				uShard.mu.Lock()
				if limits.MaxConcurrency > 0 {
					uShard.decrementLocked(userConcBucket)
				}
				if keyConc > 0 {
					uShard.decrementLocked(keyConcBucket)
				}
				uShard.mu.Unlock()
				return
			}
			if limits.MaxConcurrency > 0 {
				uShard.mu.Lock()
				uShard.decrementLocked(userConcBucket)
				uShard.mu.Unlock()
			}
			if keyConc > 0 {
				kShard.mu.Lock()
				kShard.decrementLocked(keyConcBucket)
				kShard.mu.Unlock()
			}
		},
	}, nil
}

// CheckAsyncTasks validates whether a user may submit another asynchronous multimodal job (used in M3).
func (e *Enforcer) CheckAsyncTasks(limits domain.EffectiveUserLimits, activeCount int) error {
	if limits.BypassRateLimits {
		return nil
	}
	if limits.MaxAsyncTasks > 0 && activeCount >= limits.MaxAsyncTasks {
		limErr := &LimitError{
			Err:           domain.ErrRateLimited,
			Code:          "async_task_limit_exceeded",
			Scope:         "user",
			Reason:        "async_task",
			RetryAfterSec: 5,
			Message:       fmt.Sprintf("active async task limit reached (%d/%d)", activeCount, limits.MaxAsyncTasks),
		}
		e.recordDenial(limErr)
		return limErr
	}
	return nil
}

func (s *limitShard) maybeCleanupLocked(now time.Time) {
	s.ops++
	if s.ops%windowCleanupInterval != 0 {
		return
	}
	cutoff := now.Add(-windowStaleTTL)
	for bucket, entries := range s.windows {
		if len(entries) == 0 || !entries[len(entries)-1].After(cutoff) {
			delete(s.windows, bucket)
		}
	}
	nowSec := now.Unix()
	staleSec := int64(windowStaleTTL.Seconds())
	for bucket, ring := range s.tpmRings {
		if nowSec-ring.lastSec >= staleSec {
			delete(s.tpmRings, bucket)
		}
	}
}

func (s *limitShard) checkWindowLocked(bucket string, limit int, now time.Time, record bool) (bool, int) {
	cutoff := now.Add(-rpmWindow)
	entries := s.windows[bucket]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		s.windows[bucket] = kept
		wait := kept[0].Add(rpmWindow).Sub(now)
		sec := int(math.Ceil(wait.Seconds()))
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}
	if record {
		kept = append(kept, now)
	}
	if len(kept) == 0 {
		delete(s.windows, bucket)
	} else {
		s.windows[bucket] = kept
	}
	return true, 0
}

func (s *limitShard) decrementLocked(bucket string) {
	next := s.inFlight[bucket] - 1
	if next <= 0 {
		delete(s.inFlight, bucket)
	} else {
		s.inFlight[bucket] = next
	}
	s.wakeNextWaiterLocked(bucket)
}

func (s *limitShard) wakeNextWaiterLocked(bucket string) {
	q := s.waiters[bucket]
	if len(q) == 0 {
		return
	}
	head := q[0]
	if len(q) == 1 {
		delete(s.waiters, bucket)
	} else {
		copy(q, q[1:])
		q[len(q)-1] = nil
		s.waiters[bucket] = q[:len(q)-1]
	}
	select {
	case head.ch <- struct{}{}:
	default:
	}
}

func (s *limitShard) removeWaiter(bucket string, target *concWaiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.waiters[bucket]
	for i, w := range q {
		if w == target {
			if len(q) == 1 {
				delete(s.waiters, bucket)
			} else {
				copy(q[i:], q[i+1:])
				q[len(q)-1] = nil
				s.waiters[bucket] = q[:len(q)-1]
			}
			return
		}
	}
	// Target was already popped by a concurrent release; forward wakeup to the next waiter.
	s.wakeNextWaiterLocked(bucket)
}
