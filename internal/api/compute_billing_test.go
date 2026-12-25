package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminComputeBillingSharedAccount(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "fixture-compute-billing-secret-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir, err := os.MkdirTemp("", "rmbill-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "test.sock")
	driver := compute.NewModalDriver(compute.ModalDriverConfig{SocketPath: socket})
	server, err := NewServer(st, nil, "0.3.1", nil, WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(driver)))
	if err != nil {
		t.Fatal(err)
	}
	const password = "fixture-Billing-123!"
	admin, err := server.AuthService().CreateUser(ctx, "billing-fixture@example.test", password, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := server.AuthService().Login(ctx, admin.Email, password, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	var fail atomic.Bool
	const period = "2025-01"
	listener := startOnboardingSocket(t, socket, func(req map[string]any) map[string]any {
		if req["action"] != "billing_sync" || req["workspace_id"] != "ta-fixture" || req["environment_name"] != "stage" ||
			req["period"] != period || req["modal_token_secret"] != "fixture-billing-secret" || req["egress_mode"] != "direct" {
			t.Error("unexpected billing request")
		}
		if fail.Load() {
			return map[string]any{"ok": false, "error_category": "billing_timeout", "error": "fixture-billing-secret"}
		}
		return map[string]any{"ok": true, "billing": map[string]any{
			"billing_account_id": "ta-fixture", "period": period, "detail_status": "no_permission",
			"summary": map[string]any{
				"currency": "USD", "amount_basis": "adjusted", "metered_micro": "0", "adjusted_micro": "0", "adjustments_micro": "0",
			},
		}}
	})
	defer listener()

	var conns []domain.ComputeConnection
	for _, environment := range []string{"stage", "prod"} {
		conn, err := st.CreateComputeConnection(ctx, domain.Actor{UserID: admin.ID}, domain.ComputeConnection{
			Name: environment, WorkspaceID: "ta-fixture", EnvironmentName: environment, Driver: domain.ComputeDriverModal,
			Enabled: true, CredentialJSON: `{"token_id":"fixture-id","token_secret":"fixture-billing-secret"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
	}
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/compute"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != status || strings.Contains(rec.Body.String(), "fixture-billing-secret") {
			t.Fatalf("%s %s = %d (expected %d), or exposed credentials", method, path, rec.Code, status)
		}
		return rec.Body.Bytes()
	}
	path := "/connections/" + conns[0].ID + "/billing"
	query := "?period=" + period
	read := func(raw []byte) domain.ComputeBillingPeriodSnapshot {
		t.Helper()
		var response struct {
			Snapshot domain.ComputeBillingPeriodSnapshot
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		return response.Snapshot
	}
	if pending := read(call("GET", path+query, "", 200)); pending.SyncState != "pending" || pending.Summary != nil {
		t.Fatalf("not pending: %+v", pending)
	}
	const request = `{"period":"2025-01"}`
	synced := read(call("POST", path+"/sync", request, 200))
	if synced.SyncState != "synced" || synced.DetailStatus != "no_permission" || synced.LastSyncedAt == nil ||
		synced.Summary == nil || synced.Summary.AdjustedMicro != 0 {
		t.Fatalf("confirmed zero or permissions lost: %+v", synced)
	}
	var view compute.ComputeBillingOverview
	raw := call("GET", "/billing"+query, "", 200)
	if err := json.Unmarshal(raw, &view); err != nil || len(view.Accounts) != 1 ||
		len(view.Connections) != 2 || view.Connections[conns[1].ID].DetailStatus != "no_permission" {
		t.Fatalf("did not de-duplicate the shared workspace: %s, %v", raw, err)
	}
	fail.Store(true)
	failed := read(call("POST", path+"/sync", request, 502))
	if failed.SyncState != "failed" || failed.Summary == nil || failed.LastSyncedAt == nil ||
		!failed.LastSyncedAt.Equal(*synced.LastSyncedAt) || failed.Summary.AdjustedMicro != 0 ||
		failed.DetailStatus != "no_permission" || failed.LastAttemptAt == nil || failed.LastError == "" {
		t.Fatalf("failure did not retain the last successful data: %+v", failed)
	}
	call("GET", "/billing?period=2025-13", "", 400)
}
