package store

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestProviderOutboundMigrations(t *testing.T) {
	for _, upgrade := range []bool{false, true} {
		mode := "fresh"
		if upgrade {
			mode = "upgrade"
		}
		t.Run("sqlite/"+mode, func(t *testing.T) {
			checkProviderOutboundMigration(t, DriverSQLite, filepath.Join(t.TempDir(), "profile.db"), upgrade)
		})
		t.Run("postgres/"+mode, func(t *testing.T) {
			dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Skip("local PostgreSQL DSN unavailable")
			}
			checkProviderOutboundMigration(t, DriverPostgres, dsn, upgrade)
		})
	}
}

func checkProviderOutboundMigration(t *testing.T, driver Driver, dsn string, upgrade bool) {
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
	st := &Store{db: db, driver: driver, secretKey: deriveSecretKey("outbound-test")}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, st.rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("outbound_test")
		exec("CREATE SCHEMA " + schema)
		defer func() {
			if _, err := db.Exec("DROP SCHEMA " + schema + " CASCADE"); err != nil {
				t.Error(err)
			}
		}()
		exec("SET search_path TO " + schema)
	} else {
		exec("PRAGMA foreign_keys=ON")
	}

	const legacy = "legacy"
	if upgrade {
		files, err := migrations.ForDialect(string(driver))
		if err != nil {
			t.Fatal(err)
		}
		exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
		for _, m := range files[:len(files)-1] {
			exec(m.SQL)
			exec("INSERT INTO schema_migrations(version) VALUES(?)", m.Version)
		}
		key, err := st.encryptSecret("legacy-fixture")
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO providers(id,name,base_url,protocol_type,api_key_enc) VALUES(?,?,'https://old.invalid/v1','openai_chat',?)", legacy, legacy, key)
		exec("INSERT INTO models(id,modality) VALUES('existing','embedding')")
		exec("INSERT INTO model_routes(id,model_id,provider_id,upstream_model) VALUES('existing-route','existing',?,'existing-upstream')", legacy)
		if driver == DriverSQLite {
			backup := filepath.Join(t.TempDir(), "before-0011.db")
			exec("VACUUM INTO ?", backup)
			assertSQLiteProviderBackup(t, backup, legacy, 10, st.secretKey)
		}
	}
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if upgrade {
		p, err := st.GetProvider(ctx, legacy, true)
		if err != nil || p.APIKey != "legacy-fixture" || p.HasAuthConfig || p.OutboundProfile.PathMode != "" {
			t.Fatal("legacy provider changed", err)
		}
		routes, err := st.ListRoutesForModel(ctx, "existing", true)
		if err != nil || len(routes) != 1 || routes[0].Provider.ID != legacy {
			t.Fatal("legacy route changed", err)
		}
	}
	const secret = `{"token":"t1-encrypted-fixture"}`
	p, err := st.CreateProvider(ctx, domain.Provider{
		Name: "Profile", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://provider.invalid",
		OutboundProfile: domain.OutboundProfile{PathMode: domain.PathPrefix, VersionPrefix: "/api/v3"},
		AuthConfigJSON:  secret,
	})
	if err != nil || p.AuthConfigJSON != "" || !p.HasAuthConfig {
		t.Fatal("create provider did not return redacted config", err)
	}
	var cipher string
	if err := db.QueryRowContext(ctx, st.rebind("SELECT auth_config_enc FROM providers WHERE id=?"), p.ID).Scan(&cipher); err != nil ||
		cipher == "" || strings.Contains(cipher, "t1-encrypted-fixture") {
		t.Fatal("auth config was not encrypted", err)
	}
	p.Name = "Renamed"
	if p, err = st.UpdateProvider(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	checkCipher := func() {
		t.Helper()
		var saved string
		if err := db.QueryRowContext(ctx, st.rebind("SELECT auth_config_enc FROM providers WHERE id=?"), p.ID).Scan(&saved); err != nil || saved != cipher {
			t.Fatal("omitted auth_config changed ciphertext", err)
		}
	}
	checkCipher()
	model, err := st.UpsertModel(ctx, domain.Model{ID: "profile-model", Modality: domain.ModalityEmbedding, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: p.ID, UpstreamModel: "internal", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		routes, err := st.ListRoutesForModel(ctx, model.ID, include)
		if err != nil || len(routes) != 1 {
			t.Fatal("failed to read route provider", err)
		}
		got := routes[0].Provider
		body, err := json.Marshal(got)
		if err != nil || strings.Contains(string(body), "t1-encrypted-fixture") || !got.HasAuthConfig ||
			(got.AuthConfigJSON == secret) != include || got.OutboundProfile.VersionPrefix != "/api/v3" {
			t.Fatal("incorrect profile or secret exposure")
		}
	}
	if driver == DriverSQLite {
		backup := filepath.Join(t.TempDir(), "after-0011.db")
		exec("VACUUM INTO ?", backup)
		restored := assertSQLiteProviderBackup(t, backup, p.ID, 11, st.secretKey)
		if restored.AuthConfigJSON != secret || restored.OutboundProfile.VersionPrefix != "/api/v3" {
			t.Fatal("restored profile or secret changed")
		}
	}
	p.AuthConfigJSON = "null"
	if p, err = st.UpdateProvider(ctx, p, true); err != nil || p.HasAuthConfig {
		t.Fatal("explicit clear did not remove auth config", err)
	}
}

func assertSQLiteProviderBackup(t *testing.T, path, id string, version int, key [32]byte) domain.Provider {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations").Scan(&count); err != nil || count != version {
		t.Fatal("backup schema version", count, err)
	}
	if version == 10 {
		var n int
		err := db.QueryRow("SELECT COUNT(*) FROM providers JOIN model_routes ON providers.id=model_routes.provider_id WHERE providers.id=?", id).Scan(&n)
		if err != nil || n != 1 {
			t.Fatal("pre-upgrade provider/route not restored", err)
		}
	}
	st := &Store{db: db, driver: DriverSQLite, secretKey: key}
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	p, err := st.GetProvider(t.Context(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
