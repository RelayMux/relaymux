package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM13StorefrontPlansToggle(t *testing.T) {
	srv, _, admin := m5NewAdminCaller(t)
	const settings = "/api/v1/admin/settings"
	admin.do(http.MethodPut, settings, `{"revision":0,"base_currency":"CNY","margin_floor_bps":0,"sync_fx":false}`, http.StatusOK)
	const planName = "M13 discovery fixture"
	admin.do(http.MethodPost, "/api/v1/admin/plans",
		`{"name":"`+planName+`","price_micro":1000000,"duration_days":30,"quota_5h_micro":1000000}`, http.StatusCreated)

	callMCP := func(method, params string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `"` + params + `}`
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP %s: %d %s", method, rec.Code, rec.Body.String())
		}
		var response any
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		walkJSONKeys(t, "/mcp", response, "$")
		return rec.Body.String()
	}
	assertDiscovery := func(enabled bool) {
		t.Helper()
		rec := m6PublicGET(t, srv, "/api/v1/public/plans")
		var plans storefrontPlansView
		if err := json.Unmarshal(rec.Body.Bytes(), &plans); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" ||
			plans.Currency != domain.CNY || plans.PlansEnabled != enabled || plans.Plans == nil ||
			(len(plans.Plans) > 0) != enabled {
			t.Fatalf("enabled=%v, public plans: %d %s", enabled, rec.Code, rec.Body.String())
		}
		llms := m6PublicGET(t, srv, "/llms.txt")
		if llms.Code != http.StatusOK || strings.Contains(llms.Body.String(), "## Subscription Plans") != enabled ||
			strings.Contains(llms.Body.String(), planName) != enabled {
			t.Fatalf("enabled=%v, unexpected llms.txt plan visibility", enabled)
		}
		tools := callMCP("tools/list", "")
		if !strings.Contains(tools, `"name":"list_models"`) || strings.Contains(tools, `"name":"list_plans"`) != enabled {
			t.Fatalf("enabled=%v, MCP tools: %s", enabled, tools)
		}
		list := callMCP("tools/call", `,"params":{"name":"list_plans"}`)
		var rpc struct {
			Result struct {
				Structured struct {
					Plans        []domain.SubscriptionPlan `json:"plans"`
					PlansEnabled bool                      `json:"plans_enabled"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(list), &rpc); err != nil {
			t.Fatal(err)
		}
		payload := rpc.Result.Structured
		if payload.PlansEnabled != enabled || payload.Plans == nil || (len(payload.Plans) > 0) != enabled ||
			strings.Contains(list, planName) != enabled {
			t.Fatalf("enabled=%v, MCP plans: %s", enabled, list)
		}
	}

	assertDiscovery(true)
	admin.do(http.MethodPut, settings, `{"console_config":{"portal_modules":{"plans":false}}}`, http.StatusOK)
	assertDiscovery(false)
	admin.do(http.MethodPut, settings, `{"console_config":{"portal_modules":{"plans":true}}}`, http.StatusOK)
	assertDiscovery(true)
}

func TestM13FooterLinksValidationAndAtomicRollback(t *testing.T) {
	srv, st, admin := m5NewAdminCaller(t)
	const settings = "/api/v1/admin/settings"
	admin.do(http.MethodPut, settings, `{"revision":0,"base_currency":"CNY","margin_floor_bps":100,"sync_fx":false}`, http.StatusOK)
	const links = `{"terms_url":" https://legal.example.test/terms ","privacy_url":"https://legal.example.test/privacy","support_url":"http://support.example.test/help?lang=zh","community_url":"https://community.example.test/"}`
	putLinks := func(value string) {
		t.Helper()
		admin.do(http.MethodPut, settings, `{"console_config":{"footer_links":`+value+`}}`, http.StatusOK)
	}
	public := func() domain.FooterLinksConfig {
		t.Helper()
		res := m6PublicGET(t, srv, "/api/v1/public/console-config")
		var cfg struct {
			FooterLinks *domain.FooterLinksConfig `json:"footer_links"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &cfg); err != nil || res.Code != http.StatusOK || cfg.FooterLinks == nil {
			t.Fatalf("expected public footer links object: %d %s", res.Code, res.Body.String())
		}
		return *cfg.FooterLinks
	}
	putLinks(links)
	want := domain.FooterLinksConfig{
		TermsURL: "https://legal.example.test/terms", PrivacyURL: "https://legal.example.test/privacy",
		SupportURL: "http://support.example.test/help?lang=zh", CommunityURL: "https://community.example.test/",
	}
	admin.do(http.MethodPut, settings, `{"console_config":{"registration_enabled":true}}`, http.StatusOK)
	if got := public(); got != want {
		t.Fatalf("footer links after omitted patch: %+v", got)
	}

	for _, tc := range []struct{ name, url string }{
		{"scheme", "javascript:alert(1)"},
		{"missing host", "https:///help"},
		{"credentials", "https://user:pass@legal.example.test/terms"},
		{"sensitive query", "https://legal.example.test/?%61pi_key=private-fixture"},
		{"invalid query", "https://legal.example.test/?q=%ZZ"},
		{"whitespace", "https://legal.example.test/a b"},
		{"control", "https://legal.example.test/help\t"},
		{"markup", "https://legal.example.test/<a>"},
		{"backslash", "https://legal.example.test/\\a"},
		{"byte limit", "https://legal.example.test/" + strings.Repeat("界", 170)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"commerce":{"revision":1,"margin_floor_bps":500},"console_config":{"registration_enabled":false,"portal_modules":{"plans":false},"footer_links":{"terms_url":` + m5JSON(t, tc.url) + `}}}`
			admin.do(http.MethodPut, settings, body, http.StatusBadRequest)
			commerce, err := st.CommerceSettings(t.Context())
			if err != nil || commerce.Revision != 1 || commerce.MarginFloorBPS != 100 {
				t.Fatalf("commerce changed after rejected link: %+v, %v", commerce, err)
			}
			cfg, err := st.ConsoleConfig(t.Context())
			if err != nil || !cfg.RegistrationEnabled || !cfg.PortalModules.Plans || cfg.FooterLinksValue() != want {
				t.Fatalf("console config changed after rejected link: %+v, %v", cfg, err)
			}
		})
	}

	for _, clearing := range []string{`{}`, `""`, `{"terms_url":"","privacy_url":"","support_url":"","community_url":""}`} {
		putLinks(links)
		putLinks(clearing)
		if got := public(); got != (domain.FooterLinksConfig{}) {
			t.Fatalf("footer links after %s: %+v", clearing, got)
		}
	}
}

func TestM14RedeemPurchaseURLValidationAndAtomicRollback(t *testing.T) {
	_, st, admin := m5NewAdminCaller(t)
	const settings = "/api/v1/admin/settings"
	const purchaseURL = "https://codes.example.test/buy"
	admin.do(http.MethodPut, settings, `{"revision":0,"base_currency":"CNY","margin_floor_bps":100,"sync_fx":false,"console_config":{"registration_enabled":true,"redeem_purchase_url":`+m5JSON(t, purchaseURL)+`}}`, http.StatusOK)
	for _, tc := range []struct{ name, url string }{
		{"scheme", "javascript:alert(1)"},
		{"credentials", "https://name:pass@codes.example.test/buy"},
		{"sensitive query", "https://codes.example.test/?%61pi_key=private-fixture"},
		{"control at edge", "https://codes.example.test/buy\t"},
		{"byte limit", "https://codes.example.test/" + strings.Repeat("界", 170)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := admin
			caller.t = t
			body := `{"commerce":{"revision":1,"margin_floor_bps":500},"console_config":{"registration_enabled":false,"portal_modules":{"plans":false},"redeem_purchase_url":` + m5JSON(t, tc.url) + `}}`
			raw := caller.do(http.MethodPut, settings, body, http.StatusBadRequest)
			if !strings.Contains(raw, "redeem_purchase_url") {
				t.Fatal("rejection did not identify redeem_purchase_url")
			}
			commerce, err := st.CommerceSettings(t.Context())
			if err != nil || commerce.Revision != 1 || commerce.MarginFloorBPS != 100 {
				t.Fatalf("commerce changed after rejected redeem link: %+v, %v", commerce, err)
			}
			raw = caller.do(http.MethodGet, settings, "", http.StatusOK)
			var snap domain.SettingsSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err != nil || !snap.ConsoleConfig.RegistrationEnabled ||
				!snap.ConsoleConfig.PortalModules.Plans || snap.ConsoleConfig.RedeemPurchaseURL != purchaseURL {
				t.Fatalf("console settings changed after rejected redeem link: %+v, %v", snap.ConsoleConfig, err)
			}
		})
	}
}
