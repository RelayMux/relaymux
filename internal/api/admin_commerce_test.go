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

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestCommerceAdminSettings(t *testing.T) {
	srv, st := openM1TestServer(t)
	pass := rand.Text() + "1z!"
	user, err := srv.AuthService().CreateUser(t.Context(), "commerce@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := srv.AuthService().Login(t.Context(), user.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/admin/settings"
	const input = `{"base_currency":"USD","margin_floor_bps":150,"sync_fx":false,"revision":0}`
	call := func(method, url, body string, cookie, csrf bool, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if cookie {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		}
		if csrf {
			req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d %s", method, url, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	call("GET", path, "", false, false, 401)
	call("POST", "/api/v1/admin/fx/sync", "", true, false, 403)
	call("PUT", path, input, true, false, 403)
	call("PUT", path, input+" {}", true, true, 400)
	call("PUT", path, strings.Replace(input, "USD", "foo", 1), true, true, 400)
	call("PUT", path, input, true, true, 200)
	call("PUT", path, input, true, true, 409)
	var out struct {
		Settings domain.CommerceSettings `json:"settings"`
		FX       string                  `json:"fx_status"`
	}
	if err = json.Unmarshal([]byte(call("GET", path, "", true, false, 200)), &out); err != nil || out.Settings.Revision != 1 || out.Settings.BaseCurrency != domain.USD || out.FX != "missing" {
		t.Fatal(out, err)
	}
	for range 2 {
		call("POST", "/api/v1/admin/users/"+user.ID+"/adjust", `{"delta_micro":123,"idempotency_key":"test-adjust"}`, true, true, 200)
	}
	call("GET", "/api/v1/admin/audit-logs?limit=201", "", true, false, 400)
	if result := call("GET", "/api/v1/admin/audit-logs", "", true, false, 200); !strings.Contains(result, "settings.update") {
		t.Fatal(result)
	}
	logs, err := st.ListAuditLogs(t.Context(), 50)
	if err != nil || len(logs) != 2 || logs[0].ActorID != user.ID {
		t.Fatal(logs, err)
	}
}

func TestAdminPricePublicationAndDispatch(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	pass := rand.Text() + "A2!"
	u, err := srv.AuthService().CreateUser(ctx, "ops@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, sess, err := srv.AuthService().Login(ctx, u.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any, want int) string {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/v1/admin/"+path, strings.NewReader(string(data)))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, sess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	cfg := domain.CommerceSettings{BaseCurrency: domain.CNY}
	call("PUT", "settings", cfg, 200)
	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":10,"completion_tokens":1}}`); err != nil {
			t.Error(err)
		}
	}))
	defer up.Close()
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "test", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, APIKey: rand.Text(), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	m := domain.Model{ID: "test", BillingMode: domain.BillingPerCall, FixedMicro: 5_000_000, Enabled: true}
	call("POST", "models", m, 200)
	call("POST", "models", m, 409)
	route := domain.ModelRoute{ProviderID: p.ID, UpstreamModel: "example", Enabled: true}
	path := "models/test/routes"
	call("POST", path, route, 400)
	route.CostSpecJSON = `{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":800000}]}]}`
	call("POST", path, route, 409)
	route.CostSpecJSON = strings.Replace(route.CostSpecJSON, "800000", "500000", 1)
	if err = json.Unmarshal([]byte(call("POST", path, route, 201)), &route); err != nil {
		t.Fatal(err)
	}
	if route.CostRevision != 1 {
		t.Fatal(route)
	}
	trial := call("POST", "models/test/simulate", map[string]any{"usage": map[string]int{"calls": 1}}, 200)
	if !strings.Contains(trial, `"profit_micro":1400000`) || !strings.Contains(trial, `"total_micro":5000000`) {
		t.Fatal(trial)
	}
	m.RetailRevision = 1
	m.FixedMicro = 3_000_000
	call("PUT", "models/test", m, 409)
	buyer, err := srv.AuthService().CreateUser(ctx, "buyer@example.test", rand.Text()+"A1!", domain.RoleUser, 20_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.AuthService().CreateAPIKey(ctx, buyer.ID, "k", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"test","messages":[{"role":"user","content":"hello"}]}`))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("dispatch %d: %s", w.Code, w.Body.String())
		}
	}
	send(200)
	cfg.Revision = 1
	cfg.MarginFloorBPS = 3000
	call("PUT", "settings", cfg, 200)
	send(503)
	if hits.Load() != 1 {
		t.Fatalf("blocked route received %d hits", hits.Load())
	}
	route.AllowLossyFailover = true
	call("PUT", "routes/"+route.ID, route, 200)
	call("PUT", "routes/"+route.ID, route, 409)
	send(200)
	entries, err := st.ListUsageRecords(ctx, buyer.ID, 5)
	if err != nil || len(entries) != 2 || entries[0].ChargeMicro != 5000000 || !strings.Contains(string(entries[0].LineItems), `"amount_micro":5000000`) {
		t.Fatal(entries, err)
	}
	audits := call("GET", "audit-logs", nil, 200)
	if !strings.Contains(audits, `"allow_lossy_failover":true`) {
		t.Fatal(audits)
	}

	// Verify 30-day margin analytics aggregates metered revenue/cost and monthly contract ROI once per period.
	pMonthly, err := st.CreateProvider(ctx, domain.Provider{Name: "monthly-pool", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, APIKey: rand.Text(), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	m2 := domain.Model{ID: "monthly-test", BillingMode: domain.BillingPerCall, FixedMicro: 5_000_000, Enabled: true}
	call("POST", "models", m2, 200)
	call("POST", "models/monthly-test/routes", domain.ModelRoute{
		ProviderID:    pMonthly.ID,
		UpstreamModel: "m-up",
		CostSpecJSON:  `{"v":1,"currency":"CNY","monthly_fee_micro":2000000}`,
		Enabled:       true,
	}, 201)
	reqM := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"monthly-test","messages":[{"role":"user","content":"hi"}]}`))
	reqM.Header.Set("Authorization", "Bearer "+key)
	wM := httptest.NewRecorder()
	srv.ServeHTTP(wM, reqM)
	if wM.Code != 200 {
		t.Fatalf("monthly dispatch failed: %d %s", wM.Code, wM.Body.String())
	}

	var analytics domain.MarginAnalytics
	rawAnalytics := call("GET", "analytics/margin?days=30", nil, 200)
	if err := json.Unmarshal([]byte(rawAnalytics), &analytics); err != nil {
		t.Fatal(err)
	}
	if analytics.Days != 30 || analytics.BaseCurrency != domain.CNY || analytics.GrossRevenueMicro != 15_000_000 {
		t.Fatalf("unexpected analytics totals: %+v", analytics)
	}
	// 2 metered calls (2 * 3,600,000 = 7,200,000) + 1 monthly fee (2,000,000 accounted once) = 9,200,000.
	if analytics.MeteredCostMicro != 7_200_000 || analytics.MonthlyContractCostMicro != 2_000_000 || analytics.UpstreamCostMicro != 9_200_000 {
		t.Fatalf("unexpected cost breakdown: %+v", analytics)
	}
	var foundMonthly bool
	for _, row := range analytics.Providers {
		if row.ProviderID == pMonthly.ID {
			foundMonthly = true
			if row.ROIBPS == nil || *row.ROIBPS != 25000 {
				t.Fatalf("expected 2.5x (25000 bps) ROI for monthly pool, got %+v", row)
			}
		}
	}
	if !foundMonthly {
		t.Fatalf("expected monthly provider row in analytics: %+v", analytics.Providers)
	}
}
