package subscription

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func openSubStore(t *testing.T) (*store.Store, *Service) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, NewService(st)
}

func ptr64(v int64) *int64 { return &v }

func TestCrockfordRedeemCodeFormatAndNormalization(t *testing.T) {
	plain, hash, hint, err := GenerateRedeemCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 23 || !strings.HasPrefix(plain, "RMX-") {
		t.Fatalf("unexpected code format: %q", plain)
	}
	if !strings.HasPrefix(hint, "RMX-") || !strings.Contains(hint, "...") {
		t.Fatalf("unexpected hint: %q", hint)
	}
	// Lowercase, without hyphens, with O/I/L Crockford aliases should normalize cleanly.
	mutated := strings.ToLower(strings.ReplaceAll(plain, "-", ""))
	mutated = strings.ReplaceAll(mutated, "0", "o")
	mutated = strings.ReplaceAll(mutated, "1", "l")
	canon, hash2, ok := CanonicalizeAndHashRedeemCode(mutated)
	if !ok || canon != plain || hash2 != hash {
		t.Fatalf("normalization failed: ok=%v canon=%q want=%q", ok, canon, plain)
	}
	if _, _, ok := CanonicalizeAndHashRedeemCode("BAD-CODE"); ok {
		t.Fatal("malformed code accepted")
	}
}

func TestRace50ReservationsAcrossDualWindowsAndKeyCap(t *testing.T) {
	st, svc := openSubStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return t0 }

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	user, err := st.CreateUser(ctx, domain.User{Email: "race@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 100_000})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := svc.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Pro",
		PriceMicro:   50_000_000,
		DurationDays: 30,
		Quota5hMicro: ptr64(10_000),
		Quota7dMicro: ptr64(25_000),
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdminGrantSubscription(ctx, admin, user.ID, plan.ID); err != nil {
		t.Fatal(err)
	}
	// Key budget = 7,000 micro (tighter than 5h=10,000 and 7d=25,000).
	key, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID:      user.ID,
		Name:        "capped",
		KeyPrefix:   "sk-rm-cap",
		KeyHash:     "hash-cap",
		BudgetMicro: ptr64(7_000),
	})
	if err != nil {
		t.Fatal(err)
	}

	var succeeded, keyBlocked atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := st.HoldBalance(ctx, store.HoldRequest{
				RequestID: fmt.Sprintf("req_cap_%02d", idx),
				UserID:    user.ID,
				APIKeyID:  key.ID,
				ModelID:   "gpt-5",
				HoldMicro: 1_000,
				Now:       t0.Add(time.Minute),
			})
			if err == nil {
				succeeded.Add(1)
			} else if errors.Is(err, domain.ErrKeyBudgetExceeded) {
				keyBlocked.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if succeeded.Load() != 7 || keyBlocked.Load() != 43 {
		t.Fatalf("expected 7 succeeded and 43 key-budget blocked, got ok=%d blocked=%d", succeeded.Load(), keyBlocked.Load())
	}

	// Second uncapped key on same user races against remaining 5h quota (10,000 - 7,000 = 3,000).
	key2, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID:    user.ID,
		Name:      "uncapped",
		KeyPrefix: "sk-rm-uncap",
		KeyHash:   "hash-uncap",
	})
	if err != nil {
		t.Fatal(err)
	}
	var subOK, subQuota atomic.Int32
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := st.HoldBalance(ctx, store.HoldRequest{
				RequestID: fmt.Sprintf("req_win_%02d", idx),
				UserID:    user.ID,
				APIKeyID:  key2.ID,
				ModelID:   "gpt-5",
				HoldMicro: 1_000,
				Now:       t0.Add(2 * time.Minute),
			})
			if err == nil {
				subOK.Add(1)
			} else if errors.Is(err, domain.ErrSubscriptionQuota) {
				subQuota.Add(1)
			} else {
				t.Errorf("unexpected window race error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if subOK.Load() != 3 || subQuota.Load() != 47 {
		t.Fatalf("expected 3 window holds and 47 quota rejections, got ok=%d quota=%d", subOK.Load(), subQuota.Load())
	}

	// Wallet must remain completely untouched (zero silent wallet debit!).
	uAfter, _ := st.GetUserByID(ctx, user.ID)
	if uAfter.BalanceMicro != 100_000 || uAfter.HeldMicro != 0 {
		t.Fatalf("wallet touched during subscription holds: %+v", uAfter)
	}
}

func TestWindowResetCrossWindowSettlementAndWalletOptIn(t *testing.T) {
	st, svc := openSubStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return t0 }

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	user, _ := st.CreateUser(ctx, domain.User{Email: "win@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 50_000})
	plan, _ := svc.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Starter",
		PriceMicro:   10_000_000,
		DurationDays: 30,
		Quota5hMicro: ptr64(5_000),
		Quota7dMicro: ptr64(12_000),
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	if _, err := svc.AdminGrantSubscription(ctx, admin, user.ID, plan.ID); err != nil {
		t.Fatal(err)
	}
	key, _ := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-w", KeyHash: "hash-w"})

	// Hold 4,000 near the end of window 0 (t0 + 4h59m).
	h1, err := st.HoldBalance(ctx, store.HoldRequest{
		RequestID: "req_cross",
		UserID:    user.ID,
		APIKeyID:  key.ID,
		ModelID:   "gpt-5",
		HoldMicro: 4_000,
		Now:       t0.Add(4*time.Hour + 59*time.Minute),
	})
	if err != nil || h1.FundingSource != domain.FundingSubscription {
		t.Fatalf("expected subscription hold, got %+v %v", h1, err)
	}

	// Overage in window 0 (remaining 1,000, need 2,000) rejected with limiting window = 5h and reset time = t0+5h.
	_, err = st.HoldBalance(ctx, store.HoldRequest{
		RequestID: "req_over_denied",
		UserID:    user.ID,
		APIKeyID:  key.ID,
		ModelID:   "gpt-5",
		HoldMicro: 2_000,
		Now:       t0.Add(4*time.Hour + 59*time.Minute),
	})
	var qErr *domain.QuotaExceededError
	if !errors.As(err, &qErr) || qErr.LimitingWindow != domain.WindowKind5h || !qErr.ResetsAt.Equal(t0.Add(5*time.Hour)) {
		t.Fatalf("expected 5h QuotaExceededError resetting at t0+5h, got %v", err)
	}

	// Enable wallet opt-in -> whole request falls back cleanly to wallet with notice.
	if _, err := svc.SetWalletOptIn(ctx, user.ID, true); err != nil {
		t.Fatal(err)
	}
	hWall, err := st.HoldBalance(ctx, store.HoldRequest{
		RequestID: "req_over_wallet",
		UserID:    user.ID,
		APIKeyID:  key.ID,
		ModelID:   "gpt-5",
		HoldMicro: 2_000,
		Now:       t0.Add(4*time.Hour + 59*time.Minute),
	})
	if err != nil || hWall.FundingSource != domain.FundingWallet || !hWall.WalletFallbackNotice {
		t.Fatalf("expected wallet opt-in fallback, got %+v %v", hWall, err)
	}
	_, _ = st.ReleaseHold(ctx, "req_over_wallet", "cleanup")

	// Advance clock past 5h boundary (window 1 begins at t0+5h), THEN settle req_cross from window 0!
	t1 := t0.Add(5*time.Hour + 2*time.Minute)
	svc.nowFn = func() time.Time { return t1 }
	if err := st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID:   "req_cross",
		UserID:      user.ID,
		APIKeyID:    key.ID,
		ModelID:     "gpt-5",
		ChargeMicro: 3_500,
		StatusCode:  200,
	}, false); err != nil {
		t.Fatal(err)
	}
	// Idempotent replay must succeed as a no-op without double-counting!
	if err := st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID:   "req_cross",
		UserID:      user.ID,
		APIKeyID:    key.ID,
		ModelID:     "gpt-5",
		ChargeMicro: 3_500,
		StatusCode:  200,
	}, false); err != nil {
		t.Fatal(err)
	}

	// In window 1: 5h window is freshly reset (0 used, 5,000 remaining), while 7d window pinned 3,500 used!
	summary, err := svc.ActiveSummary(ctx, user.ID)
	if err != nil || summary == nil {
		t.Fatalf("summary failed: %+v %v", summary, err)
	}
	if summary.Window5h.UsedMicro != 0 || summary.Window5h.RemainingMicro != 5_000 {
		t.Fatalf("expected fresh 5h window 1, got %+v", summary.Window5h)
	}
	if summary.Window7d.UsedMicro != 3_500 || summary.Window7d.HeldMicro != 0 || summary.Window7d.RemainingMicro != 8_500 {
		t.Fatalf("expected 7d window to record 3,500 used from pinned window, got %+v", summary.Window7d)
	}
}

func TestRace20RedemptionsAndSecurityGuards(t *testing.T) {
	st, svc := openSubStore(t)
	ctx := context.Background()
	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}

	// Create 20 users racing for 1 wallet code.
	users := make([]domain.User, 20)
	for i := range users {
		u, err := st.CreateUser(ctx, domain.User{Email: fmt.Sprintf("u%d@example.test", i), PasswordHash: "x", Role: domain.RoleUser})
		if err != nil {
			t.Fatal(err)
		}
		users[i] = u
	}

	created, err := svc.CreateRedeemBatch(ctx, admin, domain.RedeemBatch{
		Kind:        "wallet",
		AmountMicro: ptr64(5_000_000),
		CodeCount:   1,
	})
	if err != nil || len(created.Codes) != 1 || !strings.Contains(created.CSV, created.Codes[0]) {
		t.Fatalf("unexpected batch: %+v %v", created, err)
	}

	var okCount, invalidCount atomic.Int32
	var wg sync.WaitGroup
	for _, u := range users {
		wg.Add(1)
		go func(uid string) {
			defer wg.Done()
			_, err := svc.Redeem(ctx, uid, created.Codes[0])
			if err == nil {
				okCount.Add(1)
			} else if errors.Is(err, domain.ErrInvalidRedeemCode) {
				invalidCount.Add(1)
			} else {
				t.Errorf("unexpected redeem error: %v", err)
			}
		}(u.ID)
	}
	wg.Wait()
	if okCount.Load() != 1 || invalidCount.Load() != 19 {
		t.Fatalf("expected exactly 1 success and 19 invalid_redeem_code, got ok=%d invalid=%d", okCount.Load(), invalidCount.Load())
	}

	// Revoked, expired, and unknown codes must all return identical ErrInvalidRedeemCode.
	past := time.Now().UTC().Add(-time.Hour)
	expBatch, err := svc.CreateRedeemBatch(ctx, admin, domain.RedeemBatch{Kind: "wallet", AmountMicro: ptr64(100), CodeCount: 1, CodeExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	revBatch, err := svc.CreateRedeemBatch(ctx, admin, domain.RedeemBatch{Kind: "wallet", AmountMicro: ptr64(100), CodeCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := svc.RevokeRedeemBatch(ctx, admin, revBatch.Batch.ID); err != nil || n != 1 {
		t.Fatalf("revoke failed: n=%d err=%v", n, err)
	}
	probeUser, _ := st.CreateUser(ctx, domain.User{Email: "probe@example.test", PasswordHash: "x", Role: domain.RoleUser})
	for _, code := range []string{"RMX-0000-0000-0000-0000", created.Codes[0], expBatch.Codes[0], revBatch.Codes[0], "malformed"} {
		if _, err := svc.Redeem(ctx, probeUser.ID, code); !errors.Is(err, domain.ErrInvalidRedeemCode) {
			t.Fatalf("code %q returned %v, want ErrInvalidRedeemCode", code, err)
		}
	}

	// 10 attempts/min/user limit -> 11th attempt in same minute returns ErrRedeemRateLimited.
	rlUser, _ := st.CreateUser(ctx, domain.User{Email: "rl@example.test", PasswordHash: "x", Role: domain.RoleUser})
	for i := 0; i < 10; i++ {
		_, err := svc.Redeem(ctx, rlUser.ID, "RMX-0000-0000-0000-0000")
		if !errors.Is(err, domain.ErrInvalidRedeemCode) {
			t.Fatalf("attempt %d got %v", i+1, err)
		}
	}
	if _, err := svc.Redeem(ctx, rlUser.ID, "RMX-0000-0000-0000-0000"); !errors.Is(err, domain.ErrRedeemRateLimited) {
		t.Fatalf("expected ErrRedeemRateLimited on 11th attempt, got %v", err)
	}
}
