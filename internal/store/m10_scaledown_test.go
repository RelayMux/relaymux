package store

import (
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestScaledownMigrationAndRevision(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseScaledownMigration(t, DriverSQLite, "sqlite", ":memory:") })
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("RELAYMUX_TEST_POSTGRES_DSN not configured")
		}
		exerciseScaledownMigration(t, DriverPostgres, "pgx", dsn)
	})
}

func exerciseScaledownMigration(t *testing.T, driver Driver, sqlDriver, dsn string) {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	st := &Store{db: db, driver: driver, secretKey: deriveSecretKey("scaledown-migration-fixture")}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, st.rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("scaledown_test")
		exec("CREATE SCHEMA " + schema)
		defer exec("DROP SCHEMA " + schema + " CASCADE")
		exec("SET search_path TO " + schema)
	}
	exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
	files, err := migrations.ForDialect(string(driver))
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range files {
		if migration.Version == "0033_modal_scaledown_override.sql" {
			break
		}
		exec(migration.SQL)
		exec("INSERT INTO schema_migrations(version) VALUES(?)", migration.Version)
	}
	actor := domain.Actor{UserID: "scaledown-migration-fixture"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "legacy", Driver: domain.ComputeDriverModal, WorkspaceID: "ws-fixture", EnvironmentName: "stage", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "legacy", Name: "legacy", Version: "1", Driver: conn.Driver, Modality: domain.ModalityVideo,
		ArtifactSHA256: "legacy-pin", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO compute_deployments (id,slug,connection_id,artifact_id,driver,app_name,lifecycle_state,created_at,updated_at)
		VALUES ('old','old',?,?,'modal','legacy-app','deployed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, conn.ID, art.ID)
	exec(`INSERT INTO compute_revisions (id,deployment_id,revision,artifact_id,app_name,created_at)
		VALUES ('rev','old',1,?,'legacy-app',CURRENT_TIMESTAMP)`, art.ID)
	exec(`INSERT INTO compute_revision_plans (deployment_id,series,revision,artifact_id) VALUES ('old','old',1,?)`, art.ID)
	for range 2 {
		if err := st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	old, err := st.GetComputeDeployment(ctx, "old", false)
	if err != nil || old.ScaledownSyncStatus != domain.ScaledownInherited || old.ScaledownWindowOverride != nil ||
		old.ScaledownWindowObserved != nil || old.ScaledownSyncedAt != nil {
		t.Fatalf("upgrade did not retain defaults: %+v, %v", old, err)
	}
	for _, assignment := range []string{
		"scaledown_window_override=1", "scaledown_window_observed=3601", "scaledown_sync_status='invalid'",
	} {
		if _, err := db.ExecContext(ctx, "UPDATE compute_deployments SET "+assignment+" WHERE id='old'"); err == nil {
			t.Errorf("database accepted %s", assignment)
		}
	}
	release, err := st.ClaimDeploymentScaledown(ctx, old.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.ClaimDeploymentScaledown(ctx, old.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("concurrent mutation was accepted: %v", err)
	}
	window, now := 20, time.Now().UTC()
	old.ScaledownWindowOverride, old.ScaledownWindowObserved = &window, &window
	old.ScaledownSyncStatus, old.ScaledownSyncedAt = domain.ScaledownSynced, &now
	saved, err := st.UpdateDeploymentScaledown(ctx, actor, old)
	if err != nil || saved.ScaledownSyncedAt == nil || saved.ScaledownWindowObserved == nil || *saved.ScaledownWindowObserved != 20 {
		t.Fatalf("did not persist readback: %+v, %v", saved, err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	art.ID, art.Version, art.ArtifactSHA256 = "new", "2", "new-pin"
	if _, err := st.UpsertComputeArtifact(ctx, art); err != nil {
		t.Fatal(err)
	}
	revision, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		PreviousDeploymentID: old.ID, Slug: "new", AppName: "new-app",
		ConnectionID: conn.ID, Driver: conn.Driver, ArtifactID: art.ID,
	})
	if err != nil || revision.Series != old.Series || revision.Revision != 2 || revision.ScaledownWindowOverride == nil ||
		*revision.ScaledownWindowOverride != 20 || revision.ScaledownWindowObserved != nil ||
		revision.ScaledownSyncedAt != nil || revision.ScaledownSyncStatus != domain.ScaledownPending {
		t.Fatalf("revision did not inherit desired configuration independently: %+v, %v", revision, err)
	}
	otherConn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "other", Driver: domain.ComputeDriverModal, WorkspaceID: "ws-other", EnvironmentName: "stage", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	crossConn, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		PreviousDeploymentID: revision.ID, Slug: "cross-conn", AppName: "cross-conn-app",
		ConnectionID: otherConn.ID, Driver: otherConn.Driver, ArtifactID: art.ID,
	})
	if err != nil || crossConn.Series != old.Series || crossConn.Revision != 3 || crossConn.ScaledownWindowOverride != nil ||
		crossConn.ScaledownWindowObserved != nil || crossConn.ScaledownSyncedAt != nil ||
		crossConn.ScaledownSyncStatus != domain.ScaledownInherited {
		t.Fatalf("cross-connection revision must not inherit scaledown override: %+v, %v", crossConn, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM admin_audit_logs WHERE target='old' AND action='compute.deployment.scaledown'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected atomic audit entry: %d %v", count, err)
	}
}
