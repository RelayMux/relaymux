package api

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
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

func TestModalOnboardingAPI(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-modal-onboarding-secret-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir, err := os.MkdirTemp("", "rmob-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "task.sock")
	driver := compute.NewModalDriver(compute.ModalDriverConfig{SocketPath: socket})
	server, err := NewServer(st, nil, "0.3.1", nil, WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(driver)))
	if err != nil {
		t.Fatal(err)
	}
	const password = "fixture-Password-123!"
	admin, err := server.AuthService().CreateUser(ctx, "modal-admin@example.test", password, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := server.AuthService().Login(ctx, admin.Email, password, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	const root = "/api/v1/admin/compute"
	call := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, root+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		if strings.Contains(res.Body.String(), "fixture-token-secret") || strings.Contains(res.Body.String(), "fixture-token-id") {
			t.Fatal("the Admin response exposed credentials")
		}
		return res.Body.String()
	}
	call("GET", "/modal/readiness", "", 503)
	var healthy, verifyOK atomic.Bool
	launcher := startOnboardingSocket(t, socket, func(req map[string]any) map[string]any {
		switch req["action"] {
		case "health":
			hash := "old runner"
			if healthy.Load() {
				hash = compute.EmbeddedModalRunnerSHA256()
			}
			return map[string]any{"ok": true, "status": "ready", "launcher_version": "v0.3.1", "protocol_version": 1, "runner_sha256": hash}
		case "discover_target":
			return map[string]any{"ok": true, "workspace_id": "ta-fixture", "workspace_name": "Fixture", "environments": []string{"used", "production"}}
		case "list_secrets":
			if req["workspace_id"] == "ta-fixture" && req["environment_name"] == "production" {
				return map[string]any{"ok": true, "secret_names": []string{"registry-prod"}}
			}
			return map[string]any{"error_category": "environment", "error": "wrong workspace or environment"}
		case "verify_connection":
			if verifyOK.Load() {
				return map[string]any{"ok": true}
			}
			return map[string]any{"error_category": "environment", "error": "environment unavailable"}
		default:
			return map[string]any{"error": "unexpected action"}
		}
	})
	defer launcher()
	call("GET", "/modal/readiness", "", 503)
	healthy.Store(true)
	call("GET", "/modal/readiness", "", 200)

	const connectionJSON = `{"name":"Existing connection","driver":"modal","egress_mode":"direct",
		"workspace_id":"ta-fixture","environment_name":"used",
		"credential_json":"{\"token_id\":\"fixture-token-id\",\"token_secret\":\"fixture-token-secret\"}"}`
	var conn domain.ComputeConnection
	if err := json.Unmarshal([]byte(call("POST", "/connections", connectionJSON, 201)), &conn); err != nil {
		t.Fatal(err)
	}
	conflict := call("POST", "/connections", strings.Replace(connectionJSON, "Existing connection", "Duplicate", 1), 409)
	if !strings.Contains(conflict, conn.Name) {
		t.Fatal("save conflict did not name existing connection")
	}
	const payload = `{"token_id":"fixture-token-id","token_secret":"fixture-token-secret","egress_mode":"direct"`
	var discovered compute.ConnectionTargetDiscovery
	if err := json.Unmarshal([]byte(call("POST", "/modal/discover", payload+"}", 200)), &discovered); err != nil {
		t.Fatal(err)
	}
	if discovered.WorkspaceName != "Fixture" || len(discovered.Environments) != 2 ||
		discovered.Environments[0].BoundConnectionID != conn.ID || discovered.Environments[0].BoundConnectionName != conn.Name ||
		discovered.Environments[1].BoundConnectionID != "" {
		t.Fatalf("incorrect workspace bindings: %+v", discovered)
	}
	secrets := call("POST", "/modal/secrets", payload+`,"workspace_id":"ta-fixture","environment_name":"production"}`, 200)
	if strings.TrimSpace(secrets) != `{"secret_names":["registry-prod"]}` {
		t.Fatalf("unexpected Secret inventory response: %s", secrets)
	}
	verifyPath := "/connections/" + conn.ID + "/verify"
	for range 2 {
		body := call("POST", verifyPath, `{"idempotency_key":"first"}`, 502)
		if !strings.Contains(body, `"error_category":"target_environment"`) {
			t.Fatalf("verification did not return categorized error: %s", body)
		}
	}
	verifyOK.Store(true)
	call("POST", verifyPath, `{}`, 200)
	rows, err := st.ListComputeConnections(ctx)
	if err != nil || len(rows) != 1 || rows[0].ID != conn.ID || rows[0].Status != "verified" {
		t.Fatalf("verification retry did not update the original connection: %+v, %v", rows, err)
	}
}

func startOnboardingSocket(t *testing.T, path string, reply func(map[string]any) map[string]any) func() {
	t.Helper()
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				var length uint32
				if binary.Read(conn, binary.BigEndian, &length) != nil || length > 1<<20 {
					return
				}
				var req map[string]any
				if json.NewDecoder(io.LimitReader(conn, int64(length))).Decode(&req) != nil {
					return
				}
				body, _ := json.Marshal(reply(req))
				_ = binary.Write(conn, binary.BigEndian, uint32(len(body)))
				_, _ = conn.Write(body)
			}()
		}
	}()
	return func() {
		_ = listener.Close()
		<-done
	}
}
