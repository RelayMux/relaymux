package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestEnforcerShardedConcurrentNoDeadlockAndStaleCleanup(t *testing.T) {
	enf := NewEnforcer()
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := base
	enf.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	// Stress opposite shard-order pairs concurrently to ensure lock ordering never deadlocks.
	limits := domain.EffectiveUserLimits{RPMLimit: 100000, MaxConcurrency: 100}
	keyRPM := 100000
	keyConc := 100

	var wg sync.WaitGroup
	for g := range 32 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 200 {
				uid := fmt.Sprintf("usr_%d", (worker+i)%16)
				kid := fmt.Sprintf("key_%d", (worker*7+i)%16)
				l, err := enf.Acquire(uid, limits, domain.APIKey{
					ID:             kid,
					RPMLimit:       &keyRPM,
					MaxConcurrency: &keyConc,
				})
				if err != nil {
					t.Errorf("Acquire(%s, %s): %v", uid, kid, err)
					return
				}
				l.Release()
			}
		}(g)
	}
	wg.Wait()

	// Verify all concurrency maps drained cleanly back to zero.
	for i := range enf.shards {
		enf.shards[i].mu.Lock()
		if len(enf.shards[i].inFlight) != 0 {
			t.Fatalf("shard %d leaked inFlight entries: %+v", i, enf.shards[i].inFlight)
		}
		enf.shards[i].mu.Unlock()
	}

	// Advance past windowStaleTTL and trigger shard cleanup; stale buckets must be evicted.
	mu.Lock()
	now = base.Add(windowStaleTTL + time.Minute)
	mu.Unlock()

	for i := range enf.shards {
		s := &enf.shards[i]
		s.mu.Lock()
		s.ops = windowCleanupInterval - 1
		s.maybeCleanupLocked(now)
		remaining := len(s.windows)
		s.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("shard %d retained %d stale windows after cleanup", i, remaining)
		}
	}
}

func BenchmarkEnforcerAcquireParallel(b *testing.B) {
	enf := NewEnforcer()
	limits := domain.EffectiveUserLimits{RPMLimit: 1_000_000, MaxConcurrency: 1000}
	keyRPM := 1_000_000
	keyConc := 1000
	keys := make([]domain.APIKey, 256)
	users := make([]string, 256)
	for i := range keys {
		users[i] = fmt.Sprintf("bench_usr_%d", i)
		keys[i] = domain.APIKey{
			ID:             fmt.Sprintf("bench_key_%d", i),
			RPMLimit:       &keyRPM,
			MaxConcurrency: &keyConc,
		}
	}

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		idx := 0
		for pb.Next() {
			i := idx & 255
			idx++
			lease, err := enf.Acquire(users[i], limits, keys[i])
			if err != nil {
				b.Fatalf("Acquire failed: %v", err)
			}
			lease.Release()
		}
	})
}
