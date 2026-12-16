package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

// Install only M0 and M1 first to exercise the real upgrade path. PostgreSQL
// runs in a throwaway schema on a single connection with its own search_path.
func upgradeCommerce(t *testing.T, driver Driver, dsn string) *Store {
	t.Helper()
	ctx := t.Context()
	name := "sqlite"
	if driver == DriverPostgres {
		name = "pgx"
	}
	db, err := sql.Open(name, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("commerce_test")
		exec("CREATE SCHEMA " + schema)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
		})
		exec("SET search_path TO " + schema)
	} else {
		exec("PRAGMA foreign_keys=ON")
	}
	st := &Store{db: db, driver: driver}
	files, err := migrations.ForDialect(string(driver))
	if err != nil || len(files) < 3 {
		t.Fatalf("missing migrations: %v", err)
	}
	exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
	for _, f := range files[:2] {
		exec(f.SQL)
		exec(st.rebind("INSERT INTO schema_migrations(version) VALUES (?)"), f.Version)
	}
	exec("INSERT INTO users(id,email,password_hash,balance_micro) VALUES ('m1','m1@example.test','unused',123456789)")
	exec("INSERT INTO ledger_entries(id,user_id,event_type,delta_micro,balance_after_micro,idempotency_key) VALUES ('e','m1','topup',123456789,123456789,'t')")
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func TestCommerceUpgrade(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseCommerce(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseCommerce(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseCommerce(t *testing.T, s *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	cfg, err := s.CommerceSettings(ctx)
	if err != nil || cfg.BaseCurrency != "" || cfg.Revision != 0 {
		t.Fatalf("unexpected default: %+v %v", cfg, err)
	}
	cfg.BaseCurrency = domain.CNY
	saved, err := s.SaveCommerceSettings(ctx, actor, cfg)
	if err != nil || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	if _, err = s.SaveCommerceSettings(ctx, actor, cfg); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("stale revision", err)
	}
	next := saved
	next.BaseCurrency = domain.USD
	if _, err = s.SaveCommerceSettings(ctx, actor, next); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("redenomination", err)
	}
	next = saved
	next.MarginFloorBPS = 200
	if _, err = s.SaveCommerceSettings(ctx, domain.Actor{}, next); err == nil {
		t.Fatal("missing actor accepted")
	}
	if actual, err := s.CommerceSettings(ctx); err != nil || actual != saved {
		t.Fatal("partial settings write", actual, err)
	}
	if _, err = s.AdjustBalanceAs(ctx, domain.Actor{}, "m1", 5, "adjust", "test", "failed"); err == nil {
		t.Fatal("unaudited debit")
	}
	user, err := s.GetUserByID(ctx, "m1")
	if err != nil || user.BalanceMicro != 123456789 {
		t.Fatal("balance changed", user.BalanceMicro, err)
	}
	for i := range 2 {
		res, err := s.AdjustBalanceAs(ctx, actor, "m1", -1, "adjust", "test", "once")
		if err != nil || res.BalanceAfterMicro != 123456788 || res.Duplicate != (i == 1) {
			t.Fatal(res, err)
		}
	}
	if _, err = s.LatestFX(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing quote", err)
	}
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	q := domain.FXQuote{RatePPM: 7200000, Source: "test", QuotedAt: now, FetchedAt: now}
	savedFX, err := s.RecordFX(ctx, actor, q)
	if err != nil {
		t.Fatal(err)
	}
	q.RatePPM = 3000000
	if _, err = s.RecordFX(ctx, actor, q); err == nil {
		t.Fatal("invalid rate accepted")
	}
	q.RatePPM = 6900000
	q.QuotedAt = now.Add(-time.Hour)
	if _, err = s.RecordFX(ctx, actor, q); err != nil {
		t.Fatal(err)
	}
	if actual, err := s.LatestFX(ctx); err != nil || actual != savedFX {
		t.Fatal("stale quote replaced valid quote", actual, err)
	}
	logs, err := s.ListAuditLogs(ctx, 100)
	if err != nil || len(logs) != 4 {
		t.Fatalf("audit=%+v err=%v", logs, err)
	}
	for _, item := range logs {
		if item.ActorID != "admin" || item.IP != "127.0.0.1" || item.CreatedAt.IsZero() || len(item.Detail) == 0 {
			t.Fatalf("bad audit entry: %+v", item)
		}
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,model_scope_json) VALUES('bad',1,'none',99,30,'[]')"); err == nil {
		t.Fatal("plan with no limits")
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,model_scope_json,quota_5h_micro,quota_7d_micro) VALUES('plan',1,'test',99,30,'[]',5,10)"); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"s1", "s2"} {
		_, err = s.db.ExecContext(ctx, s.rebind("INSERT INTO user_subscriptions (id,user_id,plan_id,plan_revision,status,starts_at,expires_at,source,source_ref) VALUES (?,'m1','plan',1,'active','2026-12-01','2026-12-31','admin',?)"), id, id)
		if i == 0 && err != nil || i == 1 && (err == nil || !strings.Contains(err.Error(), "unique") && !strings.Contains(err.Error(), "UNIQUE")) {
			t.Fatalf("subscription %d err=%v", i, err)
		}
	}

	exerciseCommerceSettlement(t, s)
}

func exerciseCommerceSettlement(t *testing.T, s *Store) {
	ctx := t.Context()
	m, err := s.UpsertModel(ctx, domain.Model{ID: "price", Enabled: true, BillingMode: domain.BillingPerCall, FixedMicro: 520})
	if err != nil || m.RetailRevision != 1 {
		t.Fatal(m, err)
	}
	changed, err := s.UpsertModel(ctx, m)
	if err != nil || changed.RetailRevision != 2 {
		t.Fatal(changed, err)
	}
	if _, err = s.UpsertModel(ctx, m); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("stale model revision", err)
	}
	p, err := s.CreateProvider(ctx, domain.Provider{Name: "source", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: p.ID, UpstreamModel: "up", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if r, err = s.UpdateRoute(ctx, r); err != nil || r.CostRevision != 2 {
		t.Fatal(r, err)
	}
	k, err := s.CreateAPIKey(ctx, domain.APIKey{UserID: "m1", KeyHash: "unused", KeyPrefix: "test", Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.HoldBalance(ctx, HoldRequest{RequestID: "sale", UserID: "m1", APIKeyID: k.ID, ModelID: m.ID, HoldMicro: 520, RetailRevision: 2, RetailSnapshot: "{}"})
	if err != nil {
		t.Fatal(err)
	}
	rate, err := s.LatestFX(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.StartAttempt(ctx, domain.SupplierAttempt{RequestID: h.RequestID, Attempt: 1, ProviderID: p.ID, RouteID: r.ID, Revision: r.CostRevision, Currency: domain.USD, FXID: rate.ID, RatePPM: rate.RatePPM, Snapshot: "{}"}); err != nil {
		t.Fatal(err)
	}
	rec := domain.UsageRecord{RequestID: h.RequestID, UserID: h.UserID, APIKeyID: k.ID, ModelID: m.ID, RouteID: r.ID, ChargeMicro: 520, StatusCode: 200, LineItems: []byte("[]")}
	cost := &domain.SupplierCost{Attempt: 1, OriginalMicro: 50, CostMicro: 360}
	for range 2 {
		if err = s.FinalizePurchase(ctx, rec, false, cost); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.RecoverUsage(ctx); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListUsageRecords(ctx, "m1", 2)
	if err != nil || len(list) != 1 || list[0].ChargeMicro != 520 {
		t.Fatal(list, err)
	}
	var amount int64
	if err = s.db.QueryRowContext(ctx, "SELECT cost_micro FROM supplier_attempts WHERE request_id='sale' AND status='settled'").Scan(&amount); err != nil || amount != 360 {
		t.Fatal("cost", amount, err)
	}
}
