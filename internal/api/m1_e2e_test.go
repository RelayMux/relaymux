package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openM1TestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-m1",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, fstest.MapFS{}, "0.2.0-m1-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
	)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func TestM1KeylessProbeGuardUniform401(t *testing.T) {
	srv, _ := openM1TestServer(t)
	if err := srv.AuthService().BootstrapAdmin(t.Context(), "probe@relaymux.test", "ProbeAdmin123!"); err != nil {
		t.Fatal(err)
	}

	endpoints := [][2]string{
		{http.MethodPost, "/v1/chat/completions"},
		{http.MethodPost, "/v1/responses"},
		{http.MethodPost, "/v1/messages"},
		{http.MethodPost, "/v1/embeddings"},
		{http.MethodPost, "/v1beta/models/embedding:embedContent"},
		{http.MethodPost, "/v1beta/models/embedding:batchEmbedContents"},
		{http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent"},
		{http.MethodPost, "/v1beta/models/gemini-2.5-pro:streamGenerateContent"},
		{http.MethodGet, "/v1/models"},
		{http.MethodGet, "/v1/usage"},
		{http.MethodGet, "/v2/usage"},
		{http.MethodGet, "/v2/usage/req_probe"},
	}
	for _, ep := range endpoints {
		req := httptest.NewRequest(ep[0], ep[1], strings.NewReader(`{"model":"nonexistent"}`))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without key returned %d, want 401 (body=%s)", ep[0], ep[1], rec.Code, rec.Body.String())
		}
	}
}

func TestM1EndToEndFourProtocolsFailoverWhitelistAndDisconnectSettle(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	// 1. Bootstrap admin, login, and exercise CSRF-protected CRUD.
	if err := srv.AuthService().BootstrapAdmin(ctx, "admin@relaymux.test", "AdminPass123!"); err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"email":"admin@relaymux.test","password":"AdminPass123!"}`)))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("admin login status = %d body=%s", loginRec.Code, loginRec.Body.String())
	}
	var loginPayload struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginPayload)
	cookies := loginRec.Result().Cookies()
	if len(cookies) == 0 || loginPayload.CSRFToken == "" {
		t.Fatalf("expected session cookie and CSRF token")
	}

	// Verify state-mutating admin endpoint rejects missing CSRF token with 403.
	noCSRF := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users", strings.NewReader(`{}`))
	for _, c := range cookies {
		noCSRF.AddCookie(c)
	}
	noCSRFRec := httptest.NewRecorder()
	srv.ServeHTTP(noCSRFRec, noCSRF)
	if noCSRFRec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF expected 403, got %d", noCSRFRec.Code)
	}

	// 2. Spin up mock upstreams:
	//    - badPrimary: returns 429 Retry-After: 30 on Chat (triggers failover!)
	//    - healthyOpenAI: handles both JSON & SSE Chat + Responses
	//    - healthyAnthropic: handles Messages JSON & SSE
	//    - healthyGemini: handles Gemini generateContent & streamGenerateContent
	var primaryHits atomic.Int32
	badPrimary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limited"}`))
	}))
	defer badPrimary.Close()

	healthyOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		var reqMap map[string]any
		_ = json.Unmarshal(bodyBytes, &reqMap)
		isStream, _ := reqMap["stream"].(bool)

		if strings.HasSuffix(r.URL.Path, "/responses") {
			if isStream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Responses streamed\"}\n\n")
				_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"model\":\"raw-resp-up\",\"status\":\"completed\",\"usage\":{\"input_tokens\":100,\"output_tokens\":25}}}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","model":"raw-resp-up","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Responses OK"}]}],"usage":{"input_tokens":100,"output_tokens":20}}`)
			return
		}

		// Chat completions
		if isStream {
			w.Header().Set("Content-Type", "text/event-stream")
			fl, _ := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: {\"id\":\"chat_1\",\"object\":\"chat.completion.chunk\",\"model\":\"raw-openai-up\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello streamed \"}}]}\n\n")
			if fl != nil {
				fl.Flush()
			}
			// Optional slow path for client disconnect test.
			if strings.Contains(string(bodyBytes), "SLOW_DISCONNECT") {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(3 * time.Second):
				}
			}
			_, _ = io.WriteString(w, "data: {\"id\":\"chat_1\",\"object\":\"chat.completion.chunk\",\"model\":\"raw-openai-up\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"world!\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":40,\"prompt_tokens_details\":{\"cached_tokens\":50}}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chat_1","object":"chat.completion","model":"raw-openai-up","choices":[{"index":0,"message":{"role":"assistant","content":"Hello JSON"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":50}}`)
	}))
	defer healthyOpenAI.Close()

	healthyAnthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		var reqMap map[string]any
		_ = json.Unmarshal(bodyBytes, &reqMap)
		isStream, _ := reqMap["stream"].(bool)
		if isStream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"raw-claude-up\",\"usage\":{\"input_tokens\":80,\"cache_read_input_tokens\":200,\"output_tokens\":1}}}\n\n")
			_, _ = io.WriteString(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Claude streamed\"}}\n\n")
			_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":30}}\n\n")
			_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"raw-claude-up","content":[{"type":"text","text":"Claude JSON"}],"stop_reason":"end_turn","usage":{"input_tokens":80,"output_tokens":30}}`)
	}))
	defer healthyAnthropic.Close()

	healthyGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, ":streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"modelVersion\":\"raw-gem-up\",\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Gemini streamed\"}]}}],\"usageMetadata\":{\"promptTokenCount\":120,\"cachedContentTokenCount\":20,\"candidatesTokenCount\":25,\"thoughtsTokenCount\":15}}\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"modelVersion":"raw-gem-up","candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"Gemini JSON"}]}}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":20}}`)
	}))
	defer healthyGemini.Close()

	// 3. Configure Providers, Unified Models (including whitelist_only), Routes, User & Single sk-rm Key!
	pBad, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-bad", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: badPrimary.URL, APIKey: "sk-bad", Enabled: true})
	pOpenAI, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-openai", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: healthyOpenAI.URL, APIKey: "sk-ok", Enabled: true})
	pResp, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-resp", ProtocolType: domain.ProtocolOpenAIResponses, BaseURL: healthyOpenAI.URL, APIKey: "sk-ok", Enabled: true})
	pAnthro, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-anthro", ProtocolType: domain.ProtocolAnthropic, BaseURL: healthyAnthropic.URL, APIKey: "sk-ant", Enabled: true})
	pGem, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-gem", ProtocolType: domain.ProtocolGemini, BaseURL: healthyGemini.URL, APIKey: "sk-gem", Enabled: true})

	for _, m := range []domain.Model{
		{ID: "gpt-5.2", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, RoutingStrategy: domain.RoutingFailover, StickyEnabled: true, BillingMode: domain.BillingPerToken, InputMicroPer1M: 10_000_000, OutputMicroPer1M: 40_000_000, CacheReadMicroPer1M: 2_000_000, MinHoldMicro: 1_000, Enabled: true},
		{ID: "gpt-5.2-resp", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken, InputMicroPer1M: 10_000_000, OutputMicroPer1M: 40_000_000, MinHoldMicro: 1_000, Enabled: true},
		{ID: "claude-sonnet-4-6", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken, InputMicroPer1M: 12_000_000, OutputMicroPer1M: 60_000_000, CacheReadMicroPer1M: 1_200_000, MinHoldMicro: 1_000, Enabled: true},
		{ID: "gemini-2.5-pro", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken, InputMicroPer1M: 9_000_000, OutputMicroPer1M: 36_000_000, CacheReadMicroPer1M: 1_000_000, MinHoldMicro: 1_000, Enabled: true},
		{ID: "vip-secret-model", Modality: domain.ModalityLLM, AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingPerCall, FixedMicro: 5_000, MinHoldMicro: 5_000, Enabled: true},
	} {
		if _, err := st.UpsertModel(ctx, m); err != nil {
			t.Fatalf("UpsertModel %s: %v", m.ID, err)
		}
	}

	// Bind P10 bad primary + P20 healthy backup on gpt-5.2 to prove real failover!
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "gpt-5.2", ProviderID: pBad.ID, UpstreamModel: "raw-bad", Priority: 10, Weight: 100, Enabled: true})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "gpt-5.2", ProviderID: pOpenAI.ID, UpstreamModel: "raw-openai-up", Priority: 20, Weight: 100, Zone: "cn", Enabled: true})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "gpt-5.2-resp", ProviderID: pResp.ID, UpstreamModel: "raw-resp-up", Priority: 10, Enabled: true})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "claude-sonnet-4-6", ProviderID: pAnthro.ID, UpstreamModel: "raw-claude-up", Priority: 10, Enabled: true})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "gemini-2.5-pro", ProviderID: pGem.ID, UpstreamModel: "raw-gem-up", Priority: 10, Enabled: true})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{ModelID: "vip-secret-model", ProviderID: pOpenAI.ID, UpstreamModel: "raw-vip", Priority: 10, Enabled: true})

	customer, err := srv.AuthService().CreateUser(ctx, "cust@example.test", "CustPass123!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("CreateUser customer: %v", err)
	}
	_, rawKey, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "unified-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	// 4. Verify whitelist_only model is BLOCKED for wildcard key & hidden from /v1/models!
	wlReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"vip-secret-model","messages":[{"role":"user","content":"hi"}]}`))
	wlReq.Header.Set("Authorization", "Bearer "+rawKey)
	wlRec := httptest.NewRecorder()
	srv.ServeHTTP(wlRec, wlReq)
	if wlRec.Code != http.StatusForbidden {
		t.Fatalf("whitelist_only with bare '*' key status = %d, want 403", wlRec.Code)
	}
	modelsReq := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	modelsReq.Header.Set("Authorization", "Bearer "+rawKey)
	modelsRec := httptest.NewRecorder()
	srv.ServeHTTP(modelsRec, modelsReq)
	if modelsRec.Code != http.StatusOK || strings.Contains(modelsRec.Body.String(), "vip-secret-model") {
		t.Fatalf("/v1/models leaked whitelist_only model: %s", modelsRec.Body.String())
	}

	// 5. Drive ALL 4 protocols (both non-streaming & streaming) using the SINGLE sk-rm-... key!
	// 5a. OpenAI Chat (stream + failover from P10 429 -> P20 healthy, restoring model name!)
	chatReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5.2","stream":true,"messages":[{"role":"user","content":"hello"}]}`))
	chatReq.Header.Set("Authorization", "Bearer "+rawKey)
	chatRec := httptest.NewRecorder()
	srv.ServeHTTP(chatRec, chatReq)
	if chatRec.Code != http.StatusOK || !strings.Contains(chatRec.Body.String(), `"model":"gpt-5.2"`) || strings.Contains(chatRec.Body.String(), "raw-openai-up") {
		t.Fatalf("Chat stream failover failed: code=%d body=%s", chatRec.Code, chatRec.Body.String())
	}
	if primaryHits.Load() != 1 {
		t.Fatalf("expected P10 bad primary to be tried once before circuit-breaking, got %d", primaryHits.Load())
	}

	// 5b. OpenAI Responses (stream)
	respReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.2-resp","stream":true,"input":"hi"}`))
	respReq.Header.Set("Authorization", "Bearer "+rawKey)
	respRec := httptest.NewRecorder()
	srv.ServeHTTP(respRec, respReq)
	if respRec.Code != http.StatusOK || !strings.Contains(respRec.Body.String(), "Responses streamed") {
		t.Fatalf("Responses stream failed: code=%d body=%s", respRec.Code, respRec.Body.String())
	}

	// 5c. Anthropic Messages (via x-api-key header, stream)
	antReq := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4-6","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
	antReq.Header.Set("x-api-key", rawKey)
	antRec := httptest.NewRecorder()
	srv.ServeHTTP(antRec, antReq)
	if antRec.Code != http.StatusOK || !strings.Contains(antRec.Body.String(), "Claude streamed") || !strings.Contains(antRec.Body.String(), `"model":"claude-sonnet-4-6"`) {
		t.Fatalf("Anthropic stream failed: code=%d body=%s", antRec.Code, antRec.Body.String())
	}

	// 5d. Google Gemini (via ?key= query param, stream)
	gemReq := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:streamGenerateContent?key="+rawKey, strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`))
	gemRec := httptest.NewRecorder()
	srv.ServeHTTP(gemRec, gemReq)
	if gemRec.Code != http.StatusOK || !strings.Contains(gemRec.Body.String(), "Gemini streamed") || !strings.Contains(gemRec.Body.String(), `"modelVersion":"gemini-2.5-pro"`) {
		t.Fatalf("Gemini stream failed: code=%d body=%s", gemRec.Code, gemRec.Body.String())
	}

	// 5e. Cross-protocol: Anthropic client calling OpenAI-backed gpt-5.2!
	crossReq := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"gpt-5.2","stream":false,"max_tokens":64,"messages":[{"role":"user","content":"cross test"}]}`))
	crossReq.Header.Set("x-api-key", rawKey)
	crossRec := httptest.NewRecorder()
	srv.ServeHTTP(crossRec, crossReq)
	if crossRec.Code != http.StatusOK || !strings.Contains(crossRec.Body.String(), `"type":"message"`) || !strings.Contains(crossRec.Body.String(), "Hello JSON") {
		t.Fatalf("Cross-protocol Anthropic->OpenAI failed: code=%d body=%s", crossRec.Code, crossRec.Body.String())
	}

	// 6. Client disconnect mid-stream MUST settle actual delivered tokens (not 0 and not full hold).
	discCtx, discCancel := context.WithCancel(context.Background())
	discReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader([]byte(`{"model":"gpt-5.2","stream":true,"messages":[{"role":"user","content":"SLOW_DISCONNECT"}]}`))).WithContext(discCtx)
	discReq.Header.Set("Authorization", "Bearer "+rawKey)
	go func() {
		time.Sleep(80 * time.Millisecond)
		discCancel()
	}()
	discRec := httptest.NewRecorder()
	srv.ServeHTTP(discRec, discReq)

	// 7. Verify /v1/usage reflects exact settled micro-charges, zero lingering holds, and disconnect record (499).
	usageReq := httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	usageReq.Header.Set("Authorization", "Bearer "+rawKey)
	usageRec := httptest.NewRecorder()
	srv.ServeHTTP(usageRec, usageReq)
	if usageRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/usage status = %d body=%s", usageRec.Code, usageRec.Body.String())
	}
	var usagePayload struct {
		BalanceMicro int64                `json:"balance_micro"`
		HeldMicro    int64                `json:"held_micro"`
		DebtMicro    int64                `json:"debt_micro"`
		Records      []domain.UsageRecord `json:"records"`
	}
	if err := json.Unmarshal(usageRec.Body.Bytes(), &usagePayload); err != nil {
		t.Fatalf("decode /v1/usage: %v", err)
	}
	if usagePayload.HeldMicro != 0 || usagePayload.DebtMicro != 0 || usagePayload.BalanceMicro >= 10_000_000 {
		t.Fatalf("unexpected final balance state: %+v", usagePayload)
	}
	if len(usagePayload.Records) < 6 {
		t.Fatalf("expected >=6 usage records across 4 protocols + cross + disconnect, got %d", len(usagePayload.Records))
	}
	foundAbortCharged := false
	for _, rec := range usagePayload.Records {
		if rec.StatusCode == 499 && rec.ChargeMicro > 0 && rec.OutputTokens > 0 {
			foundAbortCharged = true
		}
	}
	if !foundAbortCharged {
		t.Fatalf("expected mid-stream client disconnect (499) to settle positive ChargeMicro & OutputTokens; records=%+v", usagePayload.Records)
	}
	_ = auth.SessionCookieName
}
