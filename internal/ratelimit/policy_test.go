package ratelimit

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestEnforcerThreeBucketNonPoisoningAndKeyNilSkip(t *testing.T) {
	enf := NewEnforcer()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	enf.nowFn = func() time.Time { return now }

	tierLimits := domain.EffectiveUserLimits{TierSlug: "standard", MaxConcurrency: 4, RPMLimit: 60}
	ceiling := domain.TierTrafficCeiling{MaxConcurrency: 10, RPMLimit: 180}
	unrestrictedKey := domain.APIKey{ID: "key_nil"} // nil limits -> skip key bucket

	qwenPolicy := domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 10, UserRPMLimit: 180}
	opusPolicy := domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 2, UserRPMLimit: 20}
	defaultPolicy := domain.ResolvedModelTrafficLimits{}

	// 1. Open 6 concurrent qwen-flash slots (> tier default 4, <= model limit 10).
	var qwenLeases []*Lease
	for i := range 6 {
		l, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
			UserID:      "u1",
			Limits:      tierLimits,
			Key:         unrestrictedKey,
			ModelID:     "qwen-flash",
			ModelPolicy: qwenPolicy,
			TierCeiling: ceiling,
		})
		if err != nil {
			t.Fatalf("qwen-flash slot %d failed: %v", i, err)
		}
		qwenLeases = append(qwenLeases, l)
	}

	// 2. While 6 qwen-flash are active, claude-opus (limit 2) MUST succeed without bucket poisoning!
	opus1, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID:      "u1",
		Limits:      tierLimits,
		Key:         unrestrictedKey,
		ModelID:     "claude-opus",
		ModelPolicy: opusPolicy,
		TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatalf("claude-opus #1 poisoned by qwen-flash: %v", err)
	}
	opus2, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID:      "u1",
		Limits:      tierLimits,
		Key:         unrestrictedKey,
		ModelID:     "claude-opus",
		ModelPolicy: opusPolicy,
		TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatalf("claude-opus #2 failed: %v", err)
	}
	// 3rd claude-opus hits model cap (2).
	if _, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID:      "u1",
		Limits:      tierLimits,
		Key:         unrestrictedKey,
		ModelID:     "claude-opus",
		ModelPolicy: opusPolicy,
		TierCeiling: ceiling,
	}); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("expected 3rd claude-opus denied by model cap, got %v", err)
	}

	// 3. Total active = 6 + 2 = 8. Opening 2 more on another cheap model reaches stable user total ceiling (10); 11th blocked!
	extra1, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u1", Limits: tierLimits, Key: unrestrictedKey, ModelID: "doubao-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatalf("extra1 failed: %v", err)
	}
	extra2, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u1", Limits: tierLimits, Key: unrestrictedKey, ModelID: "doubao-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatalf("extra2 failed: %v", err)
	}
	if _, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u1", Limits: tierLimits, Key: unrestrictedKey, ModelID: "glm-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	}); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("expected fan-out 11th request blocked by stable ceiling 10, got %v", err)
	}

	for _, l := range qwenLeases {
		l.Release()
	}
	opus1.Release()
	opus2.Release()
	extra1.Release()
	extra2.Release()

	// 4. Default unconfigured model still strictly obeys Tier default (4), NOT inflated to 10!
	var defLeases []*Lease
	for i := range 4 {
		l, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
			UserID: "u1", Limits: tierLimits, Key: unrestrictedKey, ModelID: "plain-model", ModelPolicy: defaultPolicy, TierCeiling: ceiling,
		})
		if err != nil {
			t.Fatalf("default model slot %d failed: %v", i, err)
		}
		defLeases = append(defLeases, l)
	}
	if _, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u1", Limits: tierLimits, Key: unrestrictedKey, ModelID: "plain-model", ModelPolicy: defaultPolicy, TierCeiling: ceiling,
	}); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("default model leaked beyond Tier cap 4: %v", err)
	}
	for _, l := range defLeases {
		l.Release()
	}

	// 5. Explicit Key concurrency cap (2) still applies as a hard ceiling.
	keyConc := 2
	cappedKey := domain.APIKey{ID: "key_capped", MaxConcurrency: &keyConc}
	k1, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u2", Limits: tierLimits, Key: cappedKey, ModelID: "qwen-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatal(err)
	}
	k2, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u2", Limits: tierLimits, Key: cappedKey, ModelID: "qwen-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u2", Limits: tierLimits, Key: cappedKey, ModelID: "qwen-flash", ModelPolicy: qwenPolicy, TierCeiling: ceiling,
	}); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("explicit key cap 2 did not block 3rd request: %v", err)
	}
	k1.Release()
	k2.Release()
}

func TestEnforcerTPMPostReleaseCalibrationAndBoundedQueue(t *testing.T) {
	enf := NewEnforcer()
	var mu sync.Mutex
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	enf.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	limits := domain.EffectiveUserLimits{MaxConcurrency: 5, RPMLimit: 100}
	key := domain.APIKey{ID: "key_tpm"}
	tpmPolicy := domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 5, UserTPMLimit: 1000, UserQueueWaitMs: 2000}

	// Pre-reserve 400 tokens, release concurrency slot FIRST (streaming order), then calibrate to 950 actual tokens!
	l1, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u_tpm", Limits: limits, Key: key, ModelID: "m_tpm", ModelPolicy: tpmPolicy, EstInputTokens: 400,
	})
	if err != nil {
		t.Fatal(err)
	}
	l1.Release()
	l1.RecordActualTokens(950)

	// Next request needs 100 tokens -> 950 + 100 > 1000 -> MUST fail fast (no waiting despite UserQueueWaitMs=2000!).
	start := time.Now()
	_, err = enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u_tpm", Limits: limits, Key: key, ModelID: "m_tpm", ModelPolicy: tpmPolicy, EstInputTokens: 100,
	})
	if !errors.Is(err, domain.ErrRateLimited) {
		t.Fatalf("expected TPM ErrRateLimited, got %v", err)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("TPM rejection waited instead of failing fast: %v", time.Since(start))
	}

	// Advance 61s -> TPM ring clears and allows request.
	mu.Lock()
	now = now.Add(61 * time.Second)
	mu.Unlock()
	l2, err := enf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u_tpm", Limits: limits, Key: key, ModelID: "m_tpm", ModelPolicy: tpmPolicy, EstInputTokens: 100,
	})
	if err != nil {
		t.Fatalf("expected TPM window to reset after 61s, got %v", err)
	}
	l2.Release()

	// Real-clock bounded FIFO queue test: 6 bursts on concurrency=2, wait=1000ms, 30ms hold -> all 6 succeed.
	realEnf := NewEnforcer()
	qPolicy := domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 2, UserQueueWaitMs: 1000}
	var okCount atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l, err := realEnf.AcquireWithPolicy(context.Background(), AcquireRequest{
				UserID: "u_q", Limits: limits, Key: key, ModelID: "m_q", ModelPolicy: qPolicy,
			})
			if err != nil {
				t.Errorf("queued acquire failed: %v", err)
				return
			}
			okCount.Add(1)
			time.Sleep(30 * time.Millisecond)
			l.Release()
		}()
	}
	wg.Wait()
	if okCount.Load() != 6 {
		t.Fatalf("okCount = %d, want 6", okCount.Load())
	}

	// Client cancel while queued returns promptly and never leaks the waiter or slot.
	h1, err := realEnf.AcquireWithPolicy(context.Background(), AcquireRequest{
		UserID: "u_cancel", Limits: limits, Key: key, ModelID: "m_cancel",
		ModelPolicy: domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 1, UserQueueWaitMs: 5000},
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	cStart := time.Now()
	_, err = realEnf.AcquireWithPolicy(cancelCtx, AcquireRequest{
		UserID: "u_cancel", Limits: limits, Key: key, ModelID: "m_cancel",
		ModelPolicy: domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 1, UserQueueWaitMs: 5000},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on canceled waiter, got %v", err)
	}
	if time.Since(cStart) > 300*time.Millisecond {
		t.Fatalf("canceled waiter took too long: %v", time.Since(cStart))
	}
	h1.Release()
}
