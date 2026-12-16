package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestSQLiteOpenMigrateAndBrandLifecycle(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nested", "relaymux.db")

	st, err := Open(ctx, Config{
		Driver: DriverSQLite,
		DSN:    dbPath,
	})
	if err != nil {
		t.Fatalf("Open sqlite failed: %v", err)
	}

	if st.Driver() != DriverSQLite {
		t.Fatalf("Driver() = %q, want %q", st.Driver(), DriverSQLite)
	}
	if err := st.PingContext(ctx); err != nil {
		t.Fatalf("PingContext failed: %v", err)
	}

	// Idempotent re-migration must succeed cleanly.
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("re-running Migrate failed: %v", err)
	}

	// Default brand seeded by 0001_init.sql.
	defBrand, err := st.ResolveBrandByHost(ctx, "unknown-tenant.example.test:8080")
	if err != nil {
		t.Fatalf("ResolveBrandByHost default failed: %v", err)
	}
	if defBrand.BrandName != "RelayMux" || defBrand.HideAttribution {
		t.Fatalf("unexpected default brand: %+v", defBrand)
	}

	// Upsert custom tenant host with commercial white-label license.
	custom := domain.BrandConfig{
		Host:              "Kestrel.Example.Test:443",
		BrandName:         "Kestrel AI",
		Subtitle:          "Enterprise API Fabric",
		Description:       "Dedicated inference gateway for engineering teams.",
		AccentDark:        "#3B82A6",
		AccentLight:       "#1F5A7A",
		DefaultTheme:      domain.ThemeLight,
		APIBaseURL:        "https://api.kestrel.example.test/v1/",
		CommercialLicense: true,
	}
	saved, err := st.UpsertBrand(ctx, custom)
	if err != nil {
		t.Fatalf("UpsertBrand failed: %v", err)
	}
	if saved.Host != "kestrel.example.test" || !saved.HideAttribution || saved.APIBaseURL != "https://api.kestrel.example.test/v1" {
		t.Fatalf("unexpected saved brand: %+v", saved)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Reopen from disk to prove durability across restarts.
	reopened, err := Open(ctx, Config{Driver: DriverSQLite, DSN: dbPath})
	if err != nil {
		t.Fatalf("Reopen sqlite failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	resolved, err := reopened.ResolveBrandByHost(ctx, "kestrel.example.test:8443")
	if err != nil {
		t.Fatalf("ResolveBrandByHost custom failed: %v", err)
	}
	if resolved.BrandName != "Kestrel AI" || resolved.AccentDark != "#3B82A6" || resolved.DefaultTheme != domain.ThemeLight || !resolved.HideAttribution {
		t.Fatalf("resolved brand mismatch after reopen: %+v", resolved)
	}
}

func TestValidateConfigAndMigrationParity(t *testing.T) {
	if _, _, err := ValidateConfig(Config{Driver: Driver("mysql"), DSN: "root@tcp(localhost)/db"}); !errors.Is(err, domain.ErrUnsupportedDriver) {
		t.Fatalf("expected ErrUnsupportedDriver, got %v", err)
	}
	if _, _, err := ValidateConfig(Config{Driver: DriverPostgres, DSN: ""}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty postgres DSN, got %v", err)
	}
	if _, _, err := ValidateConfig(Config{Driver: DriverPostgres, DSN: "not a valid dsn ::::///"}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for malformed postgres DSN, got %v", err)
	}

	drv, _, err := ValidateConfig(Config{
		Driver: Driver("postgresql"),
		DSN:    "postgres://relaymux:secret@127.0.0.1:5432/relaymux?sslmode=disable",
	})
	if err != nil || drv != DriverPostgres {
		t.Fatalf("valid postgres DSN rejected: driver=%q err=%v", drv, err)
	}

	sqliteMigs, err := migrations.ForDialect("sqlite")
	if err != nil {
		t.Fatalf("sqlite migrations failed: %v", err)
	}
	pgMigs, err := migrations.ForDialect("postgres")
	if err != nil {
		t.Fatalf("postgres migrations failed: %v", err)
	}
	if len(sqliteMigs) == 0 || len(sqliteMigs) != len(pgMigs) {
		t.Fatalf("migration count mismatch: sqlite=%d postgres=%d", len(sqliteMigs), len(pgMigs))
	}
	for i := range sqliteMigs {
		if sqliteMigs[i].Version != pgMigs[i].Version {
			t.Fatalf("migration version mismatch at %d: sqlite=%q postgres=%q", i, sqliteMigs[i].Version, pgMigs[i].Version)
		}
	}

	pgStore := &Store{driver: DriverPostgres}
	if got := pgStore.rebind("SELECT * FROM brand_configs WHERE host = ? AND accent_dark = ?"); got != "SELECT * FROM brand_configs WHERE host = $1 AND accent_dark = $2" {
		t.Fatalf("rebind postgres = %q", got)
	}
}
