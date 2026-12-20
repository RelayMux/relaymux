package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminGuardrailsRulesCRUDAndStreamingPostAbort(t *testing.T) {
	// Upstream SSE server emitting a forbidden phrase split across two chunks!
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"cmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Safe intro \"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"cmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"TOP_\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"cmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"SECRET_LEAK\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"id\":\"cmpl_1\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\" trailing should not appear\"}}]}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upSrv.Close()

	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "gr-api-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	srv, err := NewServer(st, nil, "0.3.0-m3", nil, WithEgressOptions(egress.Options{
		SSRF: egress.SSRFPolicy{AllowLoopback: true},
	}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	cookies, csrf := loginAdminHelper(t, srv)

	// 1. The Admin API rejects well-formed regex rules (400).
	badRec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, "/api/v1/admin/guardrails/rules", `{"name":"Bad","kind":"regex","pattern":"^sample$","scope":"post","action":"enforce"}`)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid regex rule = %d, want 400", badRec.Code)
	}

	// 2. Create Post keyword rule via Admin API (201).
	okRec := doAdminReq(t, srv, cookies, csrf, http.MethodPost, "/api/v1/admin/guardrails/rules", `{"name":"Stop Leak","kind":"keyword","pattern":"TOP_SECRET_LEAK","category":"dlp","scope":"post","action":"enforce"}`)
	if okRec.Code != http.StatusCreated {
		t.Fatalf("create rule = %d body=%s", okRec.Code, okRec.Body.String())
	}
	var created domain.GuardrailRule
	_ = json.Unmarshal(okRec.Body.Bytes(), &created)

	// 3. Enable guardrails enforce mode via /api/v1/admin/settings.
	setRec := doAdminReq(t, srv, cookies, csrf, http.MethodPut, "/api/v1/admin/settings", `{
		"revision": 0, "base_currency": "USD", "margin_floor_bps": 0, "sync_fx": false,
		"guardrails": {"mode": "enforce", "failure_policy": "fail_open"}
	}`)
	if setRec.Code != http.StatusOK {
		t.Fatalf("save settings = %d body=%s", setRec.Code, setRec.Body.String())
	}

	// 4. Seed model, route, user, key and invoke streaming chat completion.
	prov, _ := st.CreateProvider(ctx, domain.Provider{
		Name: "SSE Up", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: upSrv.URL + "/v1", APIKey: "sk-up", Enabled: true,
	})
	_, _ = st.UpsertModel(ctx, domain.Model{
		ID: "gpt-4o", DisplayName: "GPT-4o", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1000, OutputMicroPer1M: 1000, Enabled: true,
	})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "gpt-4o", ProviderID: prov.ID, UpstreamModel: "gpt-4o", Enabled: true,
	})
	u, _ := st.CreateUser(ctx, domain.User{Email: "sse@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	_, _ = st.AdjustUserBalance(ctx, u.ID, 5_000_000, "topup", "seed", "seed-sse")
	_, rawKey, _ := srv.AuthService().CreateAPIKeyWithOptions(ctx, auth.CreateAPIKeyInput{UserID: u.ID, Name: "k", AllowedModels: []string{"*"}})

	streamReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	streamReq.Header.Set("Authorization", "Bearer "+rawKey)
	streamReq.Header.Set("Content-Type", "application/json")
	streamRec := httptest.NewRecorder()
	srv.ServeHTTP(streamRec, streamReq)

	body := streamRec.Body.String()
	if !strings.Contains(body, "Safe intro") {
		t.Fatalf("expected clean first chunk to stream with minimal TTFT, got: %s", body)
	}
	if !strings.Contains(body, `"content_blocked"`) {
		t.Fatalf("expected SSE content_blocked error event on split violation, got: %s", body)
	}
	if strings.Contains(body, "trailing should not appear") {
		t.Fatalf("stream should have aborted before trailing chunk, got: %s", body)
	}

	// 5. Delete rule cleans up cleanly.
	delRec := doAdminReq(t, srv, cookies, csrf, http.MethodDelete, "/api/v1/admin/guardrails/rules/"+created.ID, "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete rule = %d", delRec.Code)
	}

	// A completed stream is audited after the last chunk even when synchronous post is enabled.
	seenOutput := make(chan string, 1)
	release := make(chan struct{})
	var closeRelease sync.Once
	moderator := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Input string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.HasPrefix(body.Input, "Safe intro ") {
			seenOutput <- body.Input
			select {
			case <-release:
			case <-r.Context().Done():
			}
			_, _ = w.Write([]byte(`{"results":[{"flagged":true}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[{"flagged":false}]}`))
	}))
	defer moderator.Close()
	defer srv.guardrailEngine.Close()
	defer closeRelease.Do(func() { close(release) })
	patch := m5JSON(t, map[string]any{"guardrails": map[string]any{
		"external_url": moderator.URL, "external_stage": "pre_and_post_sync", "external_timeout_ms": 5000,
	}})
	if rec := doAdminReq(t, srv, cookies, csrf, http.MethodPut, "/api/v1/admin/settings", patch); rec.Code != http.StatusOK {
		t.Fatalf("save async audit settings: HTTP %d", rec.Code)
	}
	completed := make(chan string, 1)
	go func() {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		r.Header.Set("Authorization", "Bearer "+rawKey)
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		completed <- rec.Body.String()
	}()
	select {
	case output := <-completed:
		if !strings.Contains(output, "trailing should not appear") || !strings.Contains(output, "[DONE]") {
			t.Fatalf("stream did not complete after keyword deletion: %s", output)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream awaited external moderation")
	}
	select {
	case audited := <-seenOutput:
		if !strings.Contains(audited, "TOP_SECRET_LEAK trailing should not appear") {
			t.Fatalf("async moderator did not receive full emitted text: %q", audited)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("completed stream was not passed to audit worker")
	}
	closeRelease.Do(func() { close(release) })
	deadline := time.After(3 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for srv.guardrailEngine.Stats().AuditViolations == 0 {
		select {
		case <-ticker.C:
		case <-deadline:
			t.Fatal("async rejection was not recorded")
		}
	}
}
