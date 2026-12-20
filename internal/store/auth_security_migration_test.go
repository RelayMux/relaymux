package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestAuthSecurityMigration0012(t *testing.T) {
	for _, mode := range []string{"fresh", "upgrade"} {
		t.Run("sqlite/"+mode, func(t *testing.T) {
			checkAuthSecurityMigration(t, DriverSQLite, filepath.Join(t.TempDir(), "auth.db"), mode == "upgrade")
		})
		t.Run("postgres/"+mode, func(t *testing.T) {
			dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("local PostgreSQL DSN unavailable")
			}
			checkAuthSecurityMigration(t, DriverPostgres, dsn, mode == "upgrade")
		})
	}
}

func checkAuthSecurityMigration(t *testing.T, driver Driver, dsn string, upgrade bool) {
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
	defer db.Close()
	db.SetMaxOpenConns(1)
	st := &Store{db: db, driver: driver, secretKey: deriveSecretKey("auth-migration-test")}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, st.rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("auth_test")
		exec("CREATE SCHEMA " + schema)
		defer func() {
			if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
				t.Error(err)
			}
		}()
		exec("SET search_path TO " + schema)
	}
	seed := func() {
		exec(`INSERT INTO users(id,email,password_hash) VALUES('user','fixture@example.test','fixture-hash')`)
		exec(`INSERT INTO api_keys(id,user_id,name,key_prefix,key_hash) VALUES('key','user','fixture','prefix','fixture-key-hash')`)
	}
	files, err := migrations.ForDialect(string(driver))
	if err != nil {
		t.Fatal(err)
	}
	if upgrade {
		exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
		for _, m := range files[:11] {
			exec(m.SQL)
			exec("INSERT INTO schema_migrations(version) VALUES(?)", m.Version)
		}
		seed()
	}
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !upgrade {
		seed()
	}
	assertState := func(s *Store, wantStep int64, wantIPs string) {
		t.Helper()
		var step int64
		if err := s.db.QueryRowContext(ctx, `SELECT totp_last_used_step FROM users WHERE id='user'`).Scan(&step); err != nil || step != wantStep {
			t.Fatalf("TOTP step = %d, %v; want %d", step, err, wantStep)
		}
		var ips string
		if err := s.db.QueryRowContext(ctx, `SELECT allowed_ips_json FROM api_keys WHERE id='key'`).Scan(&ips); err != nil || ips != wantIPs {
			t.Fatalf("allowed IPs = %q, %v; want %q", ips, err, wantIPs)
		}
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil || count != len(files) {
			t.Fatalf("migration count = %d, %v; want %d", count, err, len(files))
		}
	}
	assertState(st, 0, "[]")
	exec(`UPDATE users SET totp_enabled = ? WHERE id='user'`, true)
	const step = int64(3_000_000_001)
	if ok, err := st.ConsumeUserTOTPStep(ctx, "user", step); err != nil || !ok {
		t.Fatalf("consume step: %v, %v", ok, err)
	}
	if ok, err := st.ConsumeUserTOTPStep(ctx, "user", step); err != nil || ok {
		t.Fatalf("re-consume step: %v, %v", ok, err)
	}
	if _, err := st.UpdateAPIKey(ctx, domain.APIKey{ID: "key", UserID: "user", AllowedIPs: []string{"192.0.2.9/24"}}); err != nil {
		t.Fatal(err)
	}
	assertState(st, step, `["192.0.2.0/24"]`)
	if driver == DriverSQLite {
		backup := filepath.Join(t.TempDir(), "backup.db")
		exec("VACUUM INTO ?", backup)
		restored, err := Open(ctx, Config{Driver: DriverSQLite, DSN: backup, SecretKey: "auth-migration-test"})
		if err != nil {
			t.Fatal(err)
		}
		defer restored.Close()
		assertState(restored, step, `["192.0.2.0/24"]`)
		if ok, err := restored.ConsumeUserTOTPStep(ctx, "user", step); err != nil || ok {
			t.Fatalf("restored store accepted consumed step: %v, %v", ok, err)
		}
	}
}

func TestTOTPStateRejectsStaleVerifiedSecret(t *testing.T) {
	st := openM6OpsStore(t)
	ctx := t.Context()
	u, err := st.CreateUser(ctx, domain.User{Email: "totp@example.test", PasswordHash: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	a := domain.Actor{UserID: u.ID}
	if err := st.SetUserTOTP(ctx, a, u.ID, "first-fixture", false, "auth.totp.setup"); err != nil {
		t.Fatal(err)
	}
	state, err := st.GetUserTOTPState(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserTOTP(ctx, a, u.ID, "second-fixture", false, "auth.totp.setup"); err != nil {
		t.Fatal(err)
	}
	if err := st.EnableUserTOTP(ctx, a, state, 100); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("stale setup could enable TOTP: %v", err)
	}
	readState := func() UserTOTPState {
		t.Helper()
		state, err := st.GetUserTOTPState(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	assertStep := func(want int64) {
		t.Helper()
		var got int64
		if err := st.db.QueryRowContext(ctx, `SELECT totp_last_used_step FROM users WHERE id=?`, u.ID).Scan(&got); err != nil || got != want {
			t.Fatalf("step = %d, %v; want %d", got, err, want)
		}
	}
	if err := st.EnableUserTOTP(ctx, a, readState(), 100); err != nil {
		t.Fatal(err)
	}
	assertStep(100)
	state = readState()
	if err := st.DisableUserTOTP(ctx, a, state, 100); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("disable accepted previously consumed step: %v", err)
	}
	assertStep(100)
	if err := st.DisableUserTOTP(ctx, a, state, 101); err != nil {
		t.Fatal(err)
	}
	assertStep(0)
	for _, secret := range []string{"third-fixture", "fourth-fixture"} {
		if err := st.SetUserTOTP(ctx, a, u.ID, secret, false, "auth.totp.setup"); err != nil {
			t.Fatal(err)
		}
		assertStep(0)
		if err := st.EnableUserTOTP(ctx, a, readState(), 100); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := st.ConsumeVerifiedUserTOTPStep(ctx, state, 101); err != nil || ok {
		t.Fatalf("step verified against replaced secret was consumed: %v, %v", ok, err)
	}
	if err := st.RecordSecurityAudit(ctx, domain.Actor{IP: "192.0.2.1"}, "auth.login.failed", "", map[string]any{"reason": "invalid_credentials"}); err != nil {
		t.Fatal(err)
	}
	var actor string
	if err := st.db.QueryRowContext(ctx, `SELECT actor_user_id FROM admin_audit_logs WHERE action='auth.login.failed'`).Scan(&actor); err != nil || actor != "anonymous" {
		t.Fatalf("anonymous audit actor = %q, %v", actor, err)
	}
}
