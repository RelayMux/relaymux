package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestM8Migration0008DualEngineParityAndCryptoAudit(t *testing.T) {
	sqliteMigs, err := migrations.ForDialect("sqlite")
	if err != nil {
		t.Fatalf("sqlite migrations: %v", err)
	}
	pgMigs, err := migrations.ForDialect("postgres")
	if err != nil {
		t.Fatalf("postgres migrations: %v", err)
	}
	if len(sqliteMigs) != len(pgMigs) {
		t.Fatalf("migration count mismatch: sqlite=%d pg=%d", len(sqliteMigs), len(pgMigs))
	}
	var sqlite0008, pg0008 string
	for i := range sqliteMigs {
		if strings.HasPrefix(sqliteMigs[i].Version, "0008_m8_compute") {
			sqlite0008 = sqliteMigs[i].SQL
		}
		if strings.HasPrefix(pgMigs[i].Version, "0008_m8_compute") {
			pg0008 = pgMigs[i].SQL
		}
	}
	if sqlite0008 == "" || pg0008 == "" {
		t.Fatalf("missing 0008_m8_compute migration: sqlite=%v pg=%v", sqlite0008 != "", pg0008 != "")
	}
	for _, token := range []string{
		"drain_state",
		"idx_async_tasks_route_active",
		"compute_connections",
		"compute_artifacts",
		"compute_deployments",
		"compute_revisions",
		"compute_jobs",
		"idempotency_key",
		"needs_reconcile",
	} {
		if !strings.Contains(sqlite0008, token) {
			t.Errorf("sqlite 0008 missing %q", token)
		}
		if !strings.Contains(pg0008, token) {
			t.Errorf("postgres 0008 missing %q", token)
		}
	}

	ctx := context.Background()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "0123456789abcdef0123456789abcdef"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	secretToken := "ak-top-secret-modal-token-999"
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name:           "modal-prod",
		Driver:         domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"` + secretToken + `","token_secret":"as-secret-888"}`,
		EgressMode:     domain.EgressDirect,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("CreateComputeConnection: %v", err)
	}
	if !conn.HasCredentials || conn.CredentialJSON != "" {
		t.Fatalf("expected credentials hidden by default: %+v", conn)
	}

	// Verify ciphertext at rest in SQLite never stores plaintext secret.
	var rawEnc string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT credential_enc FROM compute_connections WHERE id = ?`, conn.ID).Scan(&rawEnc); err != nil {
		t.Fatalf("read raw credential_enc: %v", err)
	}
	if !strings.HasPrefix(rawEnc, encPrefix) || strings.Contains(rawEnc, secretToken) {
		t.Fatalf("credential_enc not properly encrypted at rest: %q", rawEnc)
	}

	// Verify JSON marshaling never emits CredentialJSON.
	marshaled, _ := json.Marshal(conn)
	if strings.Contains(string(marshaled), secretToken) || strings.Contains(string(marshaled), "as-secret-888") {
		t.Fatalf("JSON leaked credentials: %s", string(marshaled))
	}

	// Verify explicit decryption returns exact plaintext.
	withSec, err := st.GetComputeConnection(ctx, conn.ID, true)
	if err != nil || !strings.Contains(withSec.CredentialJSON, secretToken) {
		t.Fatalf("decrypt connection secret failed: err=%v has=%v", err, strings.Contains(withSec.CredentialJSON, secretToken))
	}

	// Verify audit trail recorded creation without leaking secret.
	var auditCount int
	var auditDetail string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(detail_json), '') FROM admin_audit_logs WHERE action = 'compute.connection.create' AND target = ?`, conn.ID).Scan(&auditCount, &auditDetail); err != nil {
		t.Fatalf("query audit log: %v", err)
	}
	if auditCount != 1 || strings.Contains(auditDetail, secretToken) {
		t.Fatalf("unexpected audit state: count=%d detail=%s", auditCount, auditDetail)
	}
}

func TestM8RouteDrainFenceBlocksAdmitAtomically(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	user, err := st.CreateUser(ctx, domain.User{
		Email: "fence@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active", BalanceMicro: 10_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-test", KeyHash: "h1", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{Name: "p1", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://api.example.test", APIKey: "sk-p", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertModel(ctx, domain.Model{ID: "m-audio", DisplayName: "Audio", Modality: domain.ModalityAudio, BillingMode: domain.BillingPerCall, FixedMicro: 1_000_000, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "m-audio", ProviderID: prov.ID, UpstreamModel: "m-audio", PluginID: "p", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	// Begin drain via transactional fence.
	snap, err := st.BeginRouteDrain(ctx, domain.Actor{UserID: "admin"}, route.ID)
	if err != nil {
		t.Fatalf("BeginRouteDrain: %v", err)
	}
	if snap.ActiveTasks != 0 {
		t.Fatalf("expected 0 active tasks, got %d", snap.ActiveTasks)
	}

	// Attempting to admit onto the draining route must fail atomically with ErrRouteDraining and zero balance held.
	_, _, err = st.AdmitAsyncTask(ctx, AdmitTaskRequest{
		Task: domain.AsyncTask{
			UserID: user.ID, APIKeyID: key.ID, ModelID: "m-audio", ProviderID: prov.ID, RouteID: route.ID,
			PluginID: "p", Modality: domain.ModalityAudio, Endpoint: "/v1/audio/music",
			TimeoutAt: time.Now().UTC().Add(5 * time.Minute),
		},
		Hold: HoldRequest{
			RequestID: "req_drain_reject", UserID: user.ID, APIKeyID: key.ID, ModelID: "m-audio",
			HoldMicro: 500_000, ForceWallet: true,
		},
	})
	if !errors.Is(err, domain.ErrRouteDraining) {
		t.Fatalf("expected ErrRouteDraining, got %v", err)
	}
	reloadedUser, _ := st.GetUserByID(ctx, user.ID)
	if reloadedUser.HeldMicro != 0 {
		t.Fatalf("expected 0 held balance after rejected admission, got %d", reloadedUser.HeldMicro)
	}
}

func TestDeleteStoppedComputeDeployment(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "del-conn", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak","token_secret":"as"}`, EgressMode: domain.EgressDirect, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-del-test", Name: "Del Test", Version: "1.0.0", Driver: domain.ComputeDriverModal,
		Modality: domain.ModalityAudio, ProtocolPluginID: "managed-transcription",
		RuntimeSpecJSON: `{}`, ArtifactSHA256: "abc123", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "del-prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://worker.invalid", APIKey: "k", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "del-model", DisplayName: "Del", Modality: domain.ModalityAudio, BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "del-model", ProviderID: prov.ID, UpstreamModel: "del-model", PluginID: "managed-transcription", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "del-dep", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: domain.ComputeDriverModal, AppName: "rm-del-dep",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Non-stopped deployment cannot be deleted.
	if err := st.DeleteComputeDeployment(ctx, actor, dep.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict deleting draft deployment, got %v", err)
	}

	// Transition to published, then stopped while route is still enabled -> blocked.
	dep.LifecycleState = domain.ComputeStatePublished
	dep.PublishedProviderID = &prov.ID
	dep.PublishedModelID = &route.ModelID
	dep.PublishedRouteID = &route.ID
	dep, err = st.UpdateComputeDeployment(ctx, actor, "", dep)
	if err != nil {
		t.Fatal(err)
	}
	dep.LifecycleState = domain.ComputeStateStopped
	dep, err = st.UpdateComputeDeployment(ctx, actor, "", dep)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteComputeDeployment(ctx, actor, dep.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict while route is enabled, got %v", err)
	}

	// Drain route to disabled/drained, then add an unconfirmed job -> blocked.
	if _, err := st.BeginRouteDrain(ctx, actor, route.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteRouteDrain(ctx, actor, route.ID); err != nil {
		t.Fatal(err)
	}
	job, _, err := st.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		DeploymentID: &dep.ID, ConnectionID: conn.ID, Revision: dep.Revision,
		Action: domain.ComputeActionStop, IdempotencyKey: "stop-del-1", Status: domain.ComputeJobQueued,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteComputeDeployment(ctx, actor, dep.ID); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict with queued compute job, got %v", err)
	}
	if err := st.FinishComputeJob(ctx, job.ID, domain.ComputeJobSucceeded, "ap-1", "", "{}", ""); err != nil {
		t.Fatal(err)
	}

	// Now deletion succeeds, cleans up child compute records, preserves route & provider, and audits deletion.
	if err := st.DeleteComputeDeployment(ctx, actor, dep.ID); err != nil {
		t.Fatalf("DeleteComputeDeployment failed: %v", err)
	}
	if _, err := st.GetComputeDeployment(ctx, dep.ID, false); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if _, err := st.GetRoute(ctx, route.ID); err != nil {
		t.Fatalf("historical route should be preserved: %v", err)
	}
	archivedProv, err := st.GetProvider(ctx, prov.ID, false)
	if err != nil {
		t.Fatalf("historical provider should be preserved: %v", err)
	}
	if archivedProv.Enabled || !strings.Contains(archivedProv.Name, "-archived-") {
		t.Fatalf("expected deleted deployment's managed provider to be disabled and archived, got enabled=%v name=%q", archivedProv.Enabled, archivedProv.Name)
	}
	// Recreating a provider with the original name must no longer collide on providers.name UNIQUE.
	if _, err := st.CreateProvider(ctx, domain.Provider{
		Name: prov.Name, ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://worker-new.invalid", APIKey: "k2", Enabled: true,
	}); err != nil {
		t.Fatalf("recreate provider with freed name failed: %v", err)
	}
	var auditCount int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM admin_audit_logs WHERE action = 'compute.deployment.delete' AND target = ?`, dep.ID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("expected 1 delete audit record, count=%d err=%v", auditCount, err)
	}

	// Recreating with the same slug & app_name succeeds cleanly.
	if _, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "del-dep", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: domain.ComputeDriverModal, AppName: "rm-del-dep",
	}); err != nil {
		t.Fatalf("recreate deployment with freed slug/app_name failed: %v", err)
	}
}

func TestSyncBuiltinComputeArtifactUpgradesLegacyDigest(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Seed a legacy DB row mirroring Issue #36 (pre-#22 art-modal-lokarts-cv-onnx-v1 digest)
	// with an existing deployment referencing it via FK.
	const oldSHA = "881f91f97df18ef99e49978f236d107c06772d44c6457334be1da6954c2a3fc4"
	const newSHA = "acc5270f371b4a6d6897b9c1b153744e2546075606135d8f6a94edd0524e813d"
	legacy := domain.ComputeArtifact{
		ID: "art-modal-lokarts-cv-onnx-v1", Name: "Lokarts ONNX CV", Version: "1.0.0",
		Driver: domain.ComputeDriverModal, Modality: domain.ModalityImage, ProtocolPluginID: "managed-image",
		RuntimeSpecJSON: `{"gpu":"L4","artifact_file":"lokarts_cv_onnx.py"}`, ArtifactSHA256: oldSHA, Enabled: true,
	}
	if _, err := st.UpsertComputeArtifact(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: "admin"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "m-conn", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak","token_secret":"as"}`, EgressMode: domain.EgressDirect, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "lokarts-cv-onnx", ConnectionID: conn.ID, ArtifactID: legacy.ID, Driver: domain.ComputeDriverModal, AppName: "rm-lokarts-cv-onnx",
	})
	if err != nil {
		t.Fatal(err)
	}

	// UpsertComputeArtifact must still preserve strict immutability.
	updated := legacy
	updated.ArtifactSHA256 = newSHA
	if _, err := st.UpsertComputeArtifact(ctx, updated); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected UpsertComputeArtifact conflict on changed sha, got %v", err)
	}

	// SyncBuiltinComputeArtifact refuses non-builtin IDs.
	if _, _, err := st.SyncBuiltinComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "build-portable-1", Name: "Build", Version: "1.0.0",
		Driver: domain.ComputeDriverModal, Modality: domain.ModalityImage, ArtifactSHA256: newSHA, Enabled: true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for non-builtin artifact, got %v", err)
	}

	// SyncBuiltinComputeArtifact atomically upgrades the stale builtin row, preserves FK deployment, and audits the change.
	saved, synced, err := st.SyncBuiltinComputeArtifact(ctx, updated)
	if err != nil || !synced || saved.ArtifactSHA256 != newSHA {
		t.Fatalf("SyncBuiltinComputeArtifact failed: synced=%v sha=%s err=%v", synced, saved.ArtifactSHA256, err)
	}
	if _, err := st.GetComputeDeployment(ctx, dep.ID, false); err != nil {
		t.Fatalf("existing deployment lost after artifact sync: %v", err)
	}
	var auditDetail string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT detail_json FROM admin_audit_logs WHERE action = 'compute.artifact.sync' AND target = ?`, legacy.ID).Scan(&auditDetail); err != nil {
		t.Fatalf("missing sync audit record: %v", err)
	}
	if !strings.Contains(auditDetail, oldSHA) || !strings.Contains(auditDetail, newSHA) {
		t.Fatalf("audit detail missing old/new sha: %s", auditDetail)
	}

	// Second call is an idempotent no-op.
	if _, synced2, err := st.SyncBuiltinComputeArtifact(ctx, updated); err != nil || synced2 {
		t.Fatalf("expected idempotent no-op on second sync, synced=%v err=%v", synced2, err)
	}
}
