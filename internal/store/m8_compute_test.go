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
