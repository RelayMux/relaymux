package store

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"modernc.org/sqlite"
)

func attachSQLCounter(t *testing.T, s *Store) (selects *atomic.Int64, readTable func(string) int64, updateCol func(table, col string) int64, reset func()) {
	t.Helper()
	var sel atomic.Int64
	var mu sync.Mutex
	reads := make(map[string]int64)
	updates := make(map[string]int64)

	conn, err := s.SQLDB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, arg2, _, _ string) sqlite.AuthorizerReturnCode {
			switch action {
			case sqlite.AuthSelect:
				sel.Add(1)
			case sqlite.AuthRead:
				mu.Lock()
				reads[arg1]++
				mu.Unlock()
			case sqlite.AuthUpdate:
				mu.Lock()
				updates[arg1+"."+arg2]++
				mu.Unlock()
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	return &sel,
		func(table string) int64 {
			mu.Lock()
			defer mu.Unlock()
			return reads[table]
		},
		func(table, col string) int64 {
			mu.Lock()
			defer mu.Unlock()
			return updates[table+"."+col]
		},
		func() {
			sel.Store(0)
			mu.Lock()
			clear(reads)
			clear(updates)
			mu.Unlock()
		}
}

func TestP0HotCachePartitionsAndInvalidations(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "p0-hot-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Warm hotBrand and hotLedgerCurrency before setup, then verify InitializeFirstAdmin invalidates both.
	if _, err := s.ResolveBrandByHost(ctx, "example.test"); err != nil {
		t.Fatal(err)
	}
	if cur, err := s.LedgerCurrency(ctx); err != nil || cur.Currency != "" {
		t.Fatalf("expected unconfigured currency before setup, got %+v %v", cur, err)
	}
	admin, err := s.InitializeFirstAdmin(ctx, FirstAdminParams{
		Email:        "setup@example.test",
		PasswordHash: "hashed",
		BrandName:    "SetupBrand",
		BaseCurrency: domain.USD,
	})
	if err != nil {
		t.Fatal(err)
	}
	if brand, err := s.ResolveBrandByHost(ctx, "example.test"); err != nil || brand.BrandName != "SetupBrand" {
		t.Fatalf("hotBrand stale after InitializeFirstAdmin: %+v %v", brand, err)
	}
	if cur, err := s.LedgerCurrency(ctx); err != nil || cur.Currency != domain.USD {
		t.Fatalf("hotLedgerCurrency stale after InitializeFirstAdmin: %+v %v", cur, err)
	}

	actor := domain.Actor{UserID: admin.ID}
	u, err := s.CreateUser(ctx, domain.User{
		Email:        "user@example.test",
		PasswordHash: "secret-hash",
		Role:         domain.RoleUser,
		Status:       "active",
		BalanceMicro: 999999,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAPIKey(ctx, domain.APIKey{
		UserID:        u.ID,
		Name:          "primary",
		KeyPrefix:     "rmx_p0",
		KeyHash:       "p0-hash-1",
		AllowedModels: []string{"model-a", "model-b"},
		AllowedIPs:    []string{"127.0.0.1/32"},
	})
	if err != nil {
		t.Fatal(err)
	}
	provA, err := s.CreateProvider(ctx, domain.Provider{Name: "prov-a", BaseURL: "https://a.example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	provB, err := s.CreateProvider(ctx, domain.Provider{Name: "prov-b", BaseURL: "https://b.example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	modA, err := s.UpsertModel(ctx, domain.Model{ID: "model-a", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	modB, err := s.UpsertModel(ctx, domain.Model{ID: "model-b", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	routeA, err := s.CreateRoute(ctx, domain.ModelRoute{ModelID: modA.ID, ProviderID: provA.ID, UpstreamModel: "a", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRoute(ctx, domain.ModelRoute{ModelID: modB.ID, ProviderID: provB.ID, UpstreamModel: "b", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	selects, _, _, reset := attachSQLCounter(t, s)

	// Warm all new P0 hot partitions (including negative lookups for ref plan & tier override).
	for name, fn := range map[string]func() error{
		"brand":    func() error { _, e := s.ResolveBrandByHost(ctx, "example.test"); return e },
		"currency": func() error { _, e := s.LedgerCurrency(ctx); return e },
		"refPlanNeg": func() error {
			_, e := s.ActiveReferencePricePlan(ctx, modA.ID)
			if errors.Is(e, domain.ErrNotFound) {
				return nil
			}
			return e
		},
		"procRef":  func() error { return s.CheckReferenceDispatch(ctx, routeA, time.Now()) },
		"limits":   func() error { _, e := s.ResolveEffectiveUserLimits(ctx, u.ID); return e },
		"authKey":  func() error { _, e := s.GetAuthAPIKeyByHash(ctx, key.KeyHash); return e },
		"authUser": func() error { _, e := s.GetAuthUserByID(ctx, u.ID); return e },
		"pinRoute": func() error {
			pinned, e := s.PinRouteCall(ctx, "req_pin_none", routeA.ID, time.Now().Add(time.Minute))
			if e == nil && pinned {
				return errors.New("unexpected pin for non-compute route")
			}
			return e
		},
		"routesA": func() error { _, e := s.ListRoutesForModel(ctx, modA.ID, true); return e },
		"routesB": func() error { _, e := s.ListRoutesForModel(ctx, modB.ID, true); return e },
	} {
		if err := fn(); err != nil {
			t.Fatalf("warmup %s: %v", name, err)
		}
		before := selects.Load()
		if err := fn(); err != nil {
			t.Fatalf("reread %s: %v", name, err)
		}
		if got := selects.Load() - before; got != 0 {
			t.Fatalf("reread %s executed %d SELECTs, want 0", name, got)
		}
	}

	// Verify auth projections omit financial & secret fields while direct GetUserByID remains uncached.
	authUser, err := s.GetAuthUserByID(ctx, u.ID)
	if err != nil || authUser.BalanceMicro != 0 || authUser.PasswordHash != "" || authUser.Status != "active" {
		t.Fatalf("unexpected GetAuthUserByID projection: %+v %v", authUser, err)
	}
	authKey, err := s.GetAuthAPIKeyByHash(ctx, key.KeyHash)
	if err != nil || authKey.ID != key.ID || len(authKey.AllowedModels) != 2 {
		t.Fatalf("unexpected GetAuthAPIKeyByHash projection: %+v %v", authKey, err)
	}
	authKey.AllowedModels[0] = "caller-mutated"
	if again, err := s.GetAuthAPIKeyByHash(ctx, key.KeyHash); err != nil || again.AllowedModels[0] != "model-a" {
		t.Fatalf("GetAuthAPIKeyByHash shared slice across callers: %+v %v", again, err)
	}

	// Selective RecordProviderHealth invalidation: provA circuit open evicts model-a, keeps model-b warm (0 SELECTs).
	until := time.Now().UTC().Add(30 * time.Second)
	if err := s.RecordProviderHealth(ctx, provA.ID, "circuit_open", "429", &until); err != nil {
		t.Fatal(err)
	}
	reset()
	if rowsB, err := s.ListRoutesForModel(ctx, modB.ID, true); err != nil || len(rowsB) != 1 || selects.Load() != 0 {
		t.Fatalf("model-b route cache was unnecessarily evicted: err=%v selects=%d", err, selects.Load())
	}
	if rowsA, err := s.ListRoutesForModel(ctx, modA.ID, true); err != nil || rowsA[0].Provider.HealthStatus != "circuit_open" {
		t.Fatalf("model-a did not reflect provA health update: %+v %v", rowsA, err)
	}

	// Immediate invalidations on brand, tier override, key revocation, and user disable.
	if _, err := s.UpsertBrand(ctx, domain.BrandConfig{Host: "example.test", BrandName: "UpdatedBrand"}); err != nil {
		t.Fatal(err)
	}
	if b, err := s.ResolveBrandByHost(ctx, "example.test"); err != nil || b.BrandName != "UpdatedBrand" {
		t.Fatalf("hotBrand stale after UpsertBrand: %+v %v", b, err)
	}

	tier, err := s.GetDefaultAccessTier(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rpmOv := 777
	if _, err := s.UpsertUserTierOverride(ctx, domain.UserTierOverride{
		UserID:           u.ID,
		TierID:           tier.ID,
		RPMLimitOverride: &rpmOv,
		UpdatedBy:        admin.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if eff, err := s.ResolveEffectiveUserLimits(ctx, u.ID); err != nil || eff.RPMLimit != 777 {
		t.Fatalf("hotUserTierOverride stale after upsert: %+v %v", eff, err)
	}

	if _, err := s.AdminSetAPIKeyStatus(ctx, actor, key.ID, domain.APIKeyStatusDisabled); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuthAPIKeyByHash(ctx, key.KeyHash); err != nil || got.Status != domain.APIKeyStatusDisabled {
		t.Fatalf("hotAuthKey stale after disable: %+v %v", got, err)
	}
	if err := s.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuthAPIKeyByHash(ctx, key.KeyHash); err != nil || got.Status != domain.APIKeyStatusRevoked {
		t.Fatalf("hotAuthKey stale after revoke: %+v %v", got, err)
	}
	if _, _, err := s.SetUserStatus(ctx, actor, u.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetAuthUserByID(ctx, u.ID); err != nil || got.Status != "disabled" {
		t.Fatalf("hotAuthUser stale after disable: %+v %v", got, err)
	}
}

func TestP0TouchAPIKeyLastUsedDebounceAndMaintenance(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "p0-touch-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	u, err := s.CreateUser(ctx, domain.User{Email: "touch@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, Name: "k", KeyPrefix: "rmx_t", KeyHash: "touch-hash"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, updateCol, reset := attachSQLCounter(t, s)

	// 10 hot-path touches produce 0 DB updates before flush.
	for range 10 {
		s.TouchAPIKeyLastUsed(ctx, key.ID)
	}
	if got := updateCol("api_keys", "last_used_at"); got != 0 {
		t.Fatalf("TouchAPIKeyLastUsed wrote synchronously %d times, want 0", got)
	}

	// Single flush persists once.
	if err := s.FlushKeyLastUsed(ctx); err != nil {
		t.Fatal(err)
	}
	if got := updateCol("api_keys", "last_used_at"); got != 1 {
		t.Fatalf("FlushKeyLastUsed updated last_used_at %d times, want 1", got)
	}
	saved, err := s.GetAPIKeyByID(ctx, key.ID)
	if err != nil || saved.LastUsedAt == nil {
		t.Fatalf("expected persisted last_used_at after flush: %+v %v", saved, err)
	}

	// Subsequent touches inside 60s debounce window are ignored on flush.
	reset()
	s.TouchAPIKeyLastUsed(ctx, key.ID)
	if err := s.FlushKeyLastUsed(ctx); err != nil {
		t.Fatal(err)
	}
	if got := updateCol("api_keys", "last_used_at"); got != 0 {
		t.Fatalf("debounced touch flushed %d times, want 0", got)
	}

	// Touches during frozen/verifying maintenance are discarded and never leak after returning to normal.
	key2, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, Name: "k2", KeyPrefix: "rmx_t2", KeyHash: "touch-hash-2"})
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: u.ID}
	state, err := s.LedgerMaintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, next := range []string{"draining", "frozen"} {
		if err := s.SetLedgerMaintenance(ctx, actor, state, next, "batch-1"); err != nil {
			t.Fatal(err)
		}
		state, _ = s.LedgerMaintenance(ctx)
	}
	s.TouchAPIKeyLastUsed(ctx, key2.ID)
	if err := s.FlushKeyLastUsed(ctx); err != nil {
		t.Fatalf("FlushKeyLastUsed during frozen returned error: %v", err)
	}
	if err := s.SetLedgerMaintenance(ctx, actor, state, "normal", "batch-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushKeyLastUsed(ctx); err != nil {
		t.Fatal(err)
	}
	saved2, err := s.GetAPIKeyByID(ctx, key2.ID)
	if err != nil || saved2.LastUsedAt != nil {
		t.Fatalf("maintenance-window touch leaked to DB: %+v %v", saved2, err)
	}
}

func TestP0HoldSkipsSubscriptionBlindWriteAndBackgroundExpires(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "p0-sub-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	u, err := s.CreateUser(ctx, domain.User{Email: "sub@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active", BalanceMicro: 10000})
	if err != nil {
		t.Fatal(err)
	}
	key, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, Name: "k", KeyPrefix: "rmx_s", KeyHash: "sub-hash"})
	if err != nil {
		t.Fatal(err)
	}
	q5 := int64(100000)
	plan, err := s.CreatePlan(ctx, domain.Actor{UserID: u.ID}, domain.SubscriptionPlan{
		Name:         "Expired Plan",
		PriceMicro:   1000,
		DurationDays: 30,
		Quota5hMicro: &q5,
		ModelScope:   []string{"*"},
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pastStart := time.Now().UTC().Add(-48 * time.Hour)
	pastEnd := time.Now().UTC().Add(-24 * time.Hour)
	if _, err := s.db.ExecContext(ctx, s.rebind(`
		INSERT INTO user_subscriptions (id, user_id, plan_id, plan_revision, status, starts_at, expires_at, source, source_ref)
		VALUES ('sub_elapsed', ?, ?, ?, 'active', ?, ?, 'admin', 'fixture')
	`), u.ID, plan.ID, plan.Revision, s.nowParam(pastStart), s.nowParam(pastEnd)); err != nil {
		t.Fatal(err)
	}

	_, _, updateCol, _ := attachSQLCounter(t, s)
	hold, err := s.HoldBalance(ctx, HoldRequest{
		RequestID: "req_wallet_only",
		UserID:    u.ID,
		APIKeyID:  key.ID,
		ModelID:   "gpt-4o",
		HoldMicro: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if hold.FundingSource != domain.FundingWallet {
		t.Fatalf("expected wallet funding for expired sub, got %s", hold.FundingSource)
	}
	if got := updateCol("user_subscriptions", "status"); got != 0 {
		t.Fatalf("HoldBalance ran %d blind UPDATEs on user_subscriptions, want 0", got)
	}

	expired, err := s.ExpireSubscriptions(ctx, time.Now().UTC())
	if err != nil || expired != 1 {
		t.Fatalf("ExpireSubscriptions = %d, %v; want 1, nil", expired, err)
	}
	var status string
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM user_subscriptions WHERE id = 'sub_elapsed'`).Scan(&status); err != nil || status != "expired" {
		t.Fatalf("expected background expiry to set status=expired, got %q %v", status, err)
	}
}
