package api

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM2SubscriptionsRedeemAndKeyBudgetHTTP(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "sub-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	userPass := rand.Text() + "U1!"
	buyer, err := srv.AuthService().CreateUser(ctx, "sub-buyer@example.test", userPass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, userTok, userSess, err := srv.AuthService().Login(ctx, buyer.Email, userPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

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

	call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/settings", domain.CommerceSettings{BaseCurrency: domain.CNY}, 200)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer up.Close()

	prov, _ := st.CreateProvider(ctx, domain.Provider{Name: "sub-prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, APIKey: "k", Enabled: true})
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models", domain.Model{
		ID: "sub-model", BillingMode: domain.BillingPerCall, FixedMicro: 3_000_000, Enabled: true,
	}, 200)
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models/sub-model/routes", domain.ModelRoute{
		ProviderID: prov.ID, UpstreamModel: "sub-up",
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":1000000}]}]}`,
		Enabled:      true,
	}, 201)

	// 1. Create plan (5h quota = 4,000,000 -> enough for 1 call of 3,000,000, not 2).
	var plan domain.SubscriptionPlan
	rawPlan := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/plans", map[string]any{
		"name":           "Starter",
		"price_micro":    19_000_000,
		"duration_days":  30,
		"quota_5h_micro": 4_000_000,
		"quota_7d_micro": 20_000_000,
		"model_scope":    []string{"*"},
	}, 201)
	if err := json.Unmarshal([]byte(rawPlan), &plan); err != nil || plan.Revision != 1 {
		t.Fatalf("unexpected plan: %+v %v", plan, err)
	}

	// 2. Create plan redeem batch and redeem via portal!
	var batch domain.RedeemBatchCreated
	rawBatch := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/redeem-batches", map[string]any{
		"kind":       "plan",
		"plan_id":    plan.ID,
		"code_count": 2,
	}, 201)
	if err := json.Unmarshal([]byte(rawBatch), &batch); err != nil || len(batch.Codes) != 2 {
		t.Fatalf("unexpected batch: %+v %v", batch, err)
	}
	// Update plan to revision 2 BEFORE redeeming -> code must remain pinned to revision 1!
	call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/plans/"+plan.ID, map[string]any{
		"revision":       1,
		"name":           "Starter V2",
		"price_micro":    29_000_000,
		"duration_days":  30,
		"quota_5h_micro": 99_000_000,
		"model_scope":    []string{"*"},
	}, 200)

	call(userTok, userSess.CSRFToken, "POST", "/api/v1/portal/redeem", map[string]any{"code": batch.Codes[0]}, 200)
	// Re-redeem returns uniform 400 invalid_redeem_code.
	call(userTok, userSess.CSRFToken, "POST", "/api/v1/portal/redeem", map[string]any{"code": batch.Codes[0]}, 400)

	// 3. Issue API key with budget = 7,000,000 (covers 2 calls total: 1 subscription + 1 wallet fallback, blocks 3rd!).
	var keyResp struct {
		Key    domain.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	rawKey := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/keys", map[string]any{
		"user_id":      buyer.ID,
		"name":         "budget-key",
		"budget_micro": 7_000_000,
	}, 201)
	if err := json.Unmarshal([]byte(rawKey), &keyResp); err != nil || keyResp.Secret == "" {
		t.Fatalf("unexpected key resp: %s", rawKey)
	}

	invoke := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"sub-model","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+keyResp.Secret)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	// Call 1: funded by subscription (pinned rev 1: 5h=4M), zero wallet debit.
	w1 := invoke()
	if w1.Code != 200 || w1.Header().Get("X-RelayMux-Funding-Source") != "subscription" {
		t.Fatalf("call 1 expected subscription 200, got %d hdr=%q body=%s", w1.Code, w1.Header().Get("X-RelayMux-Funding-Source"), w1.Body.String())
	}
	u1, _ := st.GetUserByID(ctx, buyer.ID)
	if u1.BalanceMicro != 10_000_000 {
		t.Fatalf("wallet should be untouched on subscription call, got %d", u1.BalanceMicro)
	}

	// Call 2: 5h remaining is 1M < 3M, wallet_opt_in=false -> rejected 429 with Retry-After!
	w2 := invoke()
	if w2.Code != 429 || w2.Header().Get("X-RelayMux-Limiting-Window") != "5h" {
		t.Fatalf("call 2 expected 429 5h quota exceeded, got %d hdr=%v body=%s", w2.Code, w2.Header(), w2.Body.String())
	}

	// Enable wallet_opt_in via portal -> Call 3 falls back cleanly to wallet with disclosure header!
	call(userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/subscription/wallet-opt-in", map[string]any{"wallet_opt_in": true}, 200)
	w3 := invoke()
	if w3.Code != 200 || w3.Header().Get("X-RelayMux-Funding-Source") != "wallet" || w3.Header().Get("X-RelayMux-Billing-Notice") != "subscription_overage_wallet" {
		t.Fatalf("call 3 expected wallet fallback 200, got %d hdr=%v body=%s", w3.Code, w3.Header(), w3.Body.String())
	}
	u3, _ := st.GetUserByID(ctx, buyer.ID)
	if u3.BalanceMicro != 7_000_000 {
		t.Fatalf("expected 3M wallet debit -> 7M remaining, got %d", u3.BalanceMicro)
	}

	// Call 4: key spent is 6M (3M sub + 3M wallet), remaining key budget is 1M < 3M -> blocked 402 api_key_budget_exceeded!
	w4 := invoke()
	if w4.Code != 402 || !strings.Contains(w4.Body.String(), "api_key_budget_exceeded") {
		t.Fatalf("call 4 expected 402 api_key_budget_exceeded, got %d body=%s", w4.Code, w4.Body.String())
	}
}
