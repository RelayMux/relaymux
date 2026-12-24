package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestM17UpgradeAndFresh(t *testing.T) {
	for _, driver := range []Driver{DriverSQLite, DriverPostgres} {
		var dbName, dsn = "sqlite", ":memory:"
		if driver == DriverPostgres {
			dbName, dsn = "pgx", os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
			if dsn == "" {
				t.Run("postgres", func(t *testing.T) { t.Skip("local PostgreSQL DSN unavailable") })
				continue
			}
		}

		for _, name := range []string{"fresh", "upgrade"} {
			t.Run(string(driver)+"/"+name, func(t *testing.T) {
				db, err := sql.Open(dbName, dsn)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				db.SetMaxOpenConns(1)
				st := &Store{db: db, driver: driver}
				exec := func(q string, args ...any) {
					t.Helper()
					if _, err := db.Exec(q, args...); err != nil {
						t.Fatal(err)
					}
				}
				if driver == DriverPostgres {
					schema := newID("session_test")
					exec("CREATE SCHEMA " + schema)
					defer exec("DROP SCHEMA " + schema + " CASCADE")
					exec("SET search_path TO " + schema)
				}
				if name == "upgrade" {
					files, err := migrations.ForDialect(string(driver))
					if err != nil || len(files) < 15 {
						t.Fatal("missing migration", err)
					}
					exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
					for _, m := range files[:14] {
						exec(m.SQL)
						exec(st.rebind("INSERT INTO schema_migrations(version) VALUES(?)"), m.Version)
					}
					exec("INSERT INTO usage_records(request_id,user_id,api_key_id,model_id,input_tokens) VALUES('old','u','k','m',37)")
				}
				for range 2 {
					if err := st.Migrate(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if name == "upgrade" {
					row, _, err := st.GetUsageByRequestID(t.Context(), "old")
					if err != nil || row.InputTokens != 37 || row.SessionSource != "" {
						t.Fatal("lost legacy usage", err)
					}
				}
				if _, err := db.Exec("INSERT INTO usage_records(request_id,user_id,api_key_id,model_id,session_source) VALUES('bad','u','k','m','private')"); err == nil || !strings.Contains(strings.ToUpper(err.Error()), "CHECK") {
					t.Fatal("invalid source accepted", err)
				}
			})
		}
	}
}

func TestM17SourceRollup(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		ctx := t.Context()
		for _, r := range []struct {
			id, source         string
			input, read, write int64
		}{
			{"one", "explicit", 60, 20, 20}, {"two", "explicit", 0, 100, 0}, {"three", "fingerprint", 0, 0, 0}, {"four", "random", 5, 2, 0}, {"five", "", 1, 0, 0},
		} {
			m6TestUsage(t, st, domain.UsageRecord{RequestID: r.id, ModelID: "session", UserID: "u", StatusCode: 200, InputTokens: r.input, CachedInputTokens: r.read, CacheWriteTokens: r.write, CreatedAt: time.Now()})
			if _, err := st.db.ExecContext(ctx, st.rebind("UPDATE usage_records SET session_source=? WHERE request_id=?"), r.source, r.id); err != nil {
				t.Fatal(err)
			}
		}
		f := domain.UsageFilter{ModelID: "session", Limit: 1}
		rows, summary, total, err := st.ListAdminUsage(ctx, f)
		if err != nil || len(rows) != 1 || total != 5 || len(summary.BySessionSource) != 4 {
			t.Fatal("pagination changed summary", err, summary)
		}
		for _, v := range summary.BySessionSource {
			if v.CacheHitBPS != map[string]int64{"explicit": 6000, "fingerprint": 0, "random": 2857, "": 0}[v.SessionSource] {
				t.Error("wrong cache hit ratio", v)
			}
		}
		source := "explicit"
		f.SessionSource = &source
		rows, summary, total, err = st.ListAdminUsage(ctx, f)
		if err != nil || len(rows) != 1 || rows[0].SessionSource != "explicit" || total != 2 || len(summary.BySessionSource) != 1 || summary.BySessionSource[0].CachedInputTokens != 120 || summary.InputTokens != 60 {
			t.Fatal("filter", summary, err)
		}
		source = ""
		_, _, total, err = st.ListAdminUsage(ctx, f)
		if err != nil || total != 1 {
			t.Fatal("empty source filter", err)
		}
		source = "untrusted"
		if _, _, _, err = st.ListAdminUsage(ctx, f); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("invalid filter accepted")
		}
	})
}

func TestM17SessionDTOFirewall(t *testing.T) {
	rec := domain.UsageRecord{SessionSource: "explicit"}
	raw, err := json.Marshal(rec)
	if err != nil || strings.Contains(string(raw), "session_source") {
		t.Fatal("internal field exposed")
	}
	var old pendingUsage
	if err := json.Unmarshal([]byte(`{"record":{"request_id":"old"},"release":true}`), &old); err != nil || old.SessionSource != "" {
		t.Fatal("legacy pending usage broken")
	}
}
