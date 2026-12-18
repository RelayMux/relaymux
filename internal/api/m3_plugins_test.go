package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/RelayMux/relaymux/plugins"
)

func loginAdminHelper(t *testing.T, srv *Server) ([]*http.Cookie, string) {
	t.Helper()
	if err := srv.AuthService().BootstrapAdmin(context.Background(), "admin@relaymux.test", "StrongPass123!"); err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"admin@relaymux.test","password":"StrongPass123!"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin login = %d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Result().Cookies(), out.CSRFToken
}

func doAdminReq(t *testing.T, srv *Server, cookies []*http.Cookie, csrf, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Buffer
	if body != "" {
		rdr = bytes.NewBufferString(body)
	} else {
		rdr = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequest(method, target, rdr)
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestAdminPluginsSeedCRUDImmutableVersionAndContractTest(t *testing.T) {
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "plug-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	srv, err := NewServer(st, nil, "0.3.0-m3", nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	cookies, csrf := loginAdminHelper(t, srv)

	// 1. All embedded plugins are seeded automatically.
	listRec := doAdminReq(t, srv, cookies, csrf, http.MethodGet, "/api/v1/admin/plugins", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list plugins = %d", listRec.Code)
	}
	var listed struct {
		Data []domain.PluginBundle `json:"data"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Data) != len(builtins) {
		t.Fatalf("expected %d seeded builtin plugins, got %d", len(builtins), len(listed.Data))
	}
	for _, builtin := range builtins {
		if !slices.ContainsFunc(listed.Data, func(p domain.PluginBundle) bool { return p.ID == builtin.ID }) {
			t.Errorf("missing seeded plugin %q", builtin.ID)
		}
	}

	// 2. Builtin fal-video passes /test contract verification endpoint.
	testRec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, "/api/v1/admin/plugins/fal-video/test", `{}`)
	if testRec.Code != http.StatusOK {
		t.Fatalf("test fal-video = %d body=%s", testRec.Code, testRec.Body.String())
	}
	var report pluginrt.ContractReport
	_ = json.Unmarshal(testRec.Body.Bytes(), &report)
	if !report.Passed || report.StagedAssets != 1 {
		t.Fatalf("expected fal-video contract test pass with 1 staged asset, got %+v", report)
	}

	// 3. Create custom plugin, enforce immutable SHA-256 on same version, allow hot-reload on version bump.
	srcV1 := `module.exports = {
		manifest: function(){ return { id: "custom-img", version: "1.0.0", modality: "image" }; },
		submit: function(){ return { status: "completed", result: { ok: true }, usage: { images: 1 } }; },
		poll: function(){ return { status: "completed" }; },
		cancel: function(){ return { cancelled: true }; },
		normalizeUsage: function(){ return { images: 1 }; }
	};`
	createPayload, _ := json.Marshal(map[string]any{"source_js": srcV1, "enabled": true})
	cRec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, "/api/v1/admin/plugins", string(createPayload))
	if cRec.Code != http.StatusCreated {
		t.Fatalf("create plugin = %d body=%s", cRec.Code, cRec.Body.String())
	}

	// Same version + different JS must be rejected (409 Conflict).
	srcV1Mutated := srcV1 + "\n// mutated"
	mutPayload, _ := json.Marshal(map[string]any{"version": "1.0.0", "source_js": srcV1Mutated})
	mRec := doAdminReq(t, srv, cookies, csrf, http.MethodPut, "/api/v1/admin/plugins/custom-img", string(mutPayload))
	if mRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict on same-version mutation, got %d body=%s", mRec.Code, mRec.Body.String())
	}

	// Bumped version succeeds and hot-reloads cleanly.
	srcV2 := `module.exports = {
		manifest: function(){ return { id: "custom-img", version: "1.1.0", modality: "image" }; },
		submit: function(){ return { status: "completed", result: { v: 2 }, usage: { images: 2 } }; },
		poll: function(){ return { status: "completed" }; },
		cancel: function(){ return { cancelled: true }; },
		normalizeUsage: function(){ return { images: 2 }; }
	};`
	bumpPayload, _ := json.Marshal(map[string]any{"version": "1.1.0", "source_js": srcV2})
	bRec := doAdminReq(t, srv, cookies, csrf, http.MethodPut, "/api/v1/admin/plugins/custom-img", string(bumpPayload))
	if bRec.Code != http.StatusOK {
		t.Fatalf("version bump update = %d body=%s", bRec.Code, bRec.Body.String())
	}

	// Delete custom plugin succeeds.
	dRec := doAdminReq(t, srv, cookies, csrf, http.MethodDelete, "/api/v1/admin/plugins/custom-img", "")
	if dRec.Code != http.StatusOK {
		t.Fatalf("delete plugin = %d", dRec.Code)
	}
}
