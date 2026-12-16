package ratelimit

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	defaultKeyRPM         = 60
	defaultKeyConcurrency = 10
	rpmWindow             = time.Minute
)

// LimitError carries structured 429 scope and Retry-After metadata.
type LimitError struct {
	Err           error
	Code          string
	Scope         string
	RetryAfterSec int
	Message       string
}

func (e *LimitError) Error() string { return e.Message }
func (e *LimitError) Unwrap() error { return e.Err }

// Lease represents active concurrency slots that must be released once the request completes.
type Lease struct {
	Bypassed bool
	release  func()
	once     sync.Once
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

// Enforcer applies 3-layer local quotas (User Concurrency, Key Concurrency, User RPM, Key RPM, Async cap)
// while honoring user_tier_overrides.bypass_rate_limits.
type Enforcer struct {
	mu       sync.Mutex
	inFlight map[string]int
	windows  map[string][]time.Time
	nowFn    func() time.Time
}

// NewEnforcer creates a thread-safe in-memory rate and concurrency enforcer.
func NewEnforcer() *Enforcer {
	return &Enforcer{
		inFlight: make(map[string]int),
		windows:  make(map[string][]time.Time),
		nowFn:    time.Now,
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

	e.mu.Lock()
	defer e.mu.Unlock()

	now := e.nowFn()

	if limits.MaxConcurrency > 0 && e.inFlight[userConcBucket] >= limits.MaxConcurrency {
		return nil, &LimitError{
			Err:           domain.ErrConcurrencyLimited,
			Code:          "concurrency_limit_exceeded",
			Scope:         "user",
			RetryAfterSec: 1,
			Message:       fmt.Sprintf("user max concurrency limit reached (%d)", limits.MaxConcurrency),
		}
	}
	if keyConc > 0 && e.inFlight[keyConcBucket] >= keyConc {
		return nil, &LimitError{
			Err:           domain.ErrConcurrencyLimited,
			Code:          "concurrency_limit_exceeded",
			Scope:         "key",
			RetryAfterSec: 1,
			Message:       fmt.Sprintf("api key max concurrency limit reached (%d)", keyConc),
		}
	}

	if limits.RPMLimit > 0 {
		if ok, retrySec := e.checkWindowLocked(userRPMBucket, limits.RPMLimit, now, false); !ok {
			return nil, &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "rate_limit_exceeded",
				Scope:         "user",
				RetryAfterSec: retrySec,
				Message:       fmt.Sprintf("user RPM limit reached (%d/min)", limits.RPMLimit),
			}
		}
	}
	if keyRPM > 0 {
		if ok, retrySec := e.checkWindowLocked(keyRPMBucket, keyRPM, now, false); !ok {
			return nil, &LimitError{
				Err:           domain.ErrRateLimited,
				Code:          "rate_limit_exceeded",
				Scope:         "key",
				RetryAfterSec: retrySec,
				Message:       fmt.Sprintf("api key RPM limit reached (%d/min)", keyRPM),
			}
		}
	}

	// Commit both RPM hits and concurrency increments only after all 4 gates succeed.
	if limits.RPMLimit > 0 {
		e.checkWindowLocked(userRPMBucket, limits.RPMLimit, now, true)
	}
	if keyRPM > 0 {
		e.checkWindowLocked(keyRPMBucket, keyRPM, now, true)
	}
	if limits.MaxConcurrency > 0 {
		e.inFlight[userConcBucket]++
	}
	if keyConc > 0 {
		e.inFlight[keyConcBucket]++
	}

	return &Lease{
		release: func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if limits.MaxConcurrency > 0 {
				e.decrementLocked(userConcBucket)
			}
			if keyConc > 0 {
				e.decrementLocked(keyConcBucket)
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
		return &LimitError{
			Err:           domain.ErrRateLimited,
			Code:          "async_task_limit_exceeded",
			Scope:         "user",
			RetryAfterSec: 5,
			Message:       fmt.Sprintf("active async task limit reached (%d/%d)", activeCount, limits.MaxAsyncTasks),
		}
	}
	return nil
}

func (e *Enforcer) checkWindowLocked(bucket string, limit int, now time.Time, record bool) (bool, int) {
	cutoff := now.Add(-rpmWindow)
	entries := e.windows[bucket]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		e.windows[bucket] = kept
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
	e.windows[bucket] = kept
	return true, 0
}

func (e *Enforcer) decrementLocked(bucket string) {
	next := e.inFlight[bucket] - 1
	if next <= 0 {
		delete(e.inFlight, bucket)
	} else {
		e.inFlight[bucket] = next
	}
}
