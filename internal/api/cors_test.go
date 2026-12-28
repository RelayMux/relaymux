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

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"modernc.org/sqlite"
)

func TestBrowserExtensionCORSWildcardAndExactMatching(t *testing.T) {
	ctx := t.Context()
	srv, st := openM1TestServer(t)

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "cors-ext-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	putOrigins := func(originsJSON string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings",
			strings.NewReader(`{"console_config":{"cors_allowed_origins":`+originsJSON+`}}`))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT settings (%s) failed: %d %s", originsJSON, w.Code, w.Body.String())
		}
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

	// 1. Wildcard "*" allows browser extensions and web origins across /v1/*, /v1beta/*, and /v2/*.
	putOrigins(`["*"]`)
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

	// 2. Wildcard "*" still rejects invalid/opaque origins (null, file://, bare *, extension with port).
	for _, badOrigin := range []string{"null", "file:///etc/passwd", "*", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh:443"} {
		w := preflight("/v1/chat/completions", badOrigin)
		if w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("bad origin %q was not rejected under *: code=%d headers=%v", badOrigin, w.Code, w.Header())
		}
	}

	// 3. Control-plane /api/v1/* and traversal paths NEVER receive CORS headers even with "*".
	for _, blockedPath := range []string{"/api/v1/admin/settings", "/api/v1/portal/keys", "/v1/../api/v1/admin/settings", "/health"} {
		w := preflight(blockedPath, "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh")
		if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("control/non-dataplane path %s emitted CORS headers: %v", blockedPath, w.Header())
		}
	}

	// 4. Edge alias "extension://<id>" stored in settings is folded and matches Chromium "chrome-extension://<id>" immediately (cache invalidated).
	putOrigins(`["extension://amkbmndfnliijdhojkpoglbnaaahippg"]`)
	edgeMatched := preflight("/v1/chat/completions", "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg")
	if edgeMatched.Code != http.StatusNoContent ||
		edgeMatched.Header().Get("Access-Control-Allow-Origin") != "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg" {
		t.Fatalf("Edge alias did not match chrome-extension origin: code=%d headers=%v", edgeMatched.Code, edgeMatched.Header())
	}
	unmatched := preflight("/v1/chat/completions", "chrome-extension://bpoadfkcbjbfhfodiogcnhhhpibjhbnh")
	if unmatched.Code != http.StatusForbidden {
		t.Fatalf("unlisted extension origin was not rejected after cache invalidation: code=%d", unmatched.Code)
	}

	// 5. Verify 5s hot cache avoids repeated DB SELECTs on OPTIONS floods and invalidates on PUT settings.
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

	// Warm cache (already populated by edgeMatched above), then send 20 OPTIONS requests: expect 0 SELECTs.
	before := selects.Load()
	for range 20 {
		w := preflight("/v1/chat/completions", "chrome-extension://amkbmndfnliijdhojkpoglbnaaahippg")
		if w.Code != http.StatusNoContent {
			t.Fatalf("cached preflight failed: %d", w.Code)
		}
	}
	if got := selects.Load() - before; got != 0 {
		t.Fatalf("20 cached OPTIONS requests executed %d DB SELECTs, want 0", got)
	}

	// Empty DB cors_allowed_origins should also cache cleanly and fall back to startup origins without DB hits.
	srv.corsAllowedOrigins = []string{"https://fallback.example.test"}
	putOrigins(`[]`)
	if w := preflight("/v1/chat/completions", "https://fallback.example.test"); w.Code != http.StatusNoContent {
		t.Fatalf("fallback origin failed after clearing DB list: %d", w.Code)
	}
	beforeEmpty := selects.Load()
	for range 10 {
		if w := preflight("/v1/chat/completions", "https://fallback.example.test"); w.Code != http.StatusNoContent {
			t.Fatalf("cached fallback preflight failed: %d", w.Code)
		}
	}
	if got := selects.Load() - beforeEmpty; got != 0 {
		t.Fatalf("10 cached empty-DB OPTIONS requests executed %d DB SELECTs, want 0", got)
	}
}

func TestCORSOriginsCacheGenerationPreventsStaleRepopulation(t *testing.T) {
	var cache corsOriginsCache
	now := time.Now()
	_, gen, ok := cache.get(now)
	if ok {
		t.Fatal("expected initial cache miss")
	}
	cache.invalidate()
	cache.setIfGeneration(gen, []string{"https://stale.example.test"}, now)
	if _, _, ok := cache.get(now); ok {
		t.Fatal("stale generation unexpectedly populated cache after invalidation")
	}
	_, gen2, ok := cache.get(now)
	if ok {
		t.Fatal("expected cache miss after stale write rejected")
	}
	cache.setIfGeneration(gen2, []string{"https://fresh.example.test"}, now)
	got, _, ok := cache.get(now)
	if !ok || len(got) != 1 || got[0] != "https://fresh.example.test" {
		t.Fatalf("fresh generation write failed: ok=%v got=%v", ok, got)
	}
	if _, _, ok := cache.get(now.Add(corsOriginsCacheTTL)); ok {
		t.Fatal("expected cache entry to expire after TTL")
	}
}

func TestBrowserExtensionEndToEndCORSAndThinkingDisabledCrossProtocol(t *testing.T) {
	ctx := t.Context()
	srv, st := openM1TestServer(t)
	srv.corsAllowedOrigins = []string{"*"}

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
