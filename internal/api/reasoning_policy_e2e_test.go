package api

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openReasoningTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "reasoning-test-secret-key-32bytes"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, nil, "reasoning-e2e", slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
	)
	if err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func TestReasoningPolicyNoThinkingAndPublicProjection(t *testing.T) {
	srv, st := openReasoningTestServer(t)
	ctx := t.Context()

	var (
		mu       sync.Mutex
		lastBody map[string]any
		lastPath string
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(raw, &decoded)
		mu.Lock()
		lastBody = decoded
		lastPath = r.URL.Path
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/responses") {
			_, _ = io.WriteString(w, `{"id":"resp_1","model":"up-deepseek","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"你好，世界！"}]}],"usage":{"input_tokens":10,"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0}}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"chatcmpl_1","object":"chat.completion","model":"up-deepseek","choices":[{"index":0,"message":{"role":"assistant","content":"你好，世界！"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":0}}}`)
	}))
	defer upstream.Close()

	// Create two providers: Responses (cross-protocol) and OpenAI Chat with thinking_object dialect.
	provResp, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "resp-up",
		ProtocolType: domain.ProtocolOpenAIResponses,
		BaseURL:      upstream.URL,
		APIKey:       "sk-resp-secret",
		EgressMode:   domain.EgressDirect,
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	provArk, err := st.CreateProvider(ctx, domain.Provider{
		Name:            "ark-up",
		ProtocolType:    domain.ProtocolOpenAIChat,
		BaseURL:         upstream.URL,
		APIKey:          "sk-ark-secret",
		OutboundProfile: domain.OutboundProfile{ReasoningDialect: domain.ReasoningDialectThinkingObject},
		EgressMode:      domain.EgressDirect,
		Enabled:         true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Base reasoning model (passthrough, default allows -nothinking).
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                  "deepseek-v4.1-flash",
		DisplayName:         "DeepSeek V4.1 Flash",
		Modality:            domain.ModalityLLM,
		AccessMode:          domain.AccessPublic,
		RoutingStrategy:     domain.RoutingFailover,
		BillingMode:         domain.BillingPerToken,
		InputMicroPer1M:     1000,
		OutputMicroPer1M:    2000,
		CapabilitiesJSON:    `{"reasoning":true}`,
		VisibleInStorefront: true,
		Enabled:             true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "deepseek-v4.1-flash", ProviderID: provResp.ID, UpstreamModel: "up-deepseek", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 2. Derived non-thinking model (mode: disabled) backed by same-protocol OpenAI Chat with thinking_object dialect.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                  "deepseek-chat",
		DisplayName:         "DeepSeek Chat",
		Modality:            domain.ModalityLLM,
		AccessMode:          domain.AccessPublic,
		RoutingStrategy:     domain.RoutingFailover,
		BillingMode:         domain.BillingPerToken,
		InputMicroPer1M:     1000,
		OutputMicroPer1M:    2000,
		CapabilitiesJSON:    `{"reasoning":true,"reasoning_policy":{"mode":"disabled"}}`,
		VisibleInStorefront: true,
		Enabled:             true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "deepseek-chat", ProviderID: provArk.ID, UpstreamModel: "up-deepseek", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Plain non-reasoning model.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                  "gpt-4o-mini",
		DisplayName:         "GPT-4o mini",
		Modality:            domain.ModalityLLM,
		AccessMode:          domain.AccessPublic,
		RoutingStrategy:     domain.RoutingFailover,
		BillingMode:         domain.BillingPerToken,
		InputMicroPer1M:     1000,
		OutputMicroPer1M:    2000,
		CapabilitiesJSON:    `{"reasoning":false}`,
		VisibleInStorefront: true,
		Enabled:             true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "gpt-4o-mini", ProviderID: provArk.ID, UpstreamModel: "up-mini", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	user, err := srv.AuthService().CreateUser(ctx, "reason-user@example.test", rand.Text()+"U1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, fullKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "all-models", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, chatOnlyKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "chat-only", []string{"deepseek-chat"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	callChat := func(apiKey, payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// A. Disabled model on same-protocol OpenAI Chat with thinking_object dialect:
	// even with no params OR hostile reasoning_effort=high, strips conflicts and injects thinking.type=disabled.
	w := callChat(chatOnlyKey, `{"model":"deepseek-chat","reasoning_effort":"high","enable_thinking":true,"messages":[{"role":"user","content":"Hello"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("disabled model request = %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	gotBody := lastBody
	mu.Unlock()
	if th, _ := gotBody["thinking"].(map[string]any); th == nil || th["type"] != "disabled" {
		t.Fatalf("expected thinking.type=disabled for ark dialect, got %+v", gotBody)
	}
	if _, has := gotBody["reasoning_effort"]; has {
		t.Fatalf("expected reasoning_effort stripped, got %+v", gotBody)
	}
	if _, has := gotBody["enable_thinking"]; has {
		t.Fatalf("expected enable_thinking stripped, got %+v", gotBody)
	}

	// B. -nothinking suffix on passthrough reasoning model -> cross-protocol Responses emits reasoning.effort=none,
	// echoes requested model in response, records base model ID in usage_records.
	w = callChat(fullKey, `{"model":"deepseek-v4.1-flash-nothinking","messages":[{"role":"user","content":"Hello"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("-nothinking suffix request = %d %s", w.Code, w.Body.String())
	}
	var respJSON map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &respJSON); err != nil {
		t.Fatal(err)
	}
	if respJSON["model"] != "deepseek-v4.1-flash-nothinking" {
		t.Fatalf("response model = %v, want echoed suffix name", respJSON["model"])
	}
	mu.Lock()
	gotBody = lastBody
	gotPath := lastPath
	mu.Unlock()
	if !strings.HasSuffix(gotPath, "/responses") {
		t.Fatalf("expected responses upstream, got %s", gotPath)
	}
	if rObj, _ := gotBody["reasoning"].(map[string]any); rObj == nil || rObj["effort"] != "none" {
		t.Fatalf("expected reasoning.effort=none on -nothinking, got %+v", gotBody)
	}
	usageRecs, err := st.ListUsageRecords(ctx, user.ID, 10)
	if err != nil || len(usageRecs) == 0 {
		t.Fatalf("ListUsageRecords: %v len=%d", err, len(usageRecs))
	}
	if usageRecs[0].ModelID != "deepseek-v4.1-flash" {
		t.Fatalf("usage record model_id = %q, want base model deepseek-v4.1-flash", usageRecs[0].ModelID)
	}

	// C. Key scoped only to deepseek-chat must get 403 on deepseek-v4.1-flash-nothinking (no privilege bypass).
	w = callChat(chatOnlyKey, `{"model":"deepseek-v4.1-flash-nothinking","messages":[{"role":"user","content":"Hello"}]}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unpermitted base model via suffix, got %d %s", w.Code, w.Body.String())
	}

	// D. Disabled model and non-reasoning model reject -nothinking suffix with 404.
	for _, m := range []string{"deepseek-chat-nothinking", "gpt-4o-mini-nothinking"} {
		w = callChat(fullKey, `{"model":"`+m+`","messages":[{"role":"user","content":"Hello"}]}`)
		if w.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %s, got %d %s", m, w.Code, w.Body.String())
		}
	}

	// E. Explicit disabled model matching suffix name MUST return 404 (never fall back to stripping suffix).
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:              "deepseek-v4.1-flash-nothinking",
		DisplayName:     "Explicit Disabled",
		Modality:        domain.ModalityLLM,
		AccessMode:      domain.AccessPublic,
		RoutingStrategy: domain.RoutingFailover,
		BillingMode:     domain.BillingPerToken,
		Enabled:         false,
	}); err != nil {
		t.Fatal(err)
	}
	w = callChat(fullKey, `{"model":"deepseek-v4.1-flash-nothinking","messages":[{"role":"user","content":"Hello"}]}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("disabled explicit model must return 404 without suffix fallback, got %d %s", w.Code, w.Body.String())
	}

	// F. Public catalog & /v1/models project disabled policy as reasoning=false and strip reasoning_policy.
	for _, ep := range []struct {
		url    string
		header string
	}{
		{"/v1/models", "Bearer " + fullKey},
		{"/api/v1/public/models", ""},
	} {
		req := httptest.NewRequest(http.MethodGet, ep.url, nil)
		if ep.header != "" {
			req.Header.Set("Authorization", ep.header)
		}
		rw := httptest.NewRecorder()
		srv.ServeHTTP(rw, req)
		if rw.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", ep.url, rw.Code, rw.Body.String())
		}
		var doc map[string]any
		if err := json.Unmarshal(rw.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		walkJSONKeys(t, ep.url, doc, "$")
		if strings.Contains(rw.Body.String(), "reasoning_policy") {
			t.Fatalf("%s leaked internal reasoning_policy: %s", ep.url, rw.Body.String())
		}
		rows, _ := doc["data"].([]any)
		foundChat := false
		for _, rawRow := range rows {
			row, _ := rawRow.(map[string]any)
			if row["id"] == "deepseek-chat" {
				foundChat = true
				caps, _ := row["capabilities"].(map[string]any)
				if caps == nil || caps["reasoning"] != false {
					t.Fatalf("%s deepseek-chat expected capabilities.reasoning=false, got %+v", ep.url, caps)
				}
			}
		}
		if !foundChat {
			t.Fatalf("%s missing deepseek-chat", ep.url)
		}
	}
}

func TestAdminReasoningDisableProbeVerdictsAndZeroBilling(t *testing.T) {
	srv, st := openReasoningTestServer(t)
	ctx := t.Context()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "probe-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	const secretKey = "sk-upstream-super-secret-probe"
	var (
		mu   sync.Mutex
		mode = "ok"
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cur := mode
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch cur {
		case "ok":
			_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":0}}}`)
		case "ignored_tokens":
			_, _ = io.WriteString(w, `{"id":"c2","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":16,"completion_tokens_details":{"reasoning_tokens":15}}}`)
		case "ignored_empty_length":
			_, _ = io.WriteString(w, `{"id":"c3","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":5,"completion_tokens":16}}`)
		case "rejected":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"reasoning_effort=none unsupported for key `+secretKey+`"}}`)
		case "error_500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"internal upstream error"}}`)
		}
	}))
	defer upstream.Close()

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "probe-prov",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      upstream.URL,
		APIKey:       secretKey,
		EgressMode:   domain.EgressDirect,
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:              "deepseek-chat",
		DisplayName:     "DeepSeek Chat",
		Modality:        domain.ModalityLLM,
		AccessMode:      domain.AccessPublic,
		RoutingStrategy: domain.RoutingFailover,
		BillingMode:     domain.BillingPerToken,
		Enabled:         true,
	}); err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "deepseek-chat", ProviderID: prov.ID, UpstreamModel: "up-ds", Priority: 1, Weight: 100, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	runProbe := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/models/deepseek-chat/probe-reasoning-disable", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", adminSess.CSRFToken)
		req.AddCookie(&http.Cookie{Name: "relaymux_session", Value: adminTok})
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	for _, tc := range []struct {
		mode        string
		wantVerdict string
		wantStatus  int
	}{
		{"ok", "ok", 200},
		{"ignored_tokens", "ignored", 200},
		{"ignored_empty_length", "ignored", 200},
		{"rejected", "rejected", 400},
		{"error_500", "error", 500},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			mu.Lock()
			mode = tc.mode
			mu.Unlock()
			w := runProbe(`{"route_id":"` + route.ID + `"}`)
			if w.Code != http.StatusOK {
				t.Fatalf("probe HTTP = %d %s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), secretKey) {
				t.Fatalf("probe leaked upstream API key: %s", w.Body.String())
			}
			var resp struct {
				ModelID string                        `json:"model_id"`
				Results []ReasoningDisableProbeResult `json:"results"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if len(resp.Results) != 1 {
				t.Fatalf("expected 1 result, got %+v", resp.Results)
			}
			got := resp.Results[0]
			if got.Verdict != tc.wantVerdict || got.StatusCode != tc.wantStatus {
				t.Fatalf("verdict=%q status=%d, want verdict=%q status=%d (full=%+v)", got.Verdict, got.StatusCode, tc.wantVerdict, tc.wantStatus, got)
			}
		})
	}

	// Probes must NEVER write customer usage_records.
	var count int
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM usage_records").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expected 0 usage_records from admin probes, got %d", count)
	}
}
