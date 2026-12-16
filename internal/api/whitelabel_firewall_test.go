package api

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/payment"
)

var forbiddenWhiteLabelKeyRe = regexp.MustCompile(`(?i)(provider|upstream|cost|route|proxy|margin)`)

func walkJSONKeys(t *testing.T, endpoint string, v any, path string) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			full := path + "." + k
			if forbiddenWhiteLabelKeyRe.MatchString(k) {
				t.Errorf("white-label JSON firewall violation on %s: forbidden key %q at %s", endpoint, k, full)
			}
			walkJSONKeys(t, endpoint, val, full)
		}
	case []any:
		for i, item := range x {
			walkJSONKeys(t, endpoint, item, path+"["+string(rune('0'+i%10))+"]")
		}
	}
}

func TestWhiteLabelJSONFirewallAndAdminTOTP(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "wl-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	userPass := rand.Text() + "U1!"
	customer, err := srv.AuthService().CreateUser(ctx, "wl-user@example.test", userPass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, userTok, userSess, err := srv.AuthService().Login(ctx, customer.Email, userPass, "127.0.0.1", "test")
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

	// 1. Seed secret upstream provider, paymux checkout, model, route, plan, subscription, usage, and order.
	const secretSupplierName = "SECRET-UPSTREAM-VENDOR-99"
	const secretUpstreamModel = "internal-upstream-model-x"
	const secretProviderRef = "pmx_internal_ref_777"

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer up.Close()

	pm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req payment.CheckoutRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payment.CheckoutResponse{
			CheckoutURL: "https://checkout.example.test/" + req.OrderID,
			ProviderRef: secretProviderRef,
		})
	}))
	defer pm.Close()

	call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/settings", map[string]any{
		"revision":         0,
		"base_currency":    "CNY",
		"margin_floor_bps": 0,
		"sync_fx":          false,
		"paymux":           map[string]any{"enabled": true, "endpoint": pm.URL, "secret": "whsec_wl"},
	}, 200)

	prov, _ := st.CreateProvider(ctx, domain.Provider{
		Name: secretSupplierName, ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, APIKey: "sk-vendor", Enabled: true,
	})
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models", domain.Model{
		ID: "wl-model", DisplayName: "WL Model", BillingMode: domain.BillingPerCall, FixedMicro: 2_000_000, VisibleInStorefront: true, Enabled: true,
	}, 200)
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models/wl-model/routes", domain.ModelRoute{
		ProviderID: prov.ID, UpstreamModel: secretUpstreamModel,
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`,
		Enabled:      true,
	}, 201)

	var plan domain.SubscriptionPlan
	rawPlan := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/plans", map[string]any{
		"name": "Pro", "price_micro": 10_000_000, "duration_days": 30, "quota_5h_micro": 5_000_000, "model_scope": []string{"*"},
	}, 201)
	_ = json.Unmarshal([]byte(rawPlan), &plan)
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/users/"+customer.ID+"/subscriptions", map[string]any{"plan_id": plan.ID}, 201)

	// Create portal key + run an inference call to populate usage_records + create wallet redeem batch.
	keyRespRaw := call(userTok, userSess.CSRFToken, "POST", "/api/v1/portal/keys", map[string]any{"name": "portal-key", "budget_micro": 5_000_000}, 201)
	var keyResp struct {
		Key    domain.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	_ = json.Unmarshal([]byte(keyRespRaw), &keyResp)

	infReq := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"wl-model","messages":[{"role":"user","content":"hi"}]}`))
	infReq.Header.Set("Authorization", "Bearer "+keyResp.Secret)
	infW := httptest.NewRecorder()
	srv.ServeHTTP(infW, infReq)
	if infW.Code != 200 {
		t.Fatalf("inference failed: %d %s", infW.Code, infW.Body.String())
	}

	var batch domain.RedeemBatchCreated
	_ = json.Unmarshal([]byte(call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/redeem-batches", map[string]any{
		"kind": "wallet", "amount_micro": 1_000_000, "code_count": 1,
	}, 201)), &batch)

	// 2. Hit EVERY /api/v1/public/* and /api/v1/portal/* endpoint and enforce the White-Label JSON Firewall!
	endpoints := []struct {
		tok, csrf, method, url string
		body                   any
		want                   int
	}{
		{"", "", "GET", "/api/v1/public/models", nil, 200},
		{"", "", "GET", "/api/v1/public/plans", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/overview", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/keys", nil, 200},
		{userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/keys/" + keyResp.Key.ID, map[string]any{"name": "renamed-key", "budget_micro": 8_000_000}, 200},
		{userTok, "", "GET", "/api/v1/portal/usage?days=30", nil, 200},
		{userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/subscription/wallet-opt-in", map[string]any{"wallet_opt_in": true}, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/redeem", map[string]any{"code": batch.Codes[0]}, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/orders", map[string]any{"kind": "topup", "amount_micro": 3_000_000}, 201},
		{userTok, "", "GET", "/api/v1/portal/orders", nil, 200},
		{userTok, userSess.CSRFToken, "DELETE", "/api/v1/portal/keys/" + keyResp.Key.ID, nil, 200},
	}

	for _, ep := range endpoints {
		raw := call(ep.tok, ep.csrf, ep.method, ep.url, ep.body, ep.want)
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("%s invalid json: %v", ep.url, err)
		}
		walkJSONKeys(t, ep.method+" "+ep.url, decoded, "$")
		for _, leaked := range []string{secretSupplierName, secretUpstreamModel, secretProviderRef} {
			if strings.Contains(raw, leaked) {
				t.Errorf("white-label value leak on %s %s: leaked %q", ep.method, ep.url, leaked)
			}
		}
	}

	// 3. Verify Admin TOTP 2FA lifecycle (setup -> enable -> enforce on login -> disable).
	var totpSetup struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauth_uri"`
	}
	_ = json.Unmarshal([]byte(call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/setup", nil, 200)), &totpSetup)
	if totpSetup.Secret == "" || !strings.HasPrefix(totpSetup.OTPAuthURI, "otpauth://totp/") {
		t.Fatalf("invalid totp setup response: %+v", totpSetup)
	}
	code, err := auth.GenerateTOTPCode(totpSetup.Secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// Wrong code must fail enable.
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/enable", map[string]any{"code": "000000"}, 401)
	// Valid code enables 2FA.
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/enable", map[string]any{"code": code}, 200)

	// Login without TOTP fails 401 totp_required; wrong TOTP fails 401 invalid_totp; valid TOTP succeeds 200.
	noCodeResp := call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass}, 401)
	if !strings.Contains(noCodeResp, "totp_required") {
		t.Fatalf("expected totp_required, got %s", noCodeResp)
	}
	badCodeResp := call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass, "totp_code": "123456"}, 401)
	if !strings.Contains(badCodeResp, "invalid_totp") {
		t.Fatalf("expected invalid_totp, got %s", badCodeResp)
	}
	code2, _ := auth.GenerateTOTPCode(totpSetup.Secret, time.Now().UTC())
	call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass, "totp_code": code2}, 200)

	// Disable TOTP and verify password-only login works again.
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/disable", map[string]any{"code": code2}, 200)
	call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass}, 200)
}
