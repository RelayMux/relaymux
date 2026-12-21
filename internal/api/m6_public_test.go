package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/RelayMux/relaymux/internal/domain"
)

func m6SeedAPIUsage(t *testing.T, srv *Server, requestID, modelID string, at time.Time, status int, errorCode string, durationMs, outputTokens int64) {
	t.Helper()
	st := srv.fullStore
	_, err := st.SQLDB().ExecContext(t.Context(), `
		INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id, output_tokens, duration_ms, status_code, error_code, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, requestID, "user_api_metrics", "key_api_metrics", modelID, outputTokens, durationMs, status, errorCode, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatalf("seed API usage %s: %v", requestID, err)
	}
}

func m6PublicGET(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	srv.ServeHTTP(rec, req)
	return rec
}

func TestM6PublicMetricsAPIAnonymized24h(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	upsert := func(id string, sortOrder int, enabled, visible bool) {
		t.Helper()
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: id, DisplayName: id, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: enabled,
			VisibleInStorefront: visible, SortOrder: sortOrder,
		}); err != nil {
			t.Fatalf("upsert model %s: %v", id, err)
		}
	}
	upsert("m_api_hidden", 1, true, false)
	upsert("m_api_disabled", 2, false, true)
	upsert("m_api_visible", 10, true, true)
	upsert("m_api_none", 20, true, true)

	base := time.Now().UTC()
	m6SeedAPIUsage(t, srv, "api_ok", "m_api_visible", base.Add(-30*time.Minute), 200, "", 1000, 100)
	m6SeedAPIUsage(t, srv, "api_err", "m_api_visible", base.Add(-90*time.Minute), 502, "", 3000, 0)
	m6SeedAPIUsage(t, srv, "api_old", "m_api_visible", base.Add(-25*time.Hour), 200, "", 9999, 9999)
	m6SeedAPIUsage(t, srv, "api_hidden", "m_api_hidden", base.Add(-10*time.Minute), 200, "", 100, 999)
	m6SeedAPIUsage(t, srv, "api_disabled", "m_api_disabled", base.Add(-10*time.Minute), 200, "", 100, 999)

	rec := m6PublicGET(t, srv, "/api/v1/public/models/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("public metrics status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q, want no-store", got)
	}
	raw := rec.Body.String()
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &top); err != nil {
		t.Fatalf("decode metrics top-level: %v body=%s", err, raw)
	}
	if len(top) != 1 || top["data"] == nil {
		t.Fatalf("metrics response must only expose data: %s", raw)
	}

	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(top["data"], &rows); err != nil {
		t.Fatalf("decode metrics data: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("metrics rows=%d want 2 body=%s", len(rows), raw)
	}
	allowedKeys := map[string]bool{
		"id": true, "success_rate_bps": true, "avg_latency_ms": true, "avg_tps": true, "sparkline_24h": true,
	}
	for i, row := range rows {
		if len(row) != len(allowedKeys) {
			t.Fatalf("row %d has unexpected key set: %s", i, raw)
		}
		for k := range row {
			if !allowedKeys[k] {
				t.Fatalf("row %d leaked forbidden key %q", i, k)
			}
		}
	}
	for _, forbidden := range []string{
		`"requests"`, `"count"`, `"provider"`, `"route"`, `"cost"`, `"supplier"`, `"upstream"`,
		`"storage_key"`, `"webhook_url"`, `"webhook_secret"`, `"token_hash"`, `"csrf_token"`, `"code_hash"`,
		`api_provider_secret`, `upstream_secret_model`,
	} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("public metrics leaked %s: %s", forbidden, raw)
		}
	}

	var data []struct {
		ID             string   `json:"id"`
		SuccessRateBPS *int64   `json:"success_rate_bps"`
		AvgLatencyMs   *int64   `json:"avg_latency_ms"`
		AvgTPS         *float64 `json:"avg_tps"`
		Sparkline24h   []*int64 `json:"sparkline_24h"`
	}
	if err := json.Unmarshal(top["data"], &data); err != nil {
		t.Fatalf("decode typed metrics: %v", err)
	}
	vis := data[0]
	if vis.ID != "m_api_visible" || vis.SuccessRateBPS == nil || *vis.SuccessRateBPS != 5000 ||
		vis.AvgLatencyMs == nil || *vis.AvgLatencyMs != 2000 || vis.AvgTPS == nil || *vis.AvgTPS != 25 {
		t.Fatalf("visible metrics mismatch: %+v raw=%s", vis, raw)
	}
	if len(vis.Sparkline24h) != 24 {
		t.Fatalf("sparkline len=%d want 24", len(vis.Sparkline24h))
	}
	if vis.Sparkline24h[22] == nil || *vis.Sparkline24h[22] != 0 || vis.Sparkline24h[23] == nil || *vis.Sparkline24h[23] != 10_000 {
		t.Fatalf("sparkline buckets 22/23 mismatch: %v %v", vis.Sparkline24h[22], vis.Sparkline24h[23])
	}
	for i, bucket := range vis.Sparkline24h {
		if i != 22 && i != 23 && bucket != nil {
			t.Fatalf("sparkline bucket %d should be null, got %d", i, *bucket)
		}
	}
	none := data[1]
	if none.ID != "m_api_none" || none.SuccessRateBPS != nil || none.AvgLatencyMs != nil || none.AvgTPS != nil {
		t.Fatalf("no-sample model metrics fabricated: %+v", none)
	}
	if len(none.Sparkline24h) != 24 {
		t.Fatalf("no-sample sparkline len=%d want 24", len(none.Sparkline24h))
	}
	for i, bucket := range none.Sparkline24h {
		if bucket != nil {
			t.Fatalf("no-sample bucket %d = %d, want null", i, *bucket)
		}
	}
	if strings.Count(raw, `"sparkline_24h":`) != 2 || strings.Count(raw, `"id":`) != 2 {
		t.Fatalf("unexpected metrics shape: %s", raw)
	}
	// Existing storefront route remains registered and functional.
	if existing := m6PublicGET(t, srv, "/api/v1/public/models"); existing.Code != http.StatusOK ||
		!strings.Contains(existing.Body.String(), "m_api_visible") {
		t.Fatalf("existing /public/models broken: %d %s", existing.Code, existing.Body.String())
	}
}

type m6PublicConsoleConfig struct {
	RegistrationEnabled bool                       `json:"registration_enabled"`
	PortalModules       domain.PortalModulesConfig `json:"portal_modules"`
	FAQItems            []domain.FAQItem           `json:"faq_items"`
	GatewayEndpoints    []domain.GatewayEndpoint   `json:"gateway_endpoints"`
}

func TestM14PublicRedeemCheckoutConfig(t *testing.T) {
	srv, _, admin := m5NewAdminCaller(t)
	const settings = "/api/v1/admin/settings"
	const purchaseURL = "https://codes.example.test/redeem?lang=zh"
	assertPublic := func(enabled bool, purchaseURL string) {
		t.Helper()
		res := m6PublicGET(t, srv, "/api/v1/public/console-config")
		var cfg struct {
			OnlineCheckoutEnabled *bool   `json:"online_checkout_enabled"`
			RedeemPurchaseURL     *string `json:"redeem_purchase_url"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &cfg); err != nil || res.Code != http.StatusOK ||
			res.Header().Get("Cache-Control") != "no-store" || cfg.OnlineCheckoutEnabled == nil ||
			*cfg.OnlineCheckoutEnabled != enabled || cfg.RedeemPurchaseURL == nil || *cfg.RedeemPurchaseURL != purchaseURL {
			t.Fatalf("public redeem config want enabled=%t and URL=%q: %d %s", enabled, purchaseURL, res.Code, res.Body.String())
		}
	}

	assertPublic(false, "")
	admin.do(http.MethodPut, settings, `{"paymux":{"enabled":false,"endpoint":"https://internal-payment.example.test","secret":"fixture-webhook-key"},"console_config":{"redeem_purchase_url":" `+purchaseURL+` "}}`, http.StatusOK)
	assertPublic(false, purchaseURL)
	admin.do(http.MethodPut, settings, `{"paymux":{"enabled":true}}`, http.StatusOK)
	assertPublic(true, purchaseURL)
	admin.do(http.MethodPut, settings, `{"console_config":{"online_checkout_enabled":false}}`, http.StatusBadRequest)
	assertPublic(true, purchaseURL)
	admin.do(http.MethodPut, settings, `{"paymux":{"enabled":false},"console_config":{"registration_enabled":true}}`, http.StatusOK)
	assertPublic(false, purchaseURL)
	admin.do(http.MethodPut, settings, `{"console_config":{"redeem_purchase_url":""}}`, http.StatusOK)
	assertPublic(false, "")
}

func TestM6PublicConsoleConfigAPIValidationAndRoundTrip(t *testing.T) {
	srv, st, c := m5NewAdminCaller(t)
	ctx := t.Context()

	// Fresh storefront defaults serialize empty arrays rather than null.
	freshRaw := m6PublicGET(t, srv, "/api/v1/public/console-config")
	if freshRaw.Code != http.StatusOK || freshRaw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("fresh public console-config: status=%d cache=%q", freshRaw.Code, freshRaw.Header().Get("Cache-Control"))
	}
	if !strings.Contains(freshRaw.Body.String(), `"faq_items":[]`) || !strings.Contains(freshRaw.Body.String(), `"gateway_endpoints":[]`) {
		t.Fatalf("fresh public console-config missing empty arrays: %s", freshRaw.Body.String())
	}

	// Initialize commerce for atomic rollback checks.
	c.do(http.MethodPut, "/api/v1/admin/settings",
		`{"revision":0,"base_currency":"CNY","margin_floor_bps":100,"sync_fx":false}`, http.StatusOK)

	validBody := map[string]any{
		"console_config": map[string]any{
			"faq_items": []any{
				map[string]any{"question": "如何调用？", "answer": "通过 /v1 接口调用。"},
			},
			"gateway_endpoints": []any{
				map[string]any{
					"name": "主网关", "description": "OpenAI 兼容端点",
					"url": "https://gateway.example.test/v1",
				},
			},
		},
	}
	c.do(http.MethodPut, "/api/v1/admin/settings", m5JSON(t, validBody), http.StatusOK)

	publicConfig := func() (m6PublicConsoleConfig, string) {
		t.Helper()
		rec := m6PublicGET(t, srv, "/api/v1/public/console-config")
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("public console-config: status=%d body=%s", rec.Code, rec.Body.String())
		}
		var cfg m6PublicConsoleConfig
		if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
			t.Fatalf("decode public console-config: %v body=%s", err, rec.Body.String())
		}
		return cfg, rec.Body.String()
	}
	cfg, raw := publicConfig()
	if len(cfg.FAQItems) != 1 || cfg.FAQItems[0].Question != "如何调用？" || cfg.FAQItems[0].Answer != "通过 /v1 接口调用。" {
		t.Fatalf("FAQ round-trip mismatch: %+v raw=%s", cfg.FAQItems, raw)
	}
	if len(cfg.GatewayEndpoints) != 1 || cfg.GatewayEndpoints[0].Name != "主网关" ||
		cfg.GatewayEndpoints[0].Description != "OpenAI 兼容端点" ||
		cfg.GatewayEndpoints[0].URL != "https://gateway.example.test/v1" {
		t.Fatalf("gateway endpoint round-trip mismatch: %+v raw=%s", cfg.GatewayEndpoints, raw)
	}
	for _, secret := range []string{"token_hash", "csrf_token", "code_hash", "secret", "api_key", "password"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("public console-config leaked key/value %q: %s", secret, raw)
		}
	}

	// Omission preserves previously stored FAQ and endpoint lists.
	c.do(http.MethodPut, "/api/v1/admin/settings",
		m5JSON(t, map[string]any{"console_config": map[string]any{"portal_modules": map[string]any{"tasks": false}}}), http.StatusOK)
	cfg, _ = publicConfig()
	if len(cfg.FAQItems) != 1 || len(cfg.GatewayEndpoints) != 1 || cfg.PortalModules.Tasks {
		t.Fatalf("omission erased FAQ/endpoints or missed module update: %+v", cfg)
	}

	// Explicit [] clears both lists and round-trips as empty arrays.
	c.do(http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"faq_items":[],"gateway_endpoints":[]}}`, http.StatusOK)
	cfg, raw = publicConfig()
	if cfg.FAQItems == nil || cfg.GatewayEndpoints == nil || len(cfg.FAQItems) != 0 || len(cfg.GatewayEndpoints) != 0 {
		t.Fatalf("explicit [] did not clear: %+v raw=%s", cfg, raw)
	}
	if !strings.Contains(raw, `"faq_items":[]`) || !strings.Contains(raw, `"gateway_endpoints":[]`) {
		t.Fatalf("cleared lists did not serialize as []: %s", raw)
	}

	// Restore valid data, then verify every invalid payload is rejected without mutation.
	c.do(http.MethodPut, "/api/v1/admin/settings", m5JSON(t, validBody), http.StatusOK)

	tooManyFAQ := make([]any, domain.MaxConsoleFAQItems+1)
	for i := range tooManyFAQ {
		tooManyFAQ[i] = map[string]any{"question": "Q", "answer": "A"}
	}
	tooManyEndpoints := make([]any, domain.MaxConsoleGatewayEndpoints+1)
	for i := range tooManyEndpoints {
		tooManyEndpoints[i] = map[string]any{"name": "N", "description": "", "url": "https://gateway.example.test"}
	}
	invalidBodies := []struct {
		name string
		body any
	}{
		{"31 FAQ", map[string]any{"console_config": map[string]any{"faq_items": tooManyFAQ}}},
		{"11 endpoints", map[string]any{"console_config": map[string]any{"gateway_endpoints": tooManyEndpoints}}},
		{"blank FAQ question", map[string]any{"console_config": map[string]any{"faq_items": []any{map[string]any{"question": " ", "answer": "A"}}}}},
		{"blank FAQ answer", map[string]any{"console_config": map[string]any{"faq_items": []any{map[string]any{"question": "Q", "answer": ""}}}}},
		{"HTML FAQ", map[string]any{"console_config": map[string]any{"faq_items": []any{map[string]any{"question": "Q", "answer": "<b>bold</b>"}}}}},
		{"control FAQ", map[string]any{"console_config": map[string]any{"faq_items": []any{map[string]any{"question": "Q", "answer": "bad\x00value"}}}}},
		{"blank endpoint name", map[string]any{"console_config": map[string]any{"gateway_endpoints": []any{map[string]any{"name": " ", "description": "d", "url": "https://gateway.example.test"}}}}},
		{"ftp endpoint", map[string]any{"console_config": map[string]any{"gateway_endpoints": []any{map[string]any{"name": "N", "description": "d", "url": "ftp://gateway.example.test"}}}}},
		{"endpoint credentials", map[string]any{"console_config": map[string]any{"gateway_endpoints": []any{map[string]any{"name": "N", "description": "d", "url": "https://user:pass@gateway.example.test/v1"}}}}},
		{"endpoint secret query", map[string]any{"console_config": map[string]any{"gateway_endpoints": []any{map[string]any{"name": "N", "description": "d", "url": "https://gateway.example.test/v1?api_key=secret"}}}}},
		{"FAQ secret field", map[string]any{"console_config": map[string]any{"faq_items": []any{map[string]any{"question": "Q", "answer": "A", "api_key": "sk-secret"}}}}},
		{"endpoint secret field", map[string]any{"console_config": map[string]any{"gateway_endpoints": []any{map[string]any{"name": "N", "description": "d", "url": "https://gateway.example.test", "secret": "s"}}}}},
		{"console_config secret field", map[string]any{"console_config": map[string]any{"secret": "s"}}},
		{"wrong field type", map[string]any{"console_config": map[string]any{"faq_items": "nope"}}},
	}
	for _, tc := range invalidBodies {
		t.Run("invalid "+tc.name, func(t *testing.T) {
			c.do(http.MethodPut, "/api/v1/admin/settings", m5JSON(t, tc.body), http.StatusBadRequest)
			cfgNow, _ := publicConfig()
			if len(cfgNow.FAQItems) != 1 || len(cfgNow.GatewayEndpoints) != 1 ||
				cfgNow.FAQItems[0].Question != "如何调用？" ||
				cfgNow.GatewayEndpoints[0].URL != "https://gateway.example.test/v1" {
				t.Fatalf("invalid payload %q mutated config: %+v", tc.name, cfgNow)
			}
		})
	}

	// Atomic rollback: valid commerce mutation + invalid console_config writes nothing.
	type adminSnap struct {
		Settings struct {
			Revision       int64  `json:"revision"`
			BaseCurrency   string `json:"base_currency"`
			MarginFloorBPS int64  `json:"margin_floor_bps"`
			SyncFX         bool   `json:"sync_fx"`
		} `json:"settings"`
		ConsoleConfig m6PublicConsoleConfig `json:"console_config"`
	}
	getAdmin := func() adminSnap {
		t.Helper()
		var snap adminSnap
		if err := json.Unmarshal([]byte(c.do(http.MethodGet, "/api/v1/admin/settings", "", http.StatusOK)), &snap); err != nil {
			t.Fatalf("decode admin settings: %v", err)
		}
		return snap
	}
	before := getAdmin()
	if before.Settings.Revision != 1 || before.Settings.BaseCurrency != "CNY" || before.Settings.MarginFloorBPS != 100 || before.Settings.SyncFX {
		t.Fatalf("unexpected admin commerce snapshot: %+v", before.Settings)
	}
	auditBefore, err := st.ListAuditLogs(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	c.do(http.MethodPut, "/api/v1/admin/settings", m5JSON(t, map[string]any{
		"commerce": map[string]any{"revision": 1, "margin_floor_bps": 999, "sync_fx": true},
		"console_config": map[string]any{
			"gateway_endpoints": []any{map[string]any{"name": "Bad", "description": "bad", "url": "ftp://bad.example.test"}},
		},
	}), http.StatusBadRequest)
	after := getAdmin()
	if after.Settings != before.Settings {
		t.Fatalf("commerce mutated despite invalid console_config: before=%+v after=%+v", before.Settings, after.Settings)
	}
	if len(after.ConsoleConfig.FAQItems) != 1 || len(after.ConsoleConfig.GatewayEndpoints) != 1 {
		t.Fatalf("console_config mutated despite invalid atomic update: %+v", after.ConsoleConfig)
	}
	auditAfter, err := st.ListAuditLogs(ctx, 200)
	if err != nil || len(auditAfter) != len(auditBefore) {
		t.Fatalf("audit logs changed on invalid atomic update: before=%d after=%d err=%v", len(auditBefore), len(auditAfter), err)
	}

	// Reasonable body cap: a maximum-size valid CJK config (> old 32 KiB cap) must succeed.
	bigFAQ := make([]any, domain.MaxConsoleFAQItems)
	for i := range bigFAQ {
		bigFAQ[i] = map[string]any{
			"question": strings.Repeat("问", 80),
			"answer":   strings.Repeat("答", 1200),
		}
	}
	bigEndpoints := make([]any, domain.MaxConsoleGatewayEndpoints)
	for i := range bigEndpoints {
		bigEndpoints[i] = map[string]any{
			"name":        strings.Repeat("端", 20),
			"description": strings.Repeat("述", 100),
			"url":         "https://gateway.example.test/e" + string(rune('a'+i)),
		}
	}
	bigBody := m5JSON(t, map[string]any{
		"console_config": map[string]any{"faq_items": bigFAQ, "gateway_endpoints": bigEndpoints},
	})
	if len(bigBody) <= 32768 {
		t.Fatalf("CJK fixture size=%d did not exceed old 32 KiB cap", len(bigBody))
	}
	c.do(http.MethodPut, "/api/v1/admin/settings", bigBody, http.StatusOK)
	cfg, raw = publicConfig()
	if len(cfg.FAQItems) != domain.MaxConsoleFAQItems || len(cfg.GatewayEndpoints) != domain.MaxConsoleGatewayEndpoints {
		t.Fatalf("CJK config round-trip counts mismatch: faq=%d endpoints=%d", len(cfg.FAQItems), len(cfg.GatewayEndpoints))
	}
	if utf8.RuneCountInString(cfg.FAQItems[0].Answer) != 1200 || utf8.RuneCountInString(cfg.FAQItems[0].Question) != 80 {
		t.Fatalf("CJK config content altered: q=%d a=%d", utf8.RuneCountInString(cfg.FAQItems[0].Question), utf8.RuneCountInString(cfg.FAQItems[0].Answer))
	}

	// Oversize payloads (> 1 MiB) are rejected by the body cap.
	oversizeFAQ := make([]any, domain.MaxConsoleFAQItems)
	for i := range oversizeFAQ {
		oversizeFAQ[i] = map[string]any{
			"question": "Q",
			"answer":   strings.Repeat("超", 14000),
		}
	}
	oversizeBody := m5JSON(t, map[string]any{"console_config": map[string]any{"faq_items": oversizeFAQ}})
	if len(oversizeBody) <= 1<<20 {
		t.Fatalf("oversize fixture size=%d must exceed 1 MiB", len(oversizeBody))
	}
	c.do(http.MethodPut, "/api/v1/admin/settings", oversizeBody, http.StatusRequestEntityTooLarge)
	cfg, _ = publicConfig()
	if len(cfg.FAQItems) != domain.MaxConsoleFAQItems || cfg.FAQItems[0].Question != strings.Repeat("问", 80) {
		t.Fatalf("oversize body mutated config: faq count=%d", len(cfg.FAQItems))
	}
}
