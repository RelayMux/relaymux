package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func seedSingleRouteCustomer(t *testing.T, srv *Server, st interface {
	CreateProvider(context.Context, domain.Provider) (domain.Provider, error)
	UpsertModel(context.Context, domain.Model) (domain.Model, error)
	CreateRoute(context.Context, domain.ModelRoute) (domain.ModelRoute, error)
}, upstreamURL, modelID, upstreamModel string) string {
	t.Helper()
	ctx := context.Background()
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "p-" + modelID, ProtocolType: domain.ProtocolOpenAIChat, BaseURL: upstreamURL, APIKey: "sk-up-secret", Enabled: true})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: modelID, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000, MinHoldMicro: 1_000, Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: modelID, ProviderID: p.ID, UpstreamModel: upstreamModel, Priority: 10, Enabled: true}); err != nil {
		t.Fatalf("CreateRoute: %v", err)
	}
	u, err := srv.AuthService().CreateUser(ctx, modelID+"@example.test", "Password123!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	_, raw, err := srv.AuthService().CreateAPIKey(ctx, u.ID, "k", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	return raw
}

// Regression: a same-protocol JSON response without a usage block must estimate output
// tokens from the assistant content only, never from the whole JSON envelope.
func TestMissingUsageNonStreamBillsContentNotEnvelope(t *testing.T) {
	srv, st := openM1TestServer(t)
	padding := strings.Repeat("x", 4000)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chat_`+padding+`","object":"chat.completion","model":"raw-up","system_fingerprint":"`+padding+`","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()

	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "nousage-model", "raw-up")
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"nousage-model","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}

	recs, err := st.ListUsageRecords(context.Background(), mustUserIDForKey(t, srv, key), 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("ListUsageRecords: n=%d err=%v", len(recs), err)
	}
	if recs[0].OutputTokens > 5 {
		t.Fatalf("output tokens billed from JSON envelope: got %d, want <= 5 for content \"ok\"", recs[0].OutputTokens)
	}
}

// Regression: upstream 4xx bodies must be re-enveloped so upstream model ids, hosts,
// and credentials never reach white-label customers.
func TestUpstreamClientErrorIsReEnvelopedWithoutLeaks(t *testing.T) {
	srv, st := openM1TestServer(t)
	var upstreamHost string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"max_tokens too large for raw-secret-upstream-v9 at http://`+upstreamHost+`/v1 key sk-up-secret"}}`)
	}))
	defer upstream.Close()
	upstreamHost = strings.TrimPrefix(upstream.URL, "http://")

	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "leak-model", "raw-secret-upstream-v9")
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"leak-model","max_tokens":999999,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	body := rec.Body.String()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body=%s)", rec.Code, body)
	}
	for _, leak := range []string{"raw-secret-upstream-v9", upstreamHost, "sk-up-secret"} {
		if strings.Contains(body, leak) {
			t.Fatalf("upstream detail %q leaked to client: %s", leak, body)
		}
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != "upstream_invalid_request" {
		t.Fatalf("expected RelayMux envelope code=upstream_invalid_request, got err=%v body=%s", err, body)
	}
	if !strings.Contains(env.Error.Message, "max_tokens too large") || !strings.Contains(env.Error.Message, "leak-model") {
		t.Fatalf("actionable upstream hint lost or model not restored: %q", env.Error.Message)
	}
}

func mustUserIDForKey(t *testing.T, srv *Server, rawKey string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	req.Header.Set("Authorization", "Bearer "+rawKey)
	ac, err := srv.auth.AuthenticateAPIKey(context.Background(), req)
	if err != nil {
		t.Fatalf("AuthenticateAPIKey: %v", err)
	}
	return ac.User.ID
}
