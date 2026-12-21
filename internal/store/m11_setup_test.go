package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestM11InitializeFirstAdminAcrossStores(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		cfg := Config{Driver: DriverSQLite, DSN: filepath.Join(t.TempDir(), "setup.db")}
		a := openM11SetupStore(t, cfg)
		b := openM11SetupStore(t, cfg)
		exerciseM11ExclusiveSetup(t, a, b)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("requires the local PostgreSQL test DSN")
		}
		a := openM6SessionPostgresStore(t, dsn)
		var schema string
		if err := a.db.QueryRowContext(t.Context(), "SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg.RuntimeParams["search_path"] = schema
		db := stdlib.OpenDB(*cfg)
		t.Cleanup(func() { _ = db.Close() })
		exerciseM11ExclusiveSetup(t, a, &Store{driver: DriverPostgres, db: db})
	})
}

func openM11SetupStore(t *testing.T, cfg Config) *Store {
	t.Helper()
	st, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func exerciseM11ExclusiveSetup(t *testing.T, a, b *Store) {
	t.Helper()
	ctx := t.Context()
	if exists, err := a.HasStoredDataForSecretKey(ctx); err != nil || exists {
		t.Fatalf("new database contains data = %v, err = %v", exists, err)
	}
	// Warm commerce on both stores before the race to test winner invalidation.
	for _, st := range []*Store{a, b} {
		if _, err := st.CommerceSettings(ctx); err != nil {
			t.Fatal(err)
		}
	}

	type result struct {
		st  *Store
		u   domain.User
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 10)
	on := true
	for i := range 10 {
		go func(st *Store) {
			<-start
			u, err := st.InitializeFirstAdmin(ctx, FirstAdminParams{
				Email: fmt.Sprintf("setup%d@example.test", i), PasswordHash: "fixture",
				BrandName: "Setup Gateway", BaseCurrency: domain.CNY, RegistrationEnabled: &on, IP: "192.0.2.2",
			})
			results <- result{st: st, u: u, err: err}
		}([]*Store{a, b}[i%2])
	}
	close(start)
	winners := 0
	for range 10 {
		r := <-results
		if errors.Is(r.err, domain.ErrConflict) {
			continue
		}
		if r.err != nil {
			t.Fatal(r.err)
		}
		winners++
		if r.u.Role != domain.RoleAdmin || r.u.Status != "active" || r.u.BalanceMicro != 0 {
			t.Fatal("first account is not an active zero-balance administrator")
		}
		settings, err := r.st.CommerceSettings(ctx)
		if err != nil || settings.BaseCurrency != domain.CNY || settings.Revision != 1 {
			t.Fatalf("commerce settings did not refresh: %+v %v", settings, err)
		}
		audits, total, err := r.st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "auth.setup.completed", Limit: 10})
		if err != nil || total != 1 || len(audits) != 1 || audits[0].ActorID != r.u.ID || audits[0].IP != "192.0.2.2" {
			t.Fatalf("setup audit missing: total=%d err=%v", total, err)
		}
	}
	if users, err := a.CountUsers(ctx); err != nil || winners != 1 || users != 1 {
		t.Fatalf("winners=%d users=%d err=%v", winners, users, err)
	}
	brand, err := a.ResolveBrandByHost(ctx, domain.DefaultBrandHost)
	if err != nil || brand.BrandName != "Setup Gateway" {
		t.Fatalf("unexpected brand: %v %v", brand.BrandName, err)
	}
	console, err := a.ConsoleConfig(ctx)
	if err != nil || !console.RegistrationEnabled {
		t.Fatalf("registration setting did not persist: %v", err)
	}
	if exists, err := a.HasStoredDataForSecretKey(ctx); err != nil || !exists {
		t.Fatalf("initialized database contains data = %v, err = %v", exists, err)
	}
}

func TestM11InitializeFirstAdminRollsBackOnAuditFailure(t *testing.T) {
	st := openM11SetupStore(t, Config{Driver: DriverSQLite, DSN: ":memory:"})
	ctx := t.Context()
	if _, err := st.db.ExecContext(ctx, `CREATE TRIGGER reject_setup_audit BEFORE INSERT ON admin_audit_logs
		WHEN NEW.action='auth.setup.completed' BEGIN SELECT RAISE(ABORT, 'setup audit rejected'); END`); err != nil {
		t.Fatal(err)
	}
	on := true
	input := FirstAdminParams{Email: "setup@example.test", PasswordHash: "fixture",
		BrandName: "New Brand", BaseCurrency: domain.USD, RegistrationEnabled: &on}
	if _, err := st.InitializeFirstAdmin(ctx, input); err == nil {
		t.Fatal("setup committed despite audit failure")
	}
	if exists, err := st.HasStoredDataForSecretKey(ctx); err != nil || exists {
		t.Fatalf("rollback left account or settings data: %v %v", exists, err)
	}
	brand, err := st.ResolveBrandByHost(ctx, domain.DefaultBrandHost)
	if err != nil || brand.BrandName == input.BrandName {
		t.Fatalf("rollback left brand data: %v %v", brand.BrandName, err)
	}
	if _, err := st.db.ExecContext(ctx, "DROP TRIGGER reject_setup_audit"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InitializeFirstAdmin(ctx, input); err != nil {
		t.Fatalf("retry after rollback failed: %v", err)
	}
}
