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

func TestModelCapabilitiesMigration0013(t *testing.T) {
	for _, mode := range []string{"fresh", "upgrade"} {
		t.Run("sqlite/"+mode, func(t *testing.T) {
			checkModelCapabilitiesMigration(t, DriverSQLite, filepath.Join(t.TempDir(), "caps.db"), mode == "upgrade")
		})
		t.Run("postgres/"+mode, func(t *testing.T) {
			dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("local PostgreSQL DSN unavailable")
			}
			checkModelCapabilitiesMigration(t, DriverPostgres, dsn, mode == "upgrade")
		})
	}
}

func checkModelCapabilitiesMigration(t *testing.T, driver Driver, dsn string, upgrade bool) {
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
	st := &Store{db: db, driver: driver, secretKey: deriveSecretKey("caps-migration-test")}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, st.rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("caps_test")
		exec("CREATE SCHEMA " + schema)
		defer func() {
			if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
				t.Error(err)
			}
		}()
		exec("SET search_path TO " + schema)
	}
	files, err := migrations.ForDialect(string(driver))
	if err != nil {
		t.Fatal(err)
	}
	if upgrade {
		exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
		for _, m := range files[:12] {
			exec(m.SQL)
			exec("INSERT INTO schema_migrations(version) VALUES(?)", m.Version)
		}
		exec(`INSERT INTO models(id, modality) VALUES('legacy-model', 'audio')`)
	}
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !upgrade {
		exec(`INSERT INTO models(id, modality) VALUES('legacy-model', 'audio')`)
	}

	legacy, err := st.GetModel(ctx, "legacy-model")
	if err != nil {
		t.Fatalf("GetModel legacy: %v", err)
	}
	if legacy.CapabilitiesJSON != "{}" {
		t.Fatalf("legacy capabilities_json = %q, want {}", legacy.CapabilitiesJSON)
	}

	capsJSON := domain.DefaultSheetSage2CapabilitiesJSON()
	saved, err := st.UpsertModel(ctx, domain.Model{
		ID:               "sheetsage2",
		DisplayName:      "SheetSage2",
		Modality:         domain.ModalityAudio,
		AccessMode:       domain.AccessPublic,
		BillingMode:      domain.BillingItems,
		RetailSpecJSON:   `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":5000}]}]}`,
		CapabilitiesJSON: capsJSON,
		Enabled:          true,
	})
	if err != nil {
		t.Fatalf("UpsertModel sheetsage2: %v", err)
	}
	mt, err := domain.ParseMusicTranscriptionCapabilities(saved.CapabilitiesJSON)
	if err != nil || mt == nil || mt.MaxUploadBytes != domain.DefaultTranscriptionMaxUploadBytes || len(mt.OutputFormats) != 8 {
		t.Fatalf("unexpected parsed capabilities: %+v, err=%v", mt, err)
	}

	// Reject malformed capabilities_json.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:               "bad-caps",
		Modality:         domain.ModalityAudio,
		CapabilitiesJSON: `{"music_transcription":{"input_types":["invalid"]}}`,
		Enabled:          true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad capabilities_json, got %v", err)
	}

	if driver == DriverSQLite {
		backup := filepath.Join(t.TempDir(), "backup.db")
		exec("VACUUM INTO ?", backup)
		restored, err := Open(ctx, Config{Driver: DriverSQLite, DSN: backup, SecretKey: "caps-migration-test"})
		if err != nil {
			t.Fatal(err)
		}
		defer restored.Close()
		got, err := restored.GetModel(ctx, "sheetsage2")
		if err != nil || got.CapabilitiesJSON != saved.CapabilitiesJSON {
			t.Fatalf("restored capabilities mismatch: got=%q want=%q err=%v", got.CapabilitiesJSON, saved.CapabilitiesJSON, err)
		}
	}
}
