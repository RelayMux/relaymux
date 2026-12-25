package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestM9Migrations(t *testing.T) {
	for _, path := range []string{"fresh", "upgrade"} {
		t.Run("sqlite/"+path, func(t *testing.T) {
			dsn := ":memory:"
			if path == "upgrade" {
				dsn = filepath.Join(t.TempDir(), "m8.db")
			}
			exerciseM9Schema(t, DriverSQLite, dsn, path == "upgrade")
		})
		if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
			t.Run("postgres/"+path, func(t *testing.T) { exerciseM9Schema(t, DriverPostgres, dsn, path == "upgrade") })
		}
	}
}

func exerciseM9Schema(t *testing.T, driver Driver, dsn string, upgrade bool) {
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
	defer db.Close()
	st := &Store{db: db, driver: driver, secretKey: deriveSecretKey("m9-test")}
	exec := func(q string, args ...any) {
		t.Helper()
		if len(args) > 0 {
			q = st.rebind(q)
		}
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if driver == DriverPostgres {
		schema := newID("m9_test")
		exec("CREATE SCHEMA " + schema)
		defer func() {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := db.ExecContext(c, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
				t.Error(err)
			}
		}()
		exec("SET search_path TO " + schema)
	} else {
		exec("PRAGMA foreign_keys=ON")
	}
	if upgrade {
		files, err := migrations.ForDialect(string(driver))
		if err != nil {
			t.Fatal(err)
		}
		exec("CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)")
		for _, m := range files[:8] {
			exec(m.SQL)
			exec("INSERT INTO schema_migrations(version) VALUES(?)", m.Version)
		}
		cipher, err := st.encryptSecret("fixture")
		if err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO compute_connections(id,name,driver,credential_enc,created_at,updated_at) VALUES('conn','old','modal',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, cipher)
		exec(`INSERT INTO compute_artifacts(id,name,version,driver,modality,runtime_spec_json,artifact_sha256,created_at,updated_at) VALUES('art','same','1','modal','image','{"gpu":"L4"}','original',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
		exec(`INSERT INTO providers(id,name,base_url,protocol_type,api_key_enc) VALUES('p','p','https://old.invalid','openai',?)`, cipher)
		exec(`INSERT INTO models(id,modality) VALUES ('m','image')`)
		exec(`INSERT INTO model_routes(id,model_id,provider_id,upstream_model) VALUES ('r','m','p','old')`)
		exec(`INSERT INTO compute_deployments(id,slug,connection_id,artifact_id,driver,app_name,remote_app_id,inference_secret_enc,lifecycle_state,published_route_id,published_provider_id,published_model_id,created_at,updated_at) VALUES('d','old','conn','art','modal','app','remote',?,'published','r','p','m',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, cipher)
		exec(`INSERT INTO compute_revisions(id,deployment_id,revision,artifact_id,app_name,provider_id,route_id,created_at) VALUES('rev','d',1,'art','app','p','r',CURRENT_TIMESTAMP)`)
		exec(`INSERT INTO compute_jobs(id,deployment_id,connection_id,revision,action,idempotency_key,status,created_at,updated_at) VALUES('j','d','conn',1,'deploy','original','succeeded',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
		exec(`INSERT INTO users(id,email,password_hash) VALUES('u','old@example.invalid','fixture')`)
		exec(`INSERT INTO api_keys(id,user_id,key_prefix,key_hash) VALUES('k','u','fixture','fixture')`)
		exec(`INSERT INTO holds(request_id,user_id,api_key_id,model_id,hold_micro) VALUES('q','u','k','m',0)`)
		exec(`INSERT INTO async_tasks(id,request_id,user_id,api_key_id,model_id,provider_id,route_id,plugin_id,modality,status,timeout_at,created_at,updated_at) VALUES('task','q','u','k','m','p','r','fixture','image','in_progress',?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, st.nowParam(time.Now().Add(time.Hour)))
		if driver == DriverSQLite {
			backup := filepath.Join(t.TempDir(), "before.db")
			exec("VACUUM INTO ?", backup)
			t.Cleanup(func() {
				restored, err := sql.Open("sqlite", backup)
				if err != nil {
					t.Fatal(err)
				}
				defer restored.Close()
				var n int
				if err = restored.QueryRow(`SELECT COUNT(*) FROM compute_deployments WHERE remote_app_id='remote' AND (SELECT COUNT(*) FROM schema_migrations)=8`).Scan(&n); err != nil || n != 1 {
					t.Fatal("backup", n, err)
				}
			})
		}
	}
	for range 2 {
		if err = st.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if upgrade {
		d, err := st.GetComputeDeployment(ctx, "d", true)
		if err != nil || d.InferenceSecret != "fixture" || d.Series != "d" || d.RemoteAppID != "remote" || d.PublishedRouteID == nil || *d.PublishedRouteID != "r" {
			t.Fatal("lost old deployment", err)
		}
		c, err := st.GetComputeConnection(ctx, "conn", true)
		if err != nil || c.CredentialJSON != "fixture" {
			t.Fatal("lost old connection", err)
		}
		j, err := st.GetComputeJobByIdempotencyKey(ctx, "original")
		if err != nil || j.Status != domain.ComputeJobSucceeded {
			t.Fatal("lost job", err)
		}
		art, err := st.GetComputeArtifact(ctx, "art")
		if err != nil || art.ArtifactSHA256 != "original" || art.RuntimeSpecJSON != `{"gpu":"L4"}` {
			t.Fatal("lost artifact", err)
		}
		art.ArtifactSHA256 = "different"
		if _, err = st.UpsertComputeArtifact(ctx, art); err == nil {
			t.Fatal("silently replaced release")
		}
		if driver == DriverSQLite {
			var n int
			if err = db.QueryRow("SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&n); err != nil || n != 0 {
				t.Fatal(n, err)
			}
		}
	}
	a := domain.Actor{UserID: "test"}
	c, err := st.CreateComputeConnection(ctx, a, domain.ComputeConnection{Name: "new", Driver: "runpod", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{ID: "new", Name: "same", Version: "1", Driver: c.Driver, Modality: domain.ModalityImage, ArtifactSHA256: "new-sha", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.CreateComputeDeployment(ctx, a, domain.ComputeDeployment{Slug: "new", ConnectionID: c.ID, ArtifactID: art.ID, Driver: c.Driver, AppName: "new"})
	if err != nil || d.Series != d.ID {
		t.Fatal(err)
	}
	job, created, err := st.CreateOrGetComputeJob(ctx, domain.ComputeJob{DeploymentID: &d.ID, ConnectionID: c.ID, Revision: d.Revision, Action: domain.ComputeActionDeploy, IdempotencyKey: "new-job"})
	if err != nil || !created {
		t.Fatal(err)
	}
	if err = st.ClaimMutation(ctx, job, d, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = st.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, "test", "", "{}", ""); err != nil {
		t.Fatal(err)
	}
	d.RemoteAppID = "test"
	d.LifecycleState = domain.ComputeStateHealthy
	d.HealthStatus = "healthy"
	d, err = st.UpdateComputeDeployment(ctx, a, "test", d)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO compute_blueprints(name,version,digest,definition) VALUES('fixture','1','bp','{}')`)
	exec(`INSERT INTO compute_runtimes(digest,definition) VALUES('rt','{}')`)
	exec(`INSERT INTO compute_builds(artifact_id,blueprint_digest,runtime_digest,build_digest,target_json) VALUES('new','bp','rt','build','{}')`)
	d, err = st.GetComputeDeployment(ctx, d.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	trial, _, err := st.CreateOrGetComputeJob(ctx, domain.ComputeJob{DeploymentID: &d.ID, ConnectionID: c.ID, Revision: d.Revision, Action: domain.ComputeActionHealthCheck, IdempotencyKey: "trial-test"})
	if err != nil {
		t.Fatal(err)
	}
	e := Execution{Request: "test", Deployment: d.ID, Revision: d.Revision, Artifact: "new", Owner: trial.ID, Digest: "payload", Deadline: time.Now().Unix() + 1500}
	if err = st.ClaimTrial(ctx, a, trial, d, e); err != nil {
		t.Fatal(err)
	}
	if err = st.ClaimTrial(ctx, a, trial, d, e); err == nil {
		t.Fatal("duplicate claim")
	}
	if err = st.MarkComputeJobNeedsReconcile(ctx, trial.ID, "", "", "lost ack"); err != nil {
		t.Fatal(err)
	}
	if err = st.RecordExecution(ctx, e, "running", "execution", e.Deadline-300); err != nil {
		t.Fatal(err)
	}
	if items, err := st.PendingExecutions(ctx, d.ID); err != nil || len(items) != 1 || !items[0].Trial || items[0].Handle != "execution" {
		t.Fatal(items, err)
	}
	if err = st.RecordExecution(ctx, e, "completed", "", e.Deadline-200); err != nil {
		t.Fatal(err)
	}
	if err = st.RecordExecution(ctx, e, "unknown", "", e.Deadline-100); err != nil {
		t.Fatal(err)
	}
	if item, err := st.Execution(ctx, e.Request); err != nil || item.Phase != "completed" || item.Heartbeat != e.Deadline-200 {
		t.Fatal(item, err)
	}
	if err = st.FinishComputeJob(ctx, trial.ID, domain.ComputeJobSucceeded, "test", "", "{}", ""); err != nil {
		t.Fatal(err)
	}
	if items, err := st.PendingExecutions(ctx, d.ID); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if items, err := st.DueExecutions(ctx, time.Now().Add(26*time.Hour)); err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	model, err := st.UpsertModel(ctx, domain.Model{ID: "publish", Modality: domain.ModalityImage, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "publish", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.invalid", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.PublishRevision(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "fixture", PluginID: "fixture", Enabled: true}, a, RevisionBinding{Deployment: d, RetailRevision: model.RetailRevision})
	if err != nil || !route.Enabled {
		t.Fatal("revision publication", err)
	}
	if !upgrade {
		return
	}
	if ok, err := st.PinRouteCall(ctx, "live", "r", time.Now().Add(-time.Second)); err != nil || !ok {
		t.Fatal(err)
	}
	if n, err := st.CountActiveRouteTasks(ctx, "r"); err != nil || n != 1 {
		t.Fatalf("expired call counted: %d %v", n, err)
	}
	if err := st.RenewRouteCall(ctx, "live", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	snap, err := st.BeginRouteDrain(ctx, a, "r")
	if err != nil || snap.ActiveTasks != 2 {
		t.Fatal(snap, err)
	}
	if err = st.CompleteRouteDrain(ctx, a, "r"); err == nil {
		t.Fatal("active task drained")
	}
	if err = st.UnpinRouteCall(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if err = st.RenewRouteCall(ctx, "live", time.Now().Add(time.Hour)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("renewing a removed call returned %v", err)
	}
	if n, err := st.CountActiveRouteTasks(ctx, "r"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
