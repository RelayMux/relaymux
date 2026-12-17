package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func wlM6Do(t *testing.T, srv *Server, tok, csrf, method, url string, body any, want int) *httptest.ResponseRecorder {
	t.Helper()
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s: %v", method, url, err)
		}
		raw = string(b)
	}
	req := httptest.NewRequest(method, url, strings.NewReader(raw))
	if tok != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: tok})
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, url, rec.Code, want, rec.Body.String())
	}
	return rec
}

func wlM6SeedUsage(t *testing.T, st *store.Store, requestID, userID, apiKeyID, modelID string, at time.Time) {
	t.Helper()
	if _, err := st.SQLDB().ExecContext(t.Context(), `
		INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id,
			input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
			charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, requestID, userID, apiKeyID, modelID,
		100, 50, 20, 5, 5,
		2_000_000, 150, 1000, 200, "", at.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("seed usage %s: %v", requestID, err)
	}
}

func wlM6AssertPublicMetrics(t *testing.T, raw string, decoded any, modelID string) {
	t.Helper()
	top, ok := decoded.(map[string]any)
	if !ok || len(top) != 1 {
		t.Fatalf("public metrics must expose only data top-level: %s", raw)
	}
	rowsAny, ok := top["data"].([]any)
	if !ok || len(rowsAny) == 0 {
		t.Fatalf("public metrics data must be a non-empty array: %s", raw)
	}
	allowed := map[string]bool{
		"id": true, "success_rate_bps": true, "avg_latency_ms": true, "avg_tps": true, "sparkline_24h": true,
	}
	foundModel := false
	for i, rowAny := range rowsAny {
		row, ok := rowAny.(map[string]any)
		if !ok || len(row) != len(allowed) {
			t.Fatalf("public metrics row %d unexpected key set: %v raw=%s", i, rowAny, raw)
		}
		for k := range row {
			if !allowed[k] {
				t.Fatalf("public metrics row %d leaked forbidden key %q: %s", i, k, raw)
			}
		}
		if row["id"] == modelID {
			foundModel = true
			if row["success_rate_bps"] == nil || row["avg_latency_ms"] == nil || row["avg_tps"] == nil {
				t.Fatalf("public metrics for %s should be non-null with seeded usage: %s", modelID, raw)
			}
			sparkline, ok := row["sparkline_24h"].([]any)
			if !ok || len(sparkline) != 24 {
				t.Fatalf("public metrics sparkline_24h len mismatch: %v", row["sparkline_24h"])
			}
		}
	}
	if !foundModel {
		t.Fatalf("public metrics missing seeded model %s: %s", modelID, raw)
	}
	var scanKeys func(path string, v any)
	scanKeys = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "request") || strings.Contains(lk, "count") {
					t.Errorf("public metrics leaked raw count key %q at %s", k, path)
				}
				scanKeys(path+"."+k, child)
			}
		case []any:
			for _, child := range x {
				scanKeys(path+"[]", child)
			}
		}
	}
	scanKeys("$", decoded)
	lowerRaw := strings.ToLower(raw)
	if strings.Contains(lowerRaw, `"requests"`) || strings.Contains(lowerRaw, `"count"`) {
		t.Errorf("public metrics raw response contains raw count key: %s", raw)
	}
}

func wlM6AssertPortalAnalytics(t *testing.T, raw string, decoded any, modelID string) {
	t.Helper()
	top, ok := decoded.(map[string]any)
	if !ok || len(top) != 2 {
		t.Fatalf("portal analytics envelope keys mismatch: %s", raw)
	}
	if _, ok := top["items"]; !ok {
		t.Fatalf("portal analytics missing items: %s", raw)
	}
	if _, ok := top["cache_savings_micro"]; !ok {
		t.Fatalf("portal analytics missing cache_savings_micro: %s", raw)
	}
	itemsAny, ok := top["items"].([]any)
	if !ok || len(itemsAny) == 0 {
		t.Fatalf("portal analytics items must be non-empty with seeded usage: %s", raw)
	}
	allowed := map[string]bool{
		"model_id": true, "requests": true, "tokens": true, "charge_micro": true,
		"request_share_bps": true, "token_share_bps": true, "spend_share_bps": true,
		"cache_read_tokens": true, "cache_write_tokens": true, "cache_savings_micro": true,
	}
	foundModel := false
	for i, itemAny := range itemsAny {
		item, ok := itemAny.(map[string]any)
		if !ok || len(item) != len(allowed) {
			t.Fatalf("portal analytics item %d unexpected key set: %v raw=%s", i, itemAny, raw)
		}
		for k := range item {
			if !allowed[k] {
				t.Fatalf("portal analytics item %d leaked key %q: %s", i, k, raw)
			}
		}
		if item["model_id"] == modelID {
			foundModel = true
			if req, ok := item["requests"].(float64); !ok || req <= 0 {
				t.Fatalf("portal analytics requests share should be positive: %v", item["requests"])
			}
			if tok, ok := item["tokens"].(float64); !ok || tok <= 0 {
				t.Fatalf("portal analytics tokens should be positive: %v", item["tokens"])
			}
		}
	}
	if !foundModel {
		t.Fatalf("portal analytics missing seeded model %s: %s", modelID, raw)
	}
	if !strings.Contains(raw, `"requests"`) {
		t.Errorf("portal analytics owner payload should allow requests share: %s", raw)
	}
}

func wlM6CheckSessions(t *testing.T, label, raw string, wantIDs []string, currentID string) {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &top); err != nil {
		t.Fatalf("%s invalid json: %v", label, err)
	}
	dataRaw, ok := top["data"]
	if !ok || len(top) != 1 {
		t.Fatalf("%s session envelope mismatch: %s", label, raw)
	}
	var items []map[string]any
	if err := json.Unmarshal(dataRaw, &items); err != nil {
		t.Fatalf("%s decode sessions: %v", label, err)
	}
	allowed := map[string]bool{
		"id": true, "ip_addr": true, "user_agent": true, "created_at": true, "expires_at": true, "is_current": true,
	}
	if len(items) != len(wantIDs) {
		t.Fatalf("%s session count=%d want=%d raw=%s", label, len(items), len(wantIDs), raw)
	}
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		if len(item) != len(allowed) {
			t.Fatalf("%s session[%d] unexpected key set: %v", label, i, item)
		}
		for k := range item {
			if !allowed[k] {
				t.Fatalf("%s session[%d] leaked key %q: %s", label, i, k, raw)
			}
		}
		id, _ := item["id"].(string)
		seen[id] = true
		isCurrent, _ := item["is_current"].(bool)
		if (id == currentID) != isCurrent {
			t.Errorf("%s session %q is_current=%v currentID=%q", label, id, isCurrent, currentID)
		}
	}
	for _, id := range wantIDs {
		if !seen[id] {
			t.Errorf("%s missing session %q: %s", label, id, raw)
		}
	}
}

func wlM6TaskListIDs(t *testing.T, label, raw string) []string {
	t.Helper()
	var top struct {
		Data []portalTaskView `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &top); err != nil {
		t.Fatalf("%s decode task list: %v body=%s", label, err, raw)
	}
	ids := make([]string, 0, len(top.Data))
	for _, item := range top.Data {
		ids = append(ids, item.ID)
	}
	return ids
}

func wlM6CheckKeyStatus(t *testing.T, label, raw, keyID, status string) {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("%s decode key status: %v body=%s", label, err, raw)
	}
	if len(payload) != 2 || payload["id"] != keyID || payload["status"] != status {
		t.Fatalf("%s key status payload=%s want {id:%q,status:%q}", label, raw, keyID, status)
	}
}

func TestM6WhiteLabelFirewallPublicAndPortalEndpoints(t *testing.T) {
	const (
		modelID                = "wl-m6-model"
		wlFAQQuestion          = "WL FAQ Question"
		wlFAQAnswer            = "WL FAQ Answer plain text"
		wlGatewayName          = "WL Gateway"
		wlGatewayURL           = "https://gateway.wl-m6.example/v1"
		wlSecretSupplier       = "WL-M6-SUPPLIER-SECRET-9001"
		wlSecretUpstreamModel  = "wl-m6-upstream-model-secret"
		wlSecretProviderKey    = "sk-wl-m6-provider-secret-key"
		wlSecretTaskWebhookURL = "https://wl-m6-hook-secret.example/cb"
		wlSecretTaskWebhook    = "whsec_wl_m6_task_secret"
		wlSecretTaskUpstreamID = "wl-m6-upstream-task-id-88"
		wlSecretRawTaskURL     = "https://wl-m6-vendor-expired.example/raw.png"
		wlSecretStorageKey     = "wl-m6-raw-storage-key-77"
		wlTaskID               = "tsk_wl_m6_firewall"
		wlTaskSafeKeep         = "wl-m6-nested-safe-keep"
		wlSessDeleteID         = "ses_wl_m6_delete_owned"
		wlSessRevokeID         = "ses_wl_m6_revoke_other"
		wlSessDeleteHash       = "wl-m6-session-token-hash-delete-secret"
		wlSessDeleteCSRF       = "wl-m6-session-csrf-delete-secret"
		wlSessRevokeHash       = "wl-m6-session-token-hash-revoke-secret"
		wlSessRevokeCSRF       = "wl-m6-session-csrf-revoke-secret"
		adminPass              = "AdminPass123!"
		customerPass           = "CustomerPass123!"
	)
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	admin, err := srv.AuthService().CreateUser(ctx, "wl-m6-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "wl-m6-admin")
	if err != nil {
		t.Fatal(err)
	}
	customer, err := srv.AuthService().CreateUser(ctx, "wl-m6-customer@example.test", customerPass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, userTok, userSess, err := srv.AuthService().Login(ctx, customer.Email, customerPass, "127.0.0.1", "wl-m6-portal")
	if err != nil {
		t.Fatal(err)
	}

	// Seed FAQ and gateway endpoints through the admin settings API, then walk public console-config.
	wlM6Do(t, srv, adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/settings", map[string]any{
		"revision": 0, "base_currency": "CNY", "margin_floor_bps": 0, "sync_fx": false,
		"console_config": map[string]any{
			"faq_items": []any{
				map[string]any{"question": wlFAQQuestion, "answer": wlFAQAnswer},
			},
			"gateway_endpoints": []any{
				map[string]any{"name": wlGatewayName, "description": "WL public gateway", "url": wlGatewayURL},
			},
		},
	}, 200)

	provider, err := st.CreateProvider(ctx, domain.Provider{
		Name: wlSecretSupplier, ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://upstream.wl-m6.example", APIKey: wlSecretProviderKey, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: modelID, DisplayName: "WL M6 Model", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 10_000_000, OutputMicroPer1M: 20_000_000,
		CacheReadMicroPer1M: 2_000_000, CacheWriteMicroPer1M: 12_500_000,
		VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: modelID, ProviderID: provider.ID, UpstreamModel: wlSecretUpstreamModel,
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`,
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}

	portalKey, keySecret, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "wl-m6-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	wlM6SeedUsage(t, st, "wl_m6_usage_1", customer.ID, portalKey.ID, modelID, now.Add(-15*time.Minute))

	resultPayload := map[string]any{
		"status":        "ok",
		"url":           wlSecretRawTaskURL,
		"storage_key":   wlSecretStorageKey,
		"provider_name": wlSecretSupplier,
		"token_hash":    "wl-m6-task-token-hash-secret",
		"csrf_token":    "wl-m6-task-csrf-secret",
		"code_hash":     "wl-m6-task-code-hash-secret",
		"supplier":      "wl-m6-task-supplier-secret",
		"nested": map[string]any{
			"keep":       wlTaskSafeKeep,
			"token_hash": "wl-m6-nested-token-hash-secret",
			"csrf_token": "wl-m6-nested-csrf-secret",
			"code_hash":  "wl-m6-nested-code-hash-secret",
			"supplier":   "wl-m6-nested-supplier-secret",
			"items": []any{
				map[string]any{
					"ok":        1,
					"code_hash": "wl-m6-list-code-hash-secret",
					"supplier":  "wl-m6-list-supplier-secret",
				},
			},
		},
	}
	resultBytes, err := json.Marshal(resultPayload)
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{
			ID: wlTaskID, UserID: customer.ID, APIKeyID: portalKey.ID, ModelID: modelID,
			ProviderID: provider.ID, RouteID: route.ID, Modality: domain.ModalityImage,
			Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"wl-m6-task"}`,
			ResultJSON: "{}", WebhookURL: wlSecretTaskWebhookURL, WebhookSecret: wlSecretTaskWebhook,
			TimeoutAt: now.Add(10 * time.Minute),
		},
		Hold: store.HoldRequest{
			RequestID: "req_wl_m6_task_seed", UserID: customer.ID, APIKeyID: portalKey.ID, ModelID: modelID,
			HoldMicro: 100_000, ForceWallet: true,
		},
		MaxAsyncTasks: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	completedAt := time.Now().UTC()
	if _, err := st.SQLDB().ExecContext(ctx,
		`UPDATE async_tasks SET status = 'completed', upstream_task_id = ?, result_json = ?, updated_at = ?, completed_at = ? WHERE id = ?`,
		wlSecretTaskUpstreamID, string(resultBytes), completedAt.Format(time.RFC3339Nano), completedAt.Format(time.RFC3339Nano), task.ID); err != nil {
		t.Fatalf("complete seeded task: %v", err)
	}

	if _, err := st.CreateSession(ctx, domain.Session{
		ID: wlSessDeleteID, UserID: customer.ID, TokenHash: wlSessDeleteHash, CSRFToken: wlSessDeleteCSRF,
		ExpiresAt: now.Add(2 * time.Hour), IPAddr: "198.51.100.101", UserAgent: "WL-M6-Delete-UA",
	}); err != nil {
		t.Fatalf("seed delete-owned session: %v", err)
	}
	if _, err := st.CreateSession(ctx, domain.Session{
		ID: wlSessRevokeID, UserID: customer.ID, TokenHash: wlSessRevokeHash, CSRFToken: wlSessRevokeCSRF,
		ExpiresAt: now.Add(3 * time.Hour), IPAddr: "198.51.100.102", UserAgent: "WL-M6-Revoke-UA",
	}); err != nil {
		t.Fatalf("seed revoke-others session: %v", err)
	}

	var batch domain.RedeemBatchCreated
	_ = json.Unmarshal(wlM6Do(t, srv, adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/redeem-batches", map[string]any{
		"kind": "wallet", "amount_micro": 1_000_000, "code_count": 1,
	}, 201).Body.Bytes(), &batch)
	codeHashRows, err := st.SQLDB().QueryContext(ctx, `SELECT code_hash FROM redeem_codes WHERE batch_id = ?`, batch.Batch.ID)
	if err != nil {
		t.Fatalf("query redeem code hashes: %v", err)
	}
	var seededCodeHashes []string
	for codeHashRows.Next() {
		var hash string
		if err := codeHashRows.Scan(&hash); err != nil {
			_ = codeHashRows.Close()
			t.Fatalf("scan redeem code hash: %v", err)
		}
		seededCodeHashes = append(seededCodeHashes, hash)
	}
	if err := codeHashRows.Err(); err != nil {
		_ = codeHashRows.Close()
		t.Fatalf("iterate redeem code hashes: %v", err)
	}
	_ = codeHashRows.Close()

	leakValues := []string{
		wlSecretSupplier, wlSecretUpstreamModel, wlSecretProviderKey,
		wlSecretTaskWebhookURL, wlSecretTaskWebhook, wlSecretTaskUpstreamID,
		wlSecretRawTaskURL, wlSecretStorageKey,
		"wl-m6-task-token-hash-secret", "wl-m6-task-csrf-secret", "wl-m6-task-code-hash-secret", "wl-m6-task-supplier-secret",
		"wl-m6-nested-token-hash-secret", "wl-m6-nested-csrf-secret", "wl-m6-nested-code-hash-secret", "wl-m6-nested-supplier-secret",
		"wl-m6-list-code-hash-secret", "wl-m6-list-supplier-secret",
		wlSessDeleteHash, wlSessDeleteCSRF, wlSessRevokeHash, wlSessRevokeCSRF,
		userTok, userSess.TokenHash, userSess.CSRFToken,
		portalKey.KeyHash, keySecret,
	}
	leakValues = append(leakValues, seededCodeHashes...)
	leakValues = append(leakValues, batch.Codes...)

	type endpoint struct {
		name, tok, csrf, method, url string
		body                         any
		want                         int
	}
	endpoints := []endpoint{
		{"public models", "", "", "GET", "/api/v1/public/models", nil, 200},
		{"public metrics", "", "", "GET", "/api/v1/public/models/metrics", nil, 200},
		{"public plans", "", "", "GET", "/api/v1/public/plans", nil, 200},
		{"public console config", "", "", "GET", "/api/v1/public/console-config", nil, 200},
		{"public announcements", "", "", "GET", "/api/v1/public/announcements", nil, 200},
		{"public status", "", "", "GET", "/api/v1/public/status", nil, 200},
		{"portal overview", userTok, "", "GET", "/api/v1/portal/overview", nil, 200},
		{"portal models", userTok, "", "GET", "/api/v1/portal/models", nil, 200},
		{"portal analytics models", userTok, "", "GET", "/api/v1/portal/analytics/models?days=7", nil, 200},
		{"portal keys list", userTok, "", "GET", "/api/v1/portal/keys", nil, 200},
		{"portal key status disable", userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/keys/" + portalKey.ID + "/status", map[string]any{"status": "disabled"}, 200},
		{"portal key status enable", userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/keys/" + portalKey.ID + "/status", map[string]any{"status": "active"}, 200},
		{"portal usage", userTok, "", "GET", "/api/v1/portal/usage?days=30", nil, 200},
		{"portal usage trend", userTok, "", "GET", "/api/v1/portal/usage/trend?days=1", nil, 200},
		{"portal tasks", userTok, "", "GET", "/api/v1/portal/tasks", nil, 200},
		{"portal tasks task_id", userTok, "", "GET", "/api/v1/portal/tasks?task_id=" + wlTaskID + "&status=completed", nil, 200},
		{"portal tasks date", userTok, "", "GET", "/api/v1/portal/tasks?from=2000-01-01&to=2099-12-31", nil, 200},
		{"portal task detail", userTok, "", "GET", "/api/v1/portal/tasks/" + wlTaskID, nil, 200},
		{"portal sessions before", userTok, "", "GET", "/api/v1/portal/sessions", nil, 200},
		{"portal session delete owned", userTok, userSess.CSRFToken, "DELETE", "/api/v1/portal/sessions/" + wlSessDeleteID, nil, 200},
		{"portal sessions after delete", userTok, "", "GET", "/api/v1/portal/sessions", nil, 200},
		{"portal session revoke others", userTok, userSess.CSRFToken, "POST", "/api/v1/portal/sessions/revoke-others", nil, 200},
		{"portal sessions after revoke", userTok, "", "GET", "/api/v1/portal/sessions", nil, 200},
		{"portal redeem", userTok, userSess.CSRFToken, "POST", "/api/v1/portal/redeem", map[string]any{"code": batch.Codes[0]}, 200},
	}

	taskDetailRaw := ""
	for _, ep := range endpoints {
		rec := wlM6Do(t, srv, ep.tok, ep.csrf, ep.method, ep.url, ep.body, ep.want)
		raw := rec.Body.String()
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("%s %s invalid json: %v body=%s", ep.method, ep.url, err, raw)
		}
		walkJSONKeys(t, ep.name+" "+ep.method+" "+ep.url, decoded, "$")
		for _, leaked := range leakValues {
			if leaked == "" {
				continue
			}
			if strings.Contains(raw, leaked) {
				t.Errorf("white-label value leak on %s (%s %s): leaked %q", ep.name, ep.method, ep.url, leaked)
			}
		}
		switch ep.name {
		case "public metrics":
			wlM6AssertPublicMetrics(t, raw, decoded, modelID)
		case "portal analytics models":
			wlM6AssertPortalAnalytics(t, raw, decoded, modelID)
		case "portal usage trend":
			var tr domain.UsageTrend
			if err := json.Unmarshal([]byte(raw), &tr); err != nil || tr.Bucket != domain.UsageTrendBucketHour ||
				tr.Summary.Requests != 1 || len(tr.Buckets) < 24 || len(tr.Buckets) > 25 || tr.From == "" || tr.Until == "" {
				t.Fatalf("%s trend payload mismatch: %s err=%v", ep.name, raw, err)
			}
		case "public console config":
			for _, needle := range []string{wlFAQQuestion, wlFAQAnswer, wlGatewayName, wlGatewayURL} {
				if !strings.Contains(raw, needle) {
					t.Errorf("public console-config missing seeded FAQ/gateway data %q: %s", needle, raw)
				}
			}
		case "portal task detail":
			taskDetailRaw = raw
		case "portal key status disable":
			wlM6CheckKeyStatus(t, ep.name, raw, portalKey.ID, domain.APIKeyStatusDisabled)
		case "portal key status enable":
			wlM6CheckKeyStatus(t, ep.name, raw, portalKey.ID, domain.APIKeyStatusActive)
		case "portal sessions before":
			wlM6CheckSessions(t, ep.name, raw, []string{userSess.ID, wlSessDeleteID, wlSessRevokeID}, userSess.ID)
		case "portal sessions after delete":
			wlM6CheckSessions(t, ep.name, raw, []string{userSess.ID, wlSessRevokeID}, userSess.ID)
		case "portal sessions after revoke":
			wlM6CheckSessions(t, ep.name, raw, []string{userSess.ID}, userSess.ID)
		case "portal tasks", "portal tasks task_id", "portal tasks date":
			ids := wlM6TaskListIDs(t, ep.name, raw)
			if len(ids) != 1 || ids[0] != wlTaskID {
				t.Fatalf("%s task ids=%v want [%s] body=%s", ep.name, ids, wlTaskID, raw)
			}
		case "portal session delete owned":
			var payload map[string]any
			if err := json.Unmarshal([]byte(raw), &payload); err != nil || len(payload) != 1 || payload["ok"] != true {
				t.Fatalf("%s payload=%s err=%v want {ok:true}", ep.name, raw, err)
			}
		case "portal session revoke others":
			var payload map[string]any
			if err := json.Unmarshal([]byte(raw), &payload); err != nil || len(payload) != 1 || payload["revoked"] != float64(1) {
				t.Fatalf("%s payload=%s err=%v want {revoked:1}", ep.name, raw, err)
			}
		}
	}

	if taskDetailRaw == "" {
		t.Fatal("portal task detail was not walked")
	}
	var detail portalTaskView
	if err := json.Unmarshal([]byte(taskDetailRaw), &detail); err != nil {
		t.Fatalf("decode task detail: %v body=%s", err, taskDetailRaw)
	}
	if detail.ID != wlTaskID || detail.Status != domain.TaskCompleted {
		t.Fatalf("task detail mismatch: %+v", detail)
	}
	if detail.Result == nil || detail.Result["status"] != "ok" {
		t.Fatalf("task detail sanitized result missing safe status: %+v", detail.Result)
	}
	nested, ok := detail.Result["nested"].(map[string]any)
	if !ok || nested["keep"] != wlTaskSafeKeep {
		t.Fatalf("task detail sanitized result missing safe nested keep: %+v", detail.Result)
	}
}
