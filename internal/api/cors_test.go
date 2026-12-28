package api

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"modernc.org/sqlite"
)

func TestDataPlaneCORSDefaultWildcardZeroDBAndSecurityRedlines(t *testing.T) {
	ctx := t.Context()
	srv, st := openM1TestServer(t)
	if _, err := srv.AuthService().CreateUser(ctx, "cors-init-admin@example.test", rand.Text()+"A1!", domain.RoleAdmin, 0); err != nil {
		t.Fatal(err)
	}

	preflight := func(targetPath, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodOptions, targetPath, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type, Accept, X-API-Key, CommandCode-Session-Id")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// Warm one-time lazy server initialization check so subsequent OPTIONS preflights prove 0 DB SELECTs.
	if w := preflight("/v1/chat/completions", "https://app.immersivetranslate.com"); w.Code != http.StatusNoContent {
		t.Fatalf("warmup preflight got %d, want 204", w.Code)
	}

	// Register SQLite authorizer to prove OPTIONS preflights perform ZERO DB SELECTs.
	var selects atomic.Int64
	conn, err := st.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthSelect {
				selects.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Default zero-config server opens /v1/*, /v1beta/*, and /v2/* with "*" for browser extensions & web origins.
	allowedCases := []struct {
		path   string
		origin string
	}{
		{"/v1/chat/completions", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"},
		{"/v1beta/models/gemini-2.5-flash:generateContent", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"},
		{"/v2/usage", "safari-web-extension://1234-5678"},
		{"/v2/ledger", "moz-extension://12345678-1234-1234-1234-123456789abc"},
		{"/v1/messages", "https://app.immersivetranslate.com"},
	}
	before := selects.Load()
	for _, tc := range allowedCases {
		w := preflight(tc.path, tc.origin)
		if w.Code != http.StatusNoContent {
			t.Fatalf("OPTIONS %s origin=%s got %d, want 204", tc.path, tc.origin, w.Code)
		}
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
			t.Fatalf("OPTIONS %s origin=%s allow-origin=%q, want *", tc.path, tc.origin, got)
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("OPTIONS %s unexpectedly emitted Allow-Credentials", tc.path)
		}
		allowHeaders := w.Header().Get("Access-Control-Allow-Headers")
		if allowHeaders != dataPlaneCORSAllowHeaders {
			t.Fatalf("OPTIONS %s allow-headers=%q, want %q", tc.path, allowHeaders, dataPlaneCORSAllowHeaders)
		}
		if strings.Contains(strings.ToLower(allowHeaders), "commandcode") {
			t.Fatalf("OPTIONS %s leaked private header: %q", tc.path, allowHeaders)
		}
	}
	if got := selects.Load() - before; got != 0 {
		t.Fatalf("data-plane OPTIONS preflights executed %d DB SELECTs, want 0", got)
	}

	// 2. Wildcard default still rejects invalid/opaque origins (null, file://, bare *, extension with port).
	for _, badOrigin := range []string{"null", "file:///etc/passwd", "*", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh:443"} {
		w := preflight("/v1/chat/completions", badOrigin)
		if w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("bad origin %q was not rejected under default *: code=%d headers=%v", badOrigin, w.Code, w.Header())
		}
	}

	// 3. Control-plane /api/v1/* and traversal paths NEVER receive CORS headers even under default "*".
	for _, blockedPath := range []string{"/api/v1/admin/settings", "/api/v1/portal/keys", "/v1/../api/v1/admin/settings", "/health"} {
		w := preflight(blockedPath, "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh")
		if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("control/non-dataplane path %s emitted CORS headers: %v", blockedPath, w.Header())
		}
	}

	// 4. Legacy DB console_config rows containing obsolete cors_allowed_origins decode cleanly and do not narrow runtime CORS.
	legacyJSON := `{"registration_enabled":true,"portal_modules":{"overview":true,"models":true,"keys":true,"usage":true,"tasks":true,"billing":true,"plans":true,"playground":true},"cors_allowed_origins":["https://legacy-only.example.test"]}`
	if _, err := st.SQLDB().ExecContext(ctx,
		`INSERT INTO settings (key, value_json, revision, updated_by, updated_at) VALUES ('console_config', ?, 1, 'admin', ?)`,
		legacyJSON, time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		t.Fatalf("insert legacy console_config: %v", err)
	}
	cfg, err := st.ConsoleConfig(ctx)
	if err != nil || !cfg.RegistrationEnabled {
		t.Fatalf("legacy console_config failed to load: cfg=%+v err=%v", cfg, err)
	}
	pubW := httptest.NewRecorder()
	srv.ServeHTTP(pubW, httptest.NewRequest(http.MethodGet, "/api/v1/public/console-config", nil))
	if pubW.Code != http.StatusOK || strings.Contains(pubW.Body.String(), "cors_allowed_origins") || strings.Contains(pubW.Body.String(), "legacy-only.example.test") {
		t.Fatalf("public console-config invalid or leaked legacy CORS: code=%d body=%s", pubW.Code, pubW.Body.String())
	}
	if w := preflight("/v1/chat/completions", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"); w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("legacy DB cors_allowed_origins unexpectedly narrowed default CORS: code=%d headers=%v", w.Code, w.Header())
	}
}

func TestDataPlaneCORSEnvRestrictedAndDisabled(t *testing.T) {
	ctx := t.Context()
	newSrvWithCORS := func(origins []string) *Server {
		t.Helper()
		_, st := openM1TestServer(t)
		srv, err := NewServer(st, nil, "test", nil, WithCORSAllowedOrigins(origins))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := srv.AuthService().CreateUser(ctx, "cors-env-admin@example.test", rand.Text()+"A1!", domain.RoleAdmin, 0); err != nil {
			t.Fatal(err)
		}
		return srv
	}
	preflight := func(srv *Server, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// 1. Restricted env allowlist supports Edge extension alias folding and rejects unlisted origins.
	restricted := newSrvWithCORS([]string{"extension://amkbmndfnliijdhojkpoglbnaaahippg", "https://studio.example.test"})
	if w := preflight(restricted, "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg"); w.Code != http.StatusNoContent ||
		w.Header().Get("Access-Control-Allow-Origin") != "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg" {
		t.Fatalf("Edge alias did not match chrome-extension origin: code=%d headers=%v", w.Code, w.Header())
	}
	if w := preflight(restricted, "https://studio.example.test"); w.Code != http.StatusNoContent ||
		w.Header().Get("Access-Control-Allow-Origin") != "https://studio.example.test" {
		t.Fatalf("exact web origin failed: code=%d headers=%v", w.Code, w.Header())
	}
	if w := preflight(restricted, "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"); w.Code != http.StatusForbidden ||
		w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unlisted origin was not rejected: code=%d headers=%v", w.Code, w.Header())
	}

	// 2. Non-nil empty slice (from RELAYMUX_CORS_ALLOWED_ORIGINS=none) explicitly disables cross-origin CORS.
	disabled := newSrvWithCORS([]string{})
	if w := preflight(disabled, "https://studio.example.test"); w.Code != http.StatusForbidden ||
		w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disabled CORS failed to reject origin: code=%d headers=%v", w.Code, w.Header())
	}

	// 3. Invalid startup slice fails closed rather than silently falling back to "*".
	invalid := newSrvWithCORS([]string{"ftp://bad.example.test"})
	if w := preflight(invalid, "https://studio.example.test"); w.Code != http.StatusForbidden ||
		w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("invalid CORS config did not fail closed: code=%d headers=%v", w.Code, w.Header())
	}

	// 4. Nil slice preserves default wildcard "*".
	nilDefault := newSrvWithCORS(nil)
	if w := preflight(nilDefault, "https://studio.example.test"); w.Code != http.StatusNoContent ||
		w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("nil CORS option did not keep default *: code=%d headers=%v", w.Code, w.Header())
	}
}

func TestBrowserExtensionEndToEndCORSAndThinkingDisabledCrossProtocol(t *testing.T) {
	ctx := t.Context()
	srv, st := openM1TestServer(t)

	var sawEffort string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err == nil {
			if reasoning, ok := body["reasoning"].(map[string]any); ok {
				sawEffort, _ = reasoning["effort"].(string)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"id":"resp_ext_1",
			"object":"response",
			"status":"completed",
			"model":"deepseek-up",
			"output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"你好，世界！"}]}],
			"usage":{"input_tokens":12,"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0}}
		}`)
	}))
	defer up.Close()

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "deepseek-v4.1-flash", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		CapabilitiesJSON: `{"reasoning":true}`,
	}); err != nil {
		t.Fatal(err)
	}
	p0aProvider(t, st, domain.Provider{
		Name: "responses-up", ProtocolType: domain.ProtocolOpenAIResponses, BaseURL: up.URL, TimeoutMs: 5000,
	}, "deepseek-v4.1-flash", "deepseek-up", 10)
	_, key := p0aUser(t, srv)

	const extOrigin = "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh"
	pre := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	pre.Header.Set("Origin", extOrigin)
	pre.Header.Set("Access-Control-Request-Method", http.MethodPost)
	pre.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type, Accept")
	preW := httptest.NewRecorder()
	srv.ServeHTTP(preW, pre)
	if preW.Code != http.StatusNoContent || preW.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("extension preflight failed: code=%d headers=%v", preW.Code, preW.Header())
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
		`{"model":"deepseek-v4.1-flash","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"Hello world"}]}`,
	))
	req.Header.Set("Origin", extOrigin)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /v1/chat/completions failed: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("POST response missing CORS header: %v", w.Header())
	}
	if sawEffort != "none" {
		t.Fatalf("upstream Responses reasoning.effort = %q, want \"none\"", sawEffort)
	}
	if !strings.Contains(w.Body.String(), "你好，世界！") {
		t.Fatalf("unexpected response body: %s", w.Body.String())
	}
	rec, _, err := st.GetUsageByRequestID(ctx, w.Header().Get("X-RelayMux-Request-Id"))
	if err != nil {
		t.Fatal(err)
	}
	if rec.ReasoningTokens != 0 {
		t.Fatalf("expected reasoning_tokens=0, got %d", rec.ReasoningTokens)
	}
}
