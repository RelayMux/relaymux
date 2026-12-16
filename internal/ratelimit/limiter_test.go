package ratelimit

import (
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestEnforcerConcurrencyRPMAndBypass(t *testing.T) {
	enf := NewEnforcer()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	enf.nowFn = func() time.Time { return now }

	keyRPM := 2
	keyConc := 1
	key := domain.APIKey{ID: "key_1", RPMLimit: &keyRPM, MaxConcurrency: &keyConc}
	limits := domain.EffectiveUserLimits{RPMLimit: 5, MaxConcurrency: 2, MaxAsyncTasks: 2}

	// Key concurrency = 1 blocks 2nd simultaneous request without leaking user slot.
	l1, err := enf.Acquire("usr_1", limits, key)
	if err != nil {
		t.Fatalf("Acquire 1: %v", err)
	}
	if _, err := enf.Acquire("usr_1", limits, key); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("expected ErrConcurrencyLimited, got %v", err)
	}
	l1.Release()

	// 2nd request succeeds (2/2 RPM used).
	l2, err := enf.Acquire("usr_1", limits, key)
	if err != nil {
		t.Fatalf("Acquire 2: %v", err)
	}
	l2.Release()

	// 3rd request within 60s trips key RPM.
	if _, err := enf.Acquire("usr_1", limits, key); !errors.Is(err, domain.ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}

	// Advance 61s -> window slides and allows again.
	now = now.Add(61 * time.Second)
	l3, err := enf.Acquire("usr_1", limits, key)
	if err != nil {
		t.Fatalf("Acquire after window slide: %v", err)
	}
	l3.Release()

	// Bypass rate limits skips both concurrency and RPM gates.
	vipLimits := domain.EffectiveUserLimits{BypassRateLimits: true}
	var leases []*Lease
	for i := 0; i < 10; i++ {
		l, err := enf.Acquire("usr_vip", vipLimits, key)
		if err != nil || !l.Bypassed {
			t.Fatalf("VIP bypass failed at %d: err=%v", i, err)
		}
		leases = append(leases, l)
	}
	for _, l := range leases {
		l.Release()
	}

	if err := enf.CheckAsyncTasks(limits, 2); !errors.Is(err, domain.ErrRateLimited) {
		t.Fatalf("expected async task limit error, got %v", err)
	}
	if err := enf.CheckAsyncTasks(vipLimits, 100); err != nil {
		t.Fatalf("VIP async bypass failed: %v", err)
	}
}
