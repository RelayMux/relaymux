package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func ptr64(v int64) *int64 { return &v }

func TestMultiUnitMigrationPreservesFKAndM18Triggers(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Verify PRAGMA foreign_keys is still ON after migration 0036 and foreign_key_check is clean.
	var fkEnabled int
	if err := st.db.QueryRowContext(ctx, "PRAGMA foreign_keys;").Scan(&fkEnabled); err != nil || fkEnabled != 1 {
		t.Fatalf("expected PRAGMA foreign_keys = 1 after migrate, got %d err=%v", fkEnabled, err)
	}
	rows, err := st.db.QueryContext(ctx, "PRAGMA foreign_key_check;")
	if err != nil {
		t.Fatal(err)
	}
	if rows.Next() {
		t.Fatal("foreign_key_check returned violations")
	}
	_ = rows.Close()

	// Verify 0020 M18 ledger_maintenance freeze triggers were recreated on subscription_plans & subscription_window_usage.
	m0, err := st.LedgerMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLedgerMaintenance(ctx, domain.Actor{UserID: "adm"}, m0, "draining", "batch-fk"); err != nil {
		t.Fatal(err)
	}
	m1, err := st.LedgerMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLedgerMaintenance(ctx, domain.Actor{UserID: "adm"}, m1, "frozen", "batch-fk"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,quota_total,model_scope_json) VALUES('p_frozen',1,'Frozen',100,30,1000,'["*"]')`); err == nil {
		t.Fatal("expected ledger_gate trigger on subscription_plans to block write in frozen mode")
	}
	if _, err := st.db.ExecContext(ctx, `INSERT INTO subscription_window_usage(id,user_subscription_id,window_kind,window_start) VALUES('w_frozen','sub_none','total','2026-12-29T00:00:00Z')`); err == nil {
		t.Fatal("expected ledger_gate trigger on subscription_window_usage to block write in frozen mode")
	}
}

func TestMultiUnitTokenAndRequestConcurrentRace(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	// 1. Pure total-token pack (NO 5h / NO 7d limits!)
	tokUser, err := st.CreateUser(ctx, domain.User{Email: "tok-race@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 500_000})
	if err != nil {
		t.Fatal(err)
	}
	tokPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Pure 10k Tokens",
		PriceMicro:   5_000_000,
		DurationDays: 30,
		QuotaUnit:    domain.QuotaUnitTokens,
		QuotaTotal:   ptr64(10_000),
		StackingMode: domain.StackingModeParallel,
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, tokUser.ID, tokPlan.ID, t0); err != nil {
		t.Fatal(err)
	}
	tokKey, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: tokUser.ID, Name: "k", KeyPrefix: "sk-rm-tok", KeyHash: "hash-tok"})
	if err != nil {
		t.Fatal(err)
	}

	var okTok, quotaTok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := st.HoldBalance(ctx, HoldRequest{
				RequestID:        fmt.Sprintf("req_tok_%02d", idx),
				UserID:           tokUser.ID,
				APIKeyID:         tokKey.ID,
				ModelID:          "gpt-5",
				ModelBillingMode: domain.BillingPerToken,
				HoldMicro:        10_000,
				EstInputTokens:   600,
				EstOutputTokens:  400, // 1,000 tokens per request -> exactly 10 fit in 10,000
				Now:              t0.Add(time.Minute),
			})
			if err == nil {
				okTok.Add(1)
			} else if errors.Is(err, domain.ErrSubscriptionQuota) {
				quotaTok.Add(1)
			} else {
				t.Errorf("unexpected token race error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if okTok.Load() != 10 || quotaTok.Load() != 40 {
		t.Fatalf("expected 10 token holds and 40 rejections, got ok=%d rejected=%d", okTok.Load(), quotaTok.Load())
	}
	uAfter, _ := st.GetUserByID(ctx, tokUser.ID)
	if uAfter.BalanceMicro != 500_000 || uAfter.HeldMicro != 0 {
		t.Fatalf("wallet touched during token subscription race: %+v", uAfter)
	}

	// 2. Pure total-requests card (NO 5h / NO 7d limits!)
	reqUser, err := st.CreateUser(ctx, domain.User{Email: "req-race@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 500_000})
	if err != nil {
		t.Fatal(err)
	}
	reqPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Pure 10 Requests",
		PriceMicro:   5_000_000,
		DurationDays: 30,
		QuotaUnit:    domain.QuotaUnitRequests,
		QuotaTotal:   ptr64(10),
		StackingMode: domain.StackingModeParallel,
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, reqUser.ID, reqPlan.ID, t0); err != nil {
		t.Fatal(err)
	}
	reqKey, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: reqUser.ID, Name: "k", KeyPrefix: "sk-rm-req", KeyHash: "hash-req"})
	if err != nil {
		t.Fatal(err)
	}

	var okReq, quotaReq atomic.Int32
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := st.HoldBalance(ctx, HoldRequest{
				RequestID:        fmt.Sprintf("req_cnt_%02d", idx),
				UserID:           reqUser.ID,
				APIKeyID:         reqKey.ID,
				ModelID:          "flux-dev",
				ModelBillingMode: domain.BillingPerCall,
				HoldMicro:        50_000,
				RequestedUnits:   1,
				Now:              t0.Add(time.Minute),
			})
			if err == nil {
				okReq.Add(1)
			} else if errors.Is(err, domain.ErrSubscriptionQuota) {
				quotaReq.Add(1)
			} else {
				t.Errorf("unexpected request race error: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if okReq.Load() != 10 || quotaReq.Load() != 40 {
		t.Fatalf("expected 10 request holds and 40 rejections, got ok=%d rejected=%d", okReq.Load(), quotaReq.Load())
	}
}

func TestMultiUnitDisjointTokensWeightsAndModalityGuard(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	if _, err := st.UpsertModel(ctx, domain.Model{ID: "flux-image", DisplayName: "Flux", Modality: domain.ModalityImage, BillingMode: domain.BillingPerCall, FixedMicro: 40_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{ID: "translate-pro", DisplayName: "Translate Pro", Modality: domain.ModalityLLM, BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 3_000_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	// Token plan explicitly naming a per_call image model must be rejected at config time.
	if _, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Invalid Token Image Plan",
		PriceMicro:   1_000_000,
		DurationDays: 30,
		QuotaUnit:    domain.QuotaUnitTokens,
		QuotaTotal:   ptr64(100_000),
		ModelScope:   []string{"flux-image"},
		Enabled:      true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for token plan targeting per_call model, got %v", err)
	}

	user, _ := st.CreateUser(ctx, domain.User{Email: "disjoint@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 200_000})
	key, _ := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-dis", KeyHash: "hash-dis"})

	tokPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:              "Weighted Token Pack",
		PriceMicro:        9_900_000,
		DurationDays:      30,
		QuotaUnit:         domain.QuotaUnitTokens,
		QuotaTotal:        ptr64(10_000),
		StackingMode:      domain.StackingModeParallel,
		ModelScope:        []string{"*"},
		ModelWeights:      map[string]int64{"translate-pro": 3},
		OutputTokenWeight: 2,
		Enabled:           true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, user.ID, tokPlan.ID, t0); err != nil {
		t.Fatal(err)
	}

	// 1. Calling per_call image model MUST skip the wildcard token plan and fall through to wallet!
	hImg, err := st.HoldBalance(ctx, HoldRequest{
		RequestID:        "req_img_skip_tok",
		UserID:           user.ID,
		APIKeyID:         key.ID,
		ModelID:          "flux-image",
		ModelBillingMode: domain.BillingPerCall,
		HoldMicro:        40_000,
		RequestedUnits:   1,
		Now:              t0.Add(time.Minute),
	})
	if err != nil || hImg.FundingSource != domain.FundingWallet {
		t.Fatalf("expected per_call image model to skip token plan and use wallet, got hold=%+v err=%v", hImg, err)
	}
	_, _ = st.ReleaseHold(ctx, hImg.RequestID, "cleanup")

	// 2. Disjoint tokens settlement:
	// Input=100, CachedInput=50, CacheWrite=25 => inSide = 175
	// Output=200, Reasoning=100 => outSide = 300; OutputTokenWeight=2 => 600
	// Total before model weight = 775; ModelWeight["translate-pro"]=3 => 2,325 tokens!
	hTok, err := st.HoldBalance(ctx, HoldRequest{
		RequestID:        "req_tok_weighted",
		UserID:           user.ID,
		APIKeyID:         key.ID,
		ModelID:          "translate-pro",
		ModelBillingMode: domain.BillingPerToken,
		HoldMicro:        5_000,
		EstInputTokens:   100,
		EstOutputTokens:  200, // (100 + 200*2) * 3 = 1,500 hold units
		Now:              t0.Add(2 * time.Minute),
	})
	if err != nil || hTok.FundingSource != domain.FundingSubscription || hTok.HoldUnits != 1500 || hTok.QuotaUnit != domain.QuotaUnitTokens {
		t.Fatalf("unexpected weighted token hold: %+v err=%v", hTok, err)
	}
	if err := st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID:         "req_tok_weighted",
		UserID:            user.ID,
		APIKeyID:          key.ID,
		ModelID:           "translate-pro",
		InputTokens:       100,
		CachedInputTokens: 50,
		CacheWriteTokens:  25,
		OutputTokens:      200,
		ReasoningTokens:   100,
		ChargeMicro:       3_456, // Retail USD shadow value
		StatusCode:        200,
	}, false); err != nil {
		t.Fatal(err)
	}
	active, err := st.GetActiveSubscription(ctx, user.ID, t0.Add(3*time.Minute))
	if err != nil || active == nil || active.WindowTotal == nil {
		t.Fatalf("missing active window_total: %+v err=%v", active, err)
	}
	if active.WindowTotal.UsedMicro != 2325 || active.WindowTotal.HeldMicro != 0 || active.WindowTotal.RemainingMicro != 7675 {
		t.Fatalf("expected used=2325 held=0 rem=7675, got %+v", active.WindowTotal)
	}
	usageRec, err := st.GetUsageRecordByRequestID(ctx, user.ID, "req_tok_weighted")
	if err != nil || usageRec.AllowanceMicro != 3_456 || usageRec.WalletDebitMicro != 0 {
		t.Fatalf("expected allowance_micro=3456 shadow USD value, got %+v err=%v", usageRec, err)
	}

	// 3. Requests pack with n=4 images, settling to 2 actual images (weight=2 => hold 8, settle 4).
	imgPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Image Card",
		PriceMicro:   19_900_000,
		DurationDays: 30,
		QuotaUnit:    domain.QuotaUnitRequests,
		QuotaTotal:   ptr64(20),
		StackingMode: domain.StackingModeParallel,
		ModelScope:   []string{"flux-image"},
		ModelWeights: map[string]int64{"flux-image": 2},
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, user.ID, imgPlan.ID, t0); err != nil {
		t.Fatal(err)
	}
	hMulti, err := st.HoldBalance(ctx, HoldRequest{
		RequestID:        "req_img_n4",
		UserID:           user.ID,
		APIKeyID:         key.ID,
		ModelID:          "flux-image",
		ModelBillingMode: domain.BillingPerCall,
		HoldMicro:        160_000,
		RequestedUnits:   4, // 4 * weight(2) = 8 units held
		Now:              t0.Add(4 * time.Minute),
	})
	if err != nil || hMulti.FundingSource != domain.FundingSubscription || hMulti.HoldUnits != 8 {
		t.Fatalf("expected 8 request units held, got %+v err=%v", hMulti, err)
	}
	replay, _ := json.Marshal(map[string]any{"quantities": map[string]int64{"images": 2, "calls": 1}})
	if err := st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID:   "req_img_n4",
		UserID:      user.ID,
		APIKeyID:    key.ID,
		ModelID:     "flux-image",
		ChargeMicro: 80_000,
		ReplayUsage: replay,
		StatusCode:  200,
	}, false); err != nil {
		t.Fatal(err)
	}
	subs, err := st.ListActiveSubscriptions(ctx, user.ID, t0.Add(5*time.Minute))
	if err != nil || len(subs) != 2 {
		t.Fatalf("expected 2 active subscriptions, got %d err=%v", len(subs), err)
	}
	// Specific scope ["flux-image"] must sort ahead of wildcard ["*"]!
	if subs[0].Plan.ID != imgPlan.ID || subs[0].WindowTotal.UsedMicro != 4 || subs[0].WindowTotal.RemainingMicro != 16 {
		t.Fatalf("expected image card first with used=4 rem=16, got %+v", subs[0])
	}
}

func TestParallelStackingPriorityOverflowAndQueueIsolation(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

	user, _ := st.CreateUser(ctx, domain.User{Email: "stack@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 100_000})
	key, _ := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-stk", KeyHash: "hash-stk"})

	// 1. Base queue monthly plan (wildcard "*", 5h=500 tokens, 30 days)
	basePlan, _ := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Monthly Base",
		PriceMicro:   9_900_000,
		DurationDays: 30,
		QuotaUnit:    domain.QuotaUnitTokens,
		Quota5hMicro: ptr64(500),
		StackingMode: domain.StackingModeQueue,
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	// 2. Parallel dedicated booster (explicit ["translate-fast"], total=1000 tokens, 7 days)
	dedBooster, _ := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Translate Booster 7d",
		PriceMicro:   2_000_000,
		DurationDays: 7,
		QuotaUnit:    domain.QuotaUnitTokens,
		QuotaTotal:   ptr64(1000),
		StackingMode: domain.StackingModeParallel,
		ModelScope:   []string{"translate-fast"},
		Enabled:      true,
	})
	// 3. Long-term parallel wildcard booster (wildcard "*", total=2000 tokens, 365 days)
	longBooster, _ := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name:         "Long Booster 365d",
		PriceMicro:   15_000_000,
		DurationDays: 365,
		QuotaUnit:    domain.QuotaUnitTokens,
		QuotaTotal:   ptr64(2000),
		StackingMode: domain.StackingModeParallel,
		ModelScope:   []string{"*"},
		Enabled:      true,
	})

	baseSub, err := st.AdminGrantSubscription(ctx, admin, user.ID, basePlan.ID, t0)
	if err != nil {
		t.Fatal(err)
	}
	dedSub, err := st.AdminGrantSubscription(ctx, admin, user.ID, dedBooster.ID, t0)
	if err != nil {
		t.Fatal(err)
	}
	longSub, err := st.AdminGrantSubscription(ctx, admin, user.ID, longBooster.ID, t0)
	if err != nil {
		t.Fatal(err)
	}

	// Renewing the queue plan MUST chain right at baseSub.ExpiresAt (+30d), NOT after longSub.ExpiresAt (+365d)!
	renewSub, replayed, err := st.AdminGrantSubscriptionWithOptions(ctx, admin, user.ID, basePlan.ID, t0.Add(time.Hour), AdminGrantSubscriptionOptions{
		Queue:     true,
		SourceRef: "order:renew-001",
	})
	if err != nil || replayed || renewSub.Status != "scheduled" || !renewSub.StartsAt.Equal(baseSub.ExpiresAt) {
		t.Fatalf("queue renewal should start at baseSub.ExpiresAt (%v), got %+v replayed=%v err=%v", baseSub.ExpiresAt, renewSub, replayed, err)
	}
	// Idempotent replay with same source_ref returns existing subscription without double granting.
	replaySub, replayed, err := st.AdminGrantSubscriptionWithOptions(ctx, admin, user.ID, basePlan.ID, t0.Add(2*time.Hour), AdminGrantSubscriptionOptions{
		Queue:     true,
		SourceRef: "order:renew-001",
	})
	if err != nil || !replayed || replaySub.ID != renewSub.ID {
		t.Fatalf("expected idempotent replay of %s, got %+v replayed=%v err=%v", renewSub.ID, replaySub, replayed, err)
	}

	// Request 1 (900 tokens on translate-fast): consumes dedicated booster first (leaving 100 tokens).
	h1, err := st.HoldBalance(ctx, HoldRequest{
		RequestID: "req_stk_1", UserID: user.ID, APIKeyID: key.ID, ModelID: "translate-fast",
		ModelBillingMode: domain.BillingPerToken, HoldMicro: 1000, EstInputTokens: 900, Now: t0.Add(time.Minute),
	})
	if err != nil || *h1.UserSubscriptionID != dedSub.ID {
		t.Fatalf("expected dedicated booster %s first, got %+v err=%v", dedSub.ID, h1, err)
	}
	// Request 2 (400 tokens on translate-fast): dedicated booster only has 100 left -> overflows to baseSub (expires +30d < +365d)!
	h2, err := st.HoldBalance(ctx, HoldRequest{
		RequestID: "req_stk_2", UserID: user.ID, APIKeyID: key.ID, ModelID: "translate-fast",
		ModelBillingMode: domain.BillingPerToken, HoldMicro: 1000, EstInputTokens: 400, Now: t0.Add(2 * time.Minute),
	})
	if err != nil || *h2.UserSubscriptionID != baseSub.ID {
		t.Fatalf("expected overflow into baseSub %s, got %+v err=%v", baseSub.ID, h2, err)
	}
	// Request 3 (1500 tokens on translate-fast): neither dedSub (100 rem) nor baseSub (100 rem) fits -> overflows to longSub (2000 rem)!
	h3, err := st.HoldBalance(ctx, HoldRequest{
		RequestID: "req_stk_3", UserID: user.ID, APIKeyID: key.ID, ModelID: "translate-fast",
		ModelBillingMode: domain.BillingPerToken, HoldMicro: 1000, EstInputTokens: 1500, Now: t0.Add(3 * time.Minute),
	})
	if err != nil || *h3.UserSubscriptionID != longSub.ID {
		t.Fatalf("expected overflow into longSub %s, got %+v err=%v", longSub.ID, h3, err)
	}
	// Request 4 (600 tokens): all 3 packs insufficient -> returns QuotaExceededError preferring rolling 5h window!
	_, err = st.HoldBalance(ctx, HoldRequest{
		RequestID: "req_stk_4", UserID: user.ID, APIKeyID: key.ID, ModelID: "translate-fast",
		ModelBillingMode: domain.BillingPerToken, HoldMicro: 1000, EstInputTokens: 600, Now: t0.Add(4 * time.Minute),
	})
	var qErr *domain.QuotaExceededError
	if !errors.As(err, &qErr) || qErr.QuotaUnit != domain.QuotaUnitTokens || qErr.LimitingWindow != domain.WindowKind5h {
		t.Fatalf("expected tokens 5h QuotaExceededError, got %v", err)
	}

	// Settle h1 and verify ResetSubscriptionQuota zeroes used_micro on 'total' window while keeping held_micro untouched!
	if err := st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID: "req_stk_1", UserID: user.ID, APIKeyID: key.ID, ModelID: "translate-fast",
		InputTokens: 900, ChargeMicro: 500, StatusCode: 200,
	}, false); err != nil {
		t.Fatal(err)
	}
	affected, err := st.ResetSubscriptionQuota(ctx, admin, dedSub.ID, t0.Add(5*time.Minute))
	if err != nil || affected != 1 {
		t.Fatalf("expected 1 total window row reset, got affected=%d err=%v", affected, err)
	}
	subs, _ := st.ListActiveSubscriptions(ctx, user.ID, t0.Add(5*time.Minute))
	if subs[0].WindowTotal.UsedMicro != 0 || subs[0].WindowTotal.RemainingMicro != 1000 {
		t.Fatalf("expected reset total window 0/1000, got %+v", subs[0].WindowTotal)
	}
}

func TestM18CutoverPreservesTokenAndRequestPhysicalQuotas(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, admin, domain.CommerceSettings{BaseCurrency: domain.CNY, MarginFloorBPS: 1000}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Add(-time.Hour)
	user, _ := st.CreateUser(ctx, domain.User{Email: "cut@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 72_000_000})
	key, _ := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-cut", KeyHash: "hash-cut"})

	moneyPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name: "CNY Money Plan", PriceMicro: 72_000_000, DurationDays: 30,
		QuotaUnit: domain.QuotaUnitMoney, QuotaTotal: ptr64(144_000_000), Quota5hMicro: ptr64(36_000_000),
		StackingMode: domain.StackingModeQueue, ModelScope: []string{"*"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokenPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name: "CNY Token Pack", PriceMicro: 72_000_000, DurationDays: 30,
		QuotaUnit: domain.QuotaUnitTokens, QuotaTotal: ptr64(5_000_000),
		StackingMode: domain.StackingModeParallel, ModelScope: []string{"tok-model"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	reqPlan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name: "CNY Request Card", PriceMicro: 36_000_000, DurationDays: 30,
		QuotaUnit: domain.QuotaUnitRequests, QuotaTotal: ptr64(200),
		StackingMode: domain.StackingModeParallel, ModelScope: []string{"img-model"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, user.ID, moneyPlan.ID, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, user.ID, tokenPlan.ID, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminGrantSubscription(ctx, admin, user.ID, reqPlan.ID, t0); err != nil {
		t.Fatal(err)
	}

	// Record real usage on all 3 plans before cutover.
	for _, tc := range []struct {
		id, model string
		bm        domain.BillingMode
		holdMicro int64
		inTok     int64
		charge    int64
	}{
		{"r_money", "other-model", domain.BillingPerToken, 7_200_000, 100, 7_200_000},
		{"r_tok", "tok-model", domain.BillingPerToken, 1_000, 123_456, 1_000},
		{"r_req", "img-model", domain.BillingPerCall, 1_000, 0, 1_000},
	} {
		if _, err := st.HoldBalance(ctx, HoldRequest{
			RequestID: tc.id, UserID: user.ID, APIKeyID: key.ID, ModelID: tc.model,
			ModelBillingMode: tc.bm, HoldMicro: tc.holdMicro, EstInputTokens: tc.inTok, RequestedUnits: 1, Now: t0.Add(time.Minute),
		}); err != nil {
			t.Fatalf("hold %s failed: %v", tc.id, err)
		}
		if err := st.FinalizeUsage(ctx, domain.UsageRecord{
			RequestID: tc.id, UserID: user.ID, APIKeyID: key.ID, ModelID: tc.model,
			InputTokens: tc.inTok, ChargeMicro: tc.charge, StatusCode: 200,
		}, false); err != nil {
			t.Fatalf("finalize %s failed: %v", tc.id, err)
		}
	}

	// Execute full M18 CNY -> USD cutover at 1 USD = 7.20 CNY (7,200,000 ppm).
	const batch = "cutover-multiunit-1"
	const rate = int64(7_200_000)
	m0, err := st.LedgerMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLedgerMaintenance(ctx, admin, m0, "draining", batch); err != nil {
		t.Fatal(err)
	}
	m1, err := st.LedgerMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetLedgerMaintenance(ctx, admin, m1, "frozen", batch); err != nil {
		t.Fatal(err)
	}
	manifest, err := st.FrozenLedgerManifest(ctx, rate, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyLedgerCutover(ctx, CutoverApproval{
		BatchID: batch, SourceDigest: manifest.SourceDigest, RatePPM: rate, RateSource: "manual",
		RateAt: time.Now().UTC().Add(-time.Minute), Operator: "op1", Reviewer: "rev1", BackupID: "bak1",
	}, func(m domain.Model, _ int64) (string, int64, error) {
		return m.RetailSpecJSON, m.MinHoldMicro, nil
	}); err != nil {
		t.Fatalf("ApplyLedgerCutover failed: %v", err)
	}
	if _, err := st.VerifyLedgerCutover(ctx, batch); err != nil {
		t.Fatalf("VerifyLedgerCutover failed: %v", err)
	}
	if _, err := st.ReleaseVerifiedLedger(ctx, batch, "rev1"); err != nil {
		t.Fatalf("ReleaseVerifiedLedger failed: %v", err)
	}

	// Verify prices converted for all 3 plans, money quotas converted, tokens/requests quotas UNCHANGED!
	mPlanAfter, _ := st.GetLatestPlan(ctx, moneyPlan.ID)
	tPlanAfter, _ := st.GetLatestPlan(ctx, tokenPlan.ID)
	rPlanAfter, _ := st.GetLatestPlan(ctx, reqPlan.ID)
	if mPlanAfter.PriceMicro != 10_000_000 || *mPlanAfter.QuotaTotal != 20_000_000 || *mPlanAfter.Quota5hMicro != 5_000_000 {
		t.Fatalf("money plan cutover mismatch: %+v", mPlanAfter)
	}
	if tPlanAfter.PriceMicro != 10_000_000 || *tPlanAfter.QuotaTotal != 5_000_000 {
		t.Fatalf("token plan cutover corrupted physical tokens: %+v", tPlanAfter)
	}
	if rPlanAfter.PriceMicro != 5_000_000 || *rPlanAfter.QuotaTotal != 200 {
		t.Fatalf("request plan cutover corrupted physical requests: %+v", rPlanAfter)
	}

	subs, err := st.ListActiveSubscriptions(ctx, user.ID, time.Now().UTC())
	if err != nil || len(subs) != 3 {
		t.Fatalf("expected 3 active subs post-cutover, got %d err=%v", len(subs), err)
	}
	for _, s := range subs {
		switch s.Plan.ID {
		case moneyPlan.ID:
			if s.WindowTotal.UsedMicro != 1_000_000 || s.Window5h.UsedMicro != 1_000_000 {
				t.Fatalf("expected money windows converted to 1_000_000 USD micro, got total=%+v 5h=%+v", s.WindowTotal, s.Window5h)
			}
		case tokenPlan.ID:
			if s.WindowTotal.UsedMicro != 123_456 || s.WindowTotal.RemainingMicro != 5_000_000-123_456 {
				t.Fatalf("expected token window preserved at 123456, got %+v", s.WindowTotal)
			}
		case reqPlan.ID:
			if s.WindowTotal.UsedMicro != 1 || s.WindowTotal.RemainingMicro != 199 {
				t.Fatalf("expected request window preserved at 1, got %+v", s.WindowTotal)
			}
		}
	}
}
