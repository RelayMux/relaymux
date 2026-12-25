package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminComputeScaledownLifecycleAndIsolation(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "fixture-scaledown-secret-key-012345"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	dir, err := os.MkdirTemp("", "rmscale-")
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
	const password = "fixture-Scaledown-123!"
	admin, err := server.AuthService().CreateUser(ctx, "scaledown-admin@example.test", password, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := server.AuthService().Login(ctx, admin.Email, password, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID}

	var lite, highspeed domain.ComputeArtifact
	for _, art := range compute.BuiltinArtifacts() {
		switch art.ID {
		case "art-modal-minimax-h3-lite-v1":
			lite, err = st.UpsertComputeArtifact(ctx, art)
		case "art-modal-minimax-h3-highspeed-v1":
			highspeed, err = st.UpsertComputeArtifact(ctx, art)
		default:
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	type targetInfo struct {
		conn domain.ComputeConnection
		app  string
	}
	var deps []domain.ComputeDeployment
	targets := map[string]targetInfo{}
	for i, spec := range []struct{ ws, env, ns, app string }{
		{"ta-a", "stage", "nsa", "nsa-demo"},
		{"ta-a", "prod", "nsp", "nsp-other"},
		{"ta-b", "stage", "nsb", "nsa-demo"},
	} {
		conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
			Name: spec.ns, Driver: domain.ComputeDriverModal, Enabled: true, EgressMode: domain.EgressDirect,
			WorkspaceID: spec.ws, EnvironmentName: spec.env, NamespacePrefix: spec.ns,
			CredentialJSON: `{"token_id":"` + spec.ws + `","token_secret":"fixture-secret-` + spec.ws + `"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
			Slug: spec.ns + "-" + strconv.Itoa(i), AppName: spec.app, RemoteAppID: "ap-" + spec.ns,
			ArtifactID: lite.ID, ConnectionID: conn.ID, Driver: conn.Driver,
			LifecycleState: domain.ComputeStateDeployed,
		})
		if err != nil {
			t.Fatal(err)
		}
		deps = append(deps, dep)
		targets[dep.ID] = targetInfo{conn: conn, app: spec.app}
	}
	a1, a2, b1 := deps[0], deps[1], deps[2]

	var mu sync.Mutex
	windows := map[string]int{a1.ID: 60, a2.ID: 66, b1.ID: 77}
	mode := ""
	listener := startOnboardingSocket(t, socket, func(req map[string]any) map[string]any {
		id, _ := req["deployment_id"].(string)
		info, ok := targets[id]
		if !ok {
			t.Errorf("unknown deployment_id %q", id)
			return map[string]any{"ok": false, "error_category": "environment", "error": "unknown target"}
		}
		if req["connection_id"] != info.conn.ID || req["workspace_id"] != info.conn.WorkspaceID ||
			req["environment_name"] != info.conn.EnvironmentName || req["app_name"] != info.app ||
			req["worker_class"] != "MiniMaxH3Worker" || req["worker_method"] != "generate" {
			t.Errorf("mismatched launcher target for %s: %+v", id, req)
			return map[string]any{"ok": false, "error_category": "environment", "error": "target mismatch"}
		}
		mu.Lock()
		defer mu.Unlock()
		switch req["action"] {
		case "autoscaler_update":
			if mode == "fail" {
				return map[string]any{"ok": false, "error_category": "autoscaler_update", "error": "fixture-secret-ta-a"}
			}
			if mode != "mismatch" {
				windows[id] = int(req["scaledown_window"].(float64))
			}
		case "autoscaler_read":
			if _, has := req["scaledown_window"]; has {
				t.Error("autoscaler_read must not send scaledown_window")
			}
		default:
			t.Errorf("unexpected action %v", req["action"])
		}
		return map[string]any{
			"ok": true, "scaledown_window": windows[id],
			"min_containers": 0, "max_containers": 4, "buffer_containers": 1,
		}
	})
	defer listener()

	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/compute"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != status || strings.Contains(rec.Body.String(), "fixture-secret-") {
			t.Fatalf("%s %s = %d (want %d), body=%s", method, path, rec.Code, status, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	type depPayload struct {
		domain.ComputeDeployment
		compute.ScaledownView
	}
	readDep := func(raw []byte) depPayload {
		t.Helper()
		var wrap struct {
			Deployment depPayload `json:"deployment"`
		}
		if err := json.Unmarshal(raw, &wrap); err != nil {
			t.Fatal(err)
		}
		return wrap.Deployment
	}

	// List endpoint enriches scaledown metadata.
	var list struct {
		Data []depPayload `json:"data"`
	}
	if err := json.Unmarshal(call("GET", "/deployments", "", 200), &list); err != nil || len(list.Data) != 3 {
		t.Fatalf("unexpected deployments list: %v (%d)", err, len(list.Data))
	}
	for _, item := range list.Data {
		if !item.ScaledownSupportsHotUpdate || item.ArtifactDefaultScaledownWindow == nil ||
			*item.ArtifactDefaultScaledownWindow != 60 || item.ScaledownSource != "inherited" {
			t.Fatalf("missing scaledown enrichment on %s: %+v", item.ID, item)
		}
	}

	// Reject malformed and out-of-range inputs.
	base := "/deployments/" + a1.ID + "/scaledown"
	call("PUT", base, `{}`, 400)
	call("PUT", base, `{"scaledown_window_override":1}`, 400)
	call("PUT", base, `{"scaledown_window_override":3601}`, 400)
	call("PUT", base, `{"scaledown_window_override":"20"}`, 400)

	// Baseline readback on A1, A2, and B1 (same app name as A1).
	if d := readDep(call("POST", base+"/read", "", 200)); d.ScaledownWindowObserved == nil || *d.ScaledownWindowObserved != 60 {
		t.Fatalf("unexpected A1 baseline: %+v", d)
	}
	assertOthers := func() {
		t.Helper()
		for _, pair := range []struct {
			id   string
			want int
		}{{a2.ID, 66}, {b1.ID, 77}} {
			d := readDep(call("POST", "/deployments/"+pair.id+"/scaledown/read", "", 200))
			if d.ScaledownWindowObserved == nil || *d.ScaledownWindowObserved != pair.want {
				t.Fatalf("%s baseline changed: got %+v want %d", pair.id, d.ScaledownWindowObserved, pair.want)
			}
		}
	}
	assertOthers()

	// Update failure persists desired value and preserves prior readback.
	mu.Lock()
	mode = "fail"
	mu.Unlock()
	failed := readDep(call("PUT", base, `{"scaledown_window_override":20}`, 200))
	if failed.ScaledownSyncStatus != domain.ScaledownFailed || failed.ScaledownWindowOverride == nil ||
		*failed.ScaledownWindowOverride != 20 || failed.ScaledownWindowObserved == nil || *failed.ScaledownWindowObserved != 60 {
		t.Fatalf("failed update state wrong: %+v", failed)
	}

	// Mismatch does not mark synced.
	mu.Lock()
	mode = "mismatch"
	mu.Unlock()
	mismatch := readDep(call("POST", base+"/sync", "", 200))
	if mismatch.ScaledownSyncStatus != domain.ScaledownMismatch || mismatch.ScaledownWindowObserved == nil ||
		*mismatch.ScaledownWindowObserved != 60 {
		t.Fatalf("mismatch state wrong: %+v", mismatch)
	}

	// Retry sync succeeds and marks synced.
	mu.Lock()
	mode = ""
	mu.Unlock()
	synced := readDep(call("POST", base+"/sync", "", 200))
	if synced.ScaledownSyncStatus != domain.ScaledownSynced || synced.ScaledownWindowObserved == nil ||
		*synced.ScaledownWindowObserved != 20 || synced.EffectiveScaledownWindow == nil ||
		*synced.EffectiveScaledownWindow != 20 || synced.ScaledownSource != "override" {
		t.Fatalf("synced state wrong: %+v", synced)
	}
	assertOthers()

	// Creating an upgraded revision inherits the 20s override.
	rawRev := call("POST", "/deployments", `{"previous_deployment_id":"`+a1.ID+`","slug":"nsa-upgrade","connection_id":"`+a1.ConnectionID+`","artifact_id":"`+highspeed.ID+`","app_name":"nsa-upgrade"}`, 201)
	var rev depPayload
	if err := json.Unmarshal(rawRev, &rev); err != nil {
		t.Fatal(err)
	}
	if rev.ScaledownWindowOverride == nil || *rev.ScaledownWindowOverride != 20 ||
		rev.ArtifactDefaultScaledownWindow == nil || *rev.ArtifactDefaultScaledownWindow != 90 ||
		rev.EffectiveScaledownWindow == nil || *rev.EffectiveScaledownWindow != 20 ||
		rev.ScaledownSyncStatus != domain.ScaledownPending {
		t.Fatalf("upgrade revision did not inherit override: %+v", rev)
	}

	// Restore artifact default clears override and immediately applies 60s.
	restored := readDep(call("PUT", base, `{"scaledown_window_override":null}`, 200))
	if restored.ScaledownWindowOverride != nil || restored.ScaledownSyncStatus != domain.ScaledownSynced ||
		restored.ScaledownWindowObserved == nil || *restored.ScaledownWindowObserved != 60 ||
		restored.ScaledownSource != "inherited" {
		t.Fatalf("restore default wrong: %+v", restored)
	}
	assertOthers()

	// Detail endpoint includes scaledown view.
	detail := readDep(call("GET", "/deployments/"+a1.ID, "", 200))
	if detail.ScaledownWindowObserved == nil || *detail.ScaledownWindowObserved != 60 || !detail.ScaledownSupportsHotUpdate {
		t.Fatalf("detail endpoint missing scaledown view: %+v", detail)
	}
}
