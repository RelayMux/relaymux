package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/guardrails"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
)

type keywordTestHook struct {
	blockWord string
}

func (k keywordTestHook) Pre(_ context.Context, req protocol.CanonicalRequest) (guardrails.Verdict, error) {
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			if strings.Contains(strings.ToLower(p.Text), k.blockWord) {
				return guardrails.Verdict{Allowed: false, Category: "test", Reason: "blocked input"}, nil
			}
		}
	}
	return guardrails.Verdict{Allowed: true}, nil
}

func (k keywordTestHook) Post(_ context.Context, resp protocol.CanonicalResponse) (guardrails.Verdict, error) {
	for _, p := range resp.Parts {
		if strings.Contains(strings.ToLower(p.Text), k.blockWord) {
			return guardrails.Verdict{Allowed: false, Category: "test", Reason: "blocked output"}, nil
		}
	}
	return guardrails.Verdict{Allowed: true}, nil
}

func TestM2PaymentWebhookAndGuardrailsHTTP(t *testing.T) {
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, nil, "test-m2-5", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithGuardrailsHook(keywordTestHook{blockWord: "forbidden"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	adminPass := rand.Text() + "A1!"
	admin, _ := srv.AuthService().CreateUser(ctx, "pay-admin@example.test", adminPass, domain.RoleAdmin, 0)
	_, adminTok, adminSess, _ := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")

	userPass := rand.Text() + "U1!"
	user, _ := srv.AuthService().CreateUser(ctx, "pay-user@example.test", userPass, domain.RoleUser, 5_000_000)
	_, userTok, userSess, _ := srv.AuthService().Login(ctx, user.Email, userPass, "127.0.0.1", "test")

	const secret = "whsec_http_test"
	paymuxMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req payment.CheckoutRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payment.CheckoutResponse{
			CheckoutURL: "https://checkout.example.test/" + req.OrderID,
			ProviderRef: "pmx_ref_" + req.OrderID,
		})
	}))
	defer paymuxMock.Close()

	call := func(tok, csrf, method, url string, body any, want int) string {
		t.Helper()
		raw := ""
		if body != nil {
			b, _ := json.Marshal(body)
			raw = string(b)
		}
		req := httptest.NewRequest(method, url, strings.NewReader(raw))
		if tok != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tok})
		}
		if csrf != "" {
			req.Header.Set(auth.CSRFHeaderName, csrf)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, url, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	// Configure commerce + paymux + guardrails (enforce).
	call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/settings", map[string]any{
		"revision":         0,
		"base_currency":    "USD",
		"margin_floor_bps": 0,
		"sync_fx":          false,
		"paymux":           map[string]any{"enabled": true, "endpoint": paymuxMock.URL, "secret": secret},
		"guardrails":       map[string]any{"mode": "enforce", "failure_policy": "fail_open"},
	}, 200)

	// Verify GET /api/v1/admin/settings masks secret.
	gotSettings := call(adminTok, "", "GET", "/api/v1/admin/settings", nil, 200)
	if strings.Contains(gotSettings, secret) || !strings.Contains(gotSettings, `"has_secret":true`) {
		t.Fatalf("settings leaked secret or missing has_secret: %s", gotSettings)
	}

	// Portal creates topup order -> returns checkout_url and NEVER leaks provider_ref!
	ordJSON := call(userTok, userSess.CSRFToken, "POST", "/api/v1/portal/orders", map[string]any{
		"kind":         "topup",
		"amount_micro": 10_000_000,
		"return_url":   "https://portal.example.test/billing",
	}, 201)
	if strings.Contains(ordJSON, "provider_ref") || !strings.Contains(ordJSON, "checkout.example.test") {
		t.Fatalf("unexpected portal order response: %s", ordJSON)
	}
	var ord struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(ordJSON), &ord)

	// Unsigned webhook rejected 401.
	whBody, _ := json.Marshal(domain.PaymentWebhookPayload{
		EventID: "ev_http_1", OrderID: ord.ID, Status: "paid", AmountMicro: 10_000_000, Currency: domain.USD, ProviderRef: "pmx_1",
	})
	reqBad := httptest.NewRequest("POST", "/api/v1/payments/paymux/webhook", strings.NewReader(string(whBody)))
	wBad := httptest.NewRecorder()
	srv.ServeHTTP(wBad, reqBad)
	if wBad.Code != 401 {
		t.Fatalf("expected 401 unsigned webhook, got %d", wBad.Code)
	}

	// Signed webhook credits balance; replay is 200 idempotent no-op.
	ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
	sig := payment.SignPayload(secret, ts, whBody)
	for i := 0; i < 2; i++ {
		reqOK := httptest.NewRequest("POST", "/api/v1/payments/paymux/webhook", strings.NewReader(string(whBody)))
		reqOK.Header.Set(payment.HeaderEventID, "ev_http_1")
		reqOK.Header.Set(payment.HeaderTimestamp, ts)
		reqOK.Header.Set(payment.HeaderSignature, sig)
		wOK := httptest.NewRecorder()
		srv.ServeHTTP(wOK, reqOK)
		if wOK.Code != 200 {
			t.Fatalf("signed webhook %d failed: %d %s", i, wOK.Code, wOK.Body.String())
		}
	}
	uAfter, _ := st.GetUserByID(ctx, user.ID)
	if uAfter.BalanceMicro != 15_000_000 {
		t.Fatalf("expected 15M balance after single credit, got %d", uAfter.BalanceMicro)
	}

	// Verify Guardrails Pre & Post enforcement on data plane!
	var upstreamRespText string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"`+upstreamRespText+`"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer up.Close()
	prov, _ := st.CreateProvider(ctx, domain.Provider{Name: "gr-prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, APIKey: "k", Enabled: true})
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models", domain.Model{
		ID: "gr-model", BillingMode: domain.BillingPerCall, FixedMicro: 1_000_000, Enabled: true,
	}, 200)
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models/gr-model/routes", domain.ModelRoute{
		ProviderID: prov.ID, UpstreamModel: "gr-up",
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`,
		Enabled:      true,
	}, 201)
	_, rawKey, _ := srv.AuthService().CreateAPIKey(ctx, user.ID, "gr-key", []string{"*"}, nil, nil, nil)

	send := func(prompt string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gr-model","messages":[{"role":"user","content":"`+prompt+`"}]}`))
		req.Header.Set("Authorization", "Bearer "+rawKey)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// Pre-block returns 400 content_blocked before holding funds.
	wPre := send("this contains forbidden phrase")
	if wPre.Code != 400 || !strings.Contains(wPre.Body.String(), "content_blocked") {
		t.Fatalf("expected 400 Pre block, got %d %s", wPre.Code, wPre.Body.String())
	}

	// Post-block returns 400 content_blocked when upstream emits forbidden word.
	upstreamRespText = "upstream said forbidden word"
	wPost := send("safe prompt")
	if wPost.Code != 400 || !strings.Contains(wPost.Body.String(), "content_blocked") {
		t.Fatalf("expected 400 Post block, got %d %s", wPost.Code, wPost.Body.String())
	}

	// Clean prompt & response succeeds 200!
	upstreamRespText = "all clean"
	wClean := send("safe prompt")
	if wClean.Code != 200 {
		t.Fatalf("expected 200 clean response, got %d %s", wClean.Code, wClean.Body.String())
	}
}
