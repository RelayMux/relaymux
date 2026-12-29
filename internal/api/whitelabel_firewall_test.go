package api

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/store"
)

var forbiddenWhiteLabelKeyRe = regexp.MustCompile(`(?i)(session_source|commandcode|provider|upstream|cost|route|proxy|margin|storage_key|webhook_url|webhook_secret|token_hash|csrf_token|code_hash|key_ciphertext|credential_enc|inference_secret|auth_config|outbound_profile|sanitized_log|modal_token|compute_connection|compute_job|runner|supplier|secret_access_key|session_token|private_key|oauth_token|entra_token|paymux|traffic_policy|tpm_limit|max_queue_wait_ms|max_queue_depth)`)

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

func TestCloudCredentialFirewall(t *testing.T) {
	_, st := openM1TestServer(t)
	var logs bytes.Buffer
	server, err := NewServer(st, nil, "cloud-test", slog.New(slog.NewTextHandler(&logs, nil)),
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	if err != nil {
		t.Fatal(err)
	}
	_, key := p0aUser(t, server)
	secret := []string{"aws-secret-sentinel", "aws-session-sentinel", "vertex-private-sentinel", "oauth-access-sentinel", "entra-access-sentinel"}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate an upstream that includes private diagnostics in an error,
		// and an Azure endpoint that echoes the authorization in a success body.
		if strings.HasPrefix(r.URL.Path, "/openai/") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"`+secret[4]+`"}}],"usage":{"prompt_tokens":2,"completion_tokens":2}}`)
			return
		}
		w.WriteHeader(400)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": strings.Join(secret, " ")}})
	}))
	defer up.Close()
	cloudTestRoute(t, st, domain.Provider{BaseURL: up.URL, ProtocolType: domain.ProtocolOpenAIChat,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthSigV4, AWS: &domain.AWSOutbound{API: "converse", Region: "us-east-1"}},
		AuthConfigJSON:  `{"access_key_id":"offline-access","secret_access_key":"` + secret[0] + `","session_token":"` + secret[1] + `"}`},
		"aws-firewall", "private-aws", "", domain.ModalityLLM)
	cloudTestRoute(t, st, domain.Provider{BaseURL: up.URL, ProtocolType: domain.ProtocolOpenAIChat,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAzure, AuthMode: domain.AuthEntra},
		AuthConfigJSON:  `{"access_token":"` + secret[4] + `"}`},
		"azure-firewall", "private-azure", "", domain.ModalityLLM)
	cloudTestRoute(t, st, domain.Provider{BaseURL: up.URL, ProtocolType: domain.ProtocolGemini,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthServiceAccount,
			Vertex: &domain.VertexOutbound{Project: "fixture"}},
		AuthConfigJSON: `{"type":"service_account","client_email":"fixture@example.test","private_key":"` + secret[2] + `","access_token":"` + secret[3] + `"}`},
		"vertex-firewall", "private-vertex", "", domain.ModalityLLM)
	for _, tc := range []struct {
		model string
		want  int
	}{{"aws-firewall", 400}, {"azure-firewall", 502}, {"vertex-firewall", 503}} {
		w := p0aCall(t, server, key, "/v1/chat/completions", `{"model":"`+tc.model+`","messages":[{"role":"user","content":"hello"}]}`, tc.want)
		var cipher string
		if err := st.SQLDB().QueryRowContext(t.Context(), "SELECT auth_config_enc FROM providers WHERE name=?", tc.model).Scan(&cipher); err != nil || cipher == "" {
			t.Fatal("cloud credential not persisted in ciphertext column", err)
		}
		providers, err := st.ListProviders(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		safe, _ := json.Marshal(providers)
		for _, marker := range secret {
			for _, scanned := range []string{w.Body.String(), string(safe), cipher, logs.String()} {
				if strings.Contains(scanned, marker) {
					t.Fatal("cloud credential crossed a response, storage, or error boundary")
				}
			}
		}
	}
}

func TestWhiteLabelJSONFirewallAndAdminTOTP(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	authNow := time.Now().UTC().Truncate(30 * time.Second)
	srv.auth.SetClockForTest(func() time.Time { return authNow })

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

	// 1. Seed secret upstream provider, paymux checkout, model, route, plan, subscription, usage, order,
	//    announcement, async task, and private media asset.
	const secretSupplierName = "SECRET-UPSTREAM-VENDOR-99"
	const secretUpstreamModel = "internal-upstream-model-x"
	const secretProviderRef = "pmx_internal_ref_777"
	const (
		taskWebhookURL    = "https://internal-hook-secret.example/cb"
		taskWebhookSecret = "whsec_internal_999"
		taskUpstreamID    = "up-task-secret-88"
		taskResultJSON    = `{"status":"ok","url":"https://vendor-expired.example/raw.png","storage_key":"raw-leak","provider_name":"SECRET-UPSTREAM-VENDOR-99","token_hash":"raw-token-hash-sentinel","csrf_token":"raw-csrf-sentinel","code_hash":"raw-code-hash-sentinel","supplier":"raw-supplier-sentinel","nested":{"token_hash":"nested-token-hash-sentinel","csrf_token":"nested-csrf-sentinel","code_hash":"nested-code-hash-sentinel","supplier":"nested-supplier-sentinel","keep":"nested-safe-keep","items":[{"code_hash":"list-code-hash-sentinel","supplier":"list-supplier-sentinel","value":"list-safe-keep"}]}}`
		mediaStorageKey   = "secret-s3-prefix/internal-object-99.png"
		mediaAssetID      = "med_wl_ready_99"
		providerAPIKey    = "sk-vendor"
		providerAuth      = "cloud-auth-config-fixture"
		paymuxSecret      = "whsec_wl"
	)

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
		"paymux":           map[string]any{"enabled": true, "endpoint": pm.URL, "secret": paymuxSecret},
	}, 200)

	var prov domain.Provider
	providerInput := map[string]any{
		"name": secretSupplierName, "protocol_type": domain.ProtocolOpenAIChat, "base_url": up.URL, "api_key": providerAPIKey,
		"auth_config":      map[string]string{"fixture_token": providerAuth},
		"outbound_profile": domain.OutboundProfile{VersionPrefix: "/api/v3", SessionIDHeader: "CommandCode-Session-Id", SessionIDMode: "forward"},
	}
	created := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/providers", providerInput, 201)
	if err := json.Unmarshal([]byte(created), &prov); err != nil || !prov.HasAuthConfig || prov.OutboundProfile.VersionPrefix != "/api/v3" {
		t.Fatal("admin did not return profile and presence flag")
	}
	delete(providerInput, "auth_config")
	delete(providerInput, "outbound_profile")
	delete(providerInput, "api_key")
	updated := call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/providers/"+prov.ID, providerInput, 200)
	listed := call(adminTok, "", "GET", "/api/v1/admin/providers", nil, 200)
	for _, result := range []string{created, updated, listed} {
		if strings.Contains(result, providerAuth) || strings.Contains(result, `"auth_config"`) || strings.Contains(result, "auth_config_enc") ||
			!strings.Contains(result, `"has_auth_config":true`) || !strings.Contains(result, `"/api/v3"`) {
			t.Fatal("admin provider response leaked or discarded auth configuration")
		}
	}
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models", domain.Model{
		ID: "wl-model", DisplayName: "WL Model", BillingMode: domain.BillingPerCall, FixedMicro: 2_000_000, VisibleInStorefront: true, Enabled: true,
	}, 200)
	var route domain.ModelRoute
	_ = json.Unmarshal([]byte(call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/models/wl-model/routes", domain.ModelRoute{
		ProviderID: prov.ID, UpstreamModel: secretUpstreamModel,
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`,
		Enabled:      true,
	}, 201)), &route)

	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/announcements", map[string]any{
		"title": "Scheduled Maintenance", "body": "Planned gateway upgrade window",
		"level": "info", "pinned": true, "enabled": true,
	}, 201)

	var plan domain.SubscriptionPlan
	rawPlan := call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/plans", map[string]any{
		"name": "Pro", "price_micro": 10_000_000, "duration_days": 30, "quota_5h_micro": 5_000_000, "model_scope": []string{"*"},
	}, 201)
	_ = json.Unmarshal([]byte(rawPlan), &plan)
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/users/"+customer.ID+"/subscriptions", map[string]any{"plan_id": plan.ID}, 201)

	const termsURL = "https://example.test/terms"
	const redeemPurchaseURL = "https://codes.example.test/buy"
	call(adminTok, adminSess.CSRFToken, "PUT", "/api/v1/admin/settings", map[string]any{
		"console_config": map[string]any{
			"portal_modules":      map[string]bool{"plans": false},
			"footer_links":        map[string]string{"terms_url": termsURL},
			"redeem_purchase_url": redeemPurchaseURL,
		},
	}, 200)

	// Mint the inference key directly so POST /api/v1/portal/keys is exercised and walked inside the endpoint loop.
	portalKey, portalSecret, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "portal-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	infReq := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"wl-model","messages":[{"role":"user","content":"hi"}]}`))
	infReq.Header.Set("Authorization", "Bearer "+portalSecret)
	infReq.Header.Set("Session-Id", "client-session-sentinel")
	infW := httptest.NewRecorder()
	srv.ServeHTTP(infW, infReq)
	if infW.Code != 200 {
		t.Fatalf("inference failed: %d %s", infW.Code, infW.Body.String())
	}
	usageReq := httptest.NewRequest("GET", "/v1/usage", nil)
	usageReq.Header.Set("Authorization", "Bearer "+portalSecret)
	usageW := httptest.NewRecorder()
	srv.ServeHTTP(usageW, usageReq)
	if usageW.Code != 200 || strings.Contains(strings.ToLower(usageW.Body.String()), "commandcode") || strings.Contains(usageW.Body.String(), "session_source") || strings.Contains(usageW.Body.String(), "client-session-sentinel") {
		t.Fatal("usage firewall failure")
	}
	activeSub, err := srv.subscription.ActiveSummary(ctx, customer.ID)
	if err != nil || activeSub == nil || activeSub.Window5h == nil || activeSub.Window5h.UsedMicro != 2_000_000 {
		t.Fatalf("existing subscription did not settle after disabling plans: %+v, %v", activeSub, err)
	}

	now := time.Now().UTC()
	seededTask, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{
			ID: "tsk_wl_secret_1", UserID: customer.ID, APIKeyID: portalKey.ID, ModelID: "wl-model",
			ProviderID: prov.ID, RouteID: route.ID, Modality: domain.ModalityImage,
			Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"x"}`, ResultJSON: "{}",
			WebhookURL: taskWebhookURL, WebhookSecret: taskWebhookSecret,
			TimeoutAt: now.Add(10 * time.Minute),
		},
		Hold: store.HoldRequest{
			RequestID: "req_wl_task_seed", UserID: customer.ID, APIKeyID: portalKey.ID,
			ModelID: "wl-model", HoldMicro: 100_000, ForceWallet: true,
		},
		MaxAsyncTasks: 10,
	})
	if err != nil {
		t.Fatalf("seed async task: %v", err)
	}
	if _, err := st.SQLDB().ExecContext(ctx,
		`UPDATE async_tasks SET status = 'completed', upstream_task_id = ?, result_json = ?, updated_at = ?, completed_at = ? WHERE id = ?`,
		taskUpstreamID, taskResultJSON, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), seededTask.ID); err != nil {
		t.Fatalf("complete seeded task: %v", err)
	}
	asset, err := st.CreateMediaAsset(ctx, domain.MediaAsset{
		ID: mediaAssetID, TaskID: &seededTask.ID, UserID: customer.ID, StorageKey: mediaStorageKey,
		ContentType: "image/png", SizeBytes: 2048, Status: domain.MediaReady, ExpiresAt: now.Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("seed media asset: %v", err)
	}

	var batch domain.RedeemBatchCreated
	_ = json.Unmarshal([]byte(call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/redeem-batches", map[string]any{
		"kind": "wallet", "amount_micro": 1_000_000, "code_count": 1,
	}, 201)), &batch)
	codeHashRows, err := st.SQLDB().QueryContext(ctx, `SELECT code_hash FROM redeem_codes WHERE batch_id = ?`, batch.Batch.ID)
	if err != nil {
		t.Fatalf("query seeded redeem code hashes: %v", err)
	}
	var seededCodeHashes []string
	for codeHashRows.Next() {
		var hash string
		if err := codeHashRows.Scan(&hash); err != nil {
			_ = codeHashRows.Close()
			t.Fatalf("scan seeded redeem code hash: %v", err)
		}
		seededCodeHashes = append(seededCodeHashes, hash)
	}
	if err := codeHashRows.Err(); err != nil {
		_ = codeHashRows.Close()
		t.Fatalf("iterate seeded redeem code hashes: %v", err)
	}
	_ = codeHashRows.Close()

	const (
		computeConnSecretToken   = "ak-wl-modal-secret-999"
		computeConnSecretKey     = "as-wl-modal-secret-888"
		computeInferenceBearer   = "wk-wl-bearer-777.ws-wl-secret-666"
		computeRunnerLogSentinel = "COMPUTE-RUNNER-SENTINEL-LOG-888"
	)
	compConn, err := st.CreateComputeConnection(ctx, domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}, domain.ComputeConnection{
		Name:           "wl-modal-secret-conn",
		Driver:         domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"` + computeConnSecretToken + `","token_secret":"` + computeConnSecretKey + `"}`,
		EgressMode:     domain.EgressDirect,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("seed compute connection: %v", err)
	}
	arts, _ := st.ListComputeArtifacts(ctx)
	if len(arts) > 0 {
		dep, depErr := st.CreateComputeDeployment(ctx, domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}, domain.ComputeDeployment{
			Slug:            "wl-secret-dep",
			ConnectionID:    compConn.ID,
			ArtifactID:      arts[0].ID,
			Driver:          domain.ComputeDriverModal,
			AppName:         "rm-wl-secret-app",
			BaseURL:         "https://wl-secret--rm-wl-secret-app.modal.run",
			InferenceSecret: computeInferenceBearer,
		})
		if depErr != nil {
			t.Fatalf("seed compute deployment: %v", depErr)
		}
		depID := dep.ID
		_, _, _ = st.CreateOrGetComputeJob(ctx, domain.ComputeJob{
			DeploymentID:   &depID,
			ConnectionID:   compConn.ID,
			Revision:       1,
			Action:         domain.ComputeActionDeploy,
			IdempotencyKey: "wl-seed-job-1",
			Status:         domain.ComputeJobSucceeded,
			SanitizedLog:   computeRunnerLogSentinel,
		})
	}
	var seededKeyCiphertext string
	_ = st.SQLDB().QueryRowContext(ctx, `SELECT key_ciphertext FROM api_keys WHERE id = ?`, portalKey.ID).Scan(&seededKeyCiphertext)

	// 2. Hit EVERY /api/v1/public/* and /api/v1/portal/* endpoint and enforce the White-Label JSON Firewall!
	endpoints := []struct {
		tok, csrf, method, url string
		body                   any
		want                   int
	}{
		{"", "", "GET", "/api/v1/public/models", nil, 200},
		{"", "", "GET", "/api/v1/public/plans", nil, 200},
		{"", "", "GET", "/api/v1/public/console-config", nil, 200},
		{"", "", "GET", "/api/v1/public/announcements", nil, 200},
		{"", "", "GET", "/api/v1/public/status", nil, 200},
		{"", "", "GET", "/api/v1/public/setup/status", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/overview", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/models", nil, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/keys", map[string]any{"name": "walked-key", "budget_micro": 5_000_000, "allowed_ips": []string{"192.0.2.0/24"}}, 201},
		{userTok, "", "GET", "/api/v1/portal/keys", nil, 200},
		{userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/keys/" + portalKey.ID, map[string]any{"name": "renamed-key", "budget_micro": 8_000_000}, 200},
		{userTok, "", "GET", "/api/v1/portal/usage?days=30", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/usage/trend?days=1", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/usage?from=2026-01-01&to=2026-01-31", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/tasks", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/tasks/" + seededTask.ID, nil, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/tasks/" + seededTask.ID + "/cancel", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/subscriptions", nil, 200},
		{userTok, "", "GET", "/api/v1/portal/subscriptions?summary=active", nil, 200},
		{userTok, userSess.CSRFToken, "PUT", "/api/v1/portal/subscription/wallet-opt-in", map[string]any{"wallet_opt_in": true}, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/redeem", map[string]any{"code": batch.Codes[0]}, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/orders", map[string]any{"kind": " plan ", "plan_id": plan.ID}, 403},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/orders", map[string]any{"kind": "topup", "amount_micro": 3_000_000}, 201},
		{userTok, "", "GET", "/api/v1/portal/orders", nil, 200},
		{userTok, userSess.CSRFToken, "POST", "/api/v1/portal/auth/totp/setup", nil, 200},
		{userTok, userSess.CSRFToken, "DELETE", "/api/v1/portal/keys/" + portalKey.ID, nil, 200},
	}

	// Verify GET /api/v1/admin/ops/runtime is strictly isolated from anonymous & non-admin callers.
	call("", "", "GET", "/api/v1/admin/ops/runtime", nil, 401)
	call(userTok, "", "GET", "/api/v1/admin/ops/runtime", nil, 403)
	adminOpsRaw := call(adminTok, "", "GET", "/api/v1/admin/ops/runtime", nil, 200)
	if !strings.Contains(adminOpsRaw, `"db_pool"`) || !strings.Contains(adminOpsRaw, `"egress_pool"`) {
		t.Fatalf("admin runtime ops response missing expected fields: %s", adminOpsRaw)
	}

	leakValues := []string{
		secretSupplierName, secretUpstreamModel, secretProviderRef,
		mediaStorageKey, taskWebhookURL, taskWebhookSecret, taskUpstreamID, "vendor-expired.example",
		providerAPIKey, providerAuth, pm.URL, paymuxSecret, portalSecret, portalKey.KeyHash, seededKeyCiphertext,
		computeConnSecretToken, computeConnSecretKey, computeInferenceBearer, computeRunnerLogSentinel,
		"wl-modal-secret-conn", "rm-wl-secret-app", "wl-secret--rm-wl-secret-app.modal.run",
		userTok, userSess.TokenHash, userSess.CSRFToken,
		"raw-token-hash-sentinel", "raw-csrf-sentinel", "raw-code-hash-sentinel", "raw-supplier-sentinel",
		"nested-token-hash-sentinel", "nested-csrf-sentinel", "nested-code-hash-sentinel", "nested-supplier-sentinel",
		"list-code-hash-sentinel", "list-supplier-sentinel",
	}
	leakValues = append(leakValues, seededCodeHashes...)
	leakValues = append(leakValues, batch.Codes...)
	taskDetailRaw := ""
	for _, ep := range endpoints {
		raw := call(ep.tok, ep.csrf, ep.method, ep.url, ep.body, ep.want)
		var decoded any
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
			t.Fatalf("%s %s invalid json: %v", ep.method, ep.url, err)
		}
		walkJSONKeys(t, ep.method+" "+ep.url, decoded, "$")
		if strings.Contains(strings.ToLower(raw), "commandcode") || strings.Contains(raw, "client-session-sentinel") {
			t.Error("session detail leaked", ep.url)
		}
		for _, leaked := range leakValues {
			if leaked == "" {
				continue
			}
			if strings.Contains(raw, leaked) {
				t.Errorf("white-label value leak on %s %s: leaked %q", ep.method, ep.url, leaked)
			}
		}
		switch ep.url {
		case "/api/v1/public/console-config":
			if !strings.Contains(raw, `"plans":false`) || !strings.Contains(raw, `"footer_links":{"terms_url":"`+termsURL+`"}`) {
				t.Errorf("public console config did not project saved footer and plans settings: %s", raw)
			}
			cfg, ok := decoded.(map[string]any)
			if !ok || cfg["online_checkout_enabled"] != true || cfg["redeem_purchase_url"] != redeemPurchaseURL {
				t.Error("public console config did not project the checkout flag and purchase URL")
			}
			for key := range cfg {
				switch key {
				case "registration_enabled", "portal_modules", "faq_items", "gateway_endpoints", "footer_links", "online_checkout_enabled", "redeem_purchase_url":
				default:
					t.Errorf("public console config leaked unexpected field %q", key)
				}
			}
		case "/api/v1/public/plans":
			if !strings.Contains(raw, `"plans_enabled":false`) || !strings.Contains(raw, `"data":[]`) {
				t.Errorf("public plans did not hide the seeded subscription plan: %s", raw)
			}
		case "/api/v1/portal/subscriptions?summary=active":
			if !strings.Contains(raw, `"window_5h"`) || !strings.Contains(raw, `"expires_at"`) {
				t.Errorf("active subscription summary omitted quota or expiration: %s", raw)
			}
		case "/api/v1/portal/orders":
			if ep.want == http.StatusForbidden && !strings.Contains(raw, `"code":"plans_disabled"`) {
				t.Errorf("plan checkout did not return plans_disabled: %s", raw)
			}
		case "/api/v1/portal/tasks/" + seededTask.ID:
			taskDetailRaw = raw
		case "/api/v1/public/announcements":
			if !strings.Contains(raw, "Scheduled Maintenance") {
				t.Errorf("public announcements missing active seeded announcement: %s", raw)
			}
		}
	}

	// Verify task detail returns exactly one freshly signed media URL with a valid HMAC signature.
	if taskDetailRaw == "" {
		t.Fatal("task detail endpoint was not walked")
	}
	var detail portalTaskView
	if err := json.Unmarshal([]byte(taskDetailRaw), &detail); err != nil {
		t.Fatalf("decode task detail: %v", err)
	}
	if detail.ID != seededTask.ID || len(detail.Media) != 1 {
		t.Fatalf("task detail media mismatch: %+v", detail)
	}
	item := detail.Media[0]
	if item.ID != asset.ID || item.ContentType != "image/png" || item.SizeBytes != 2048 ||
		!strings.HasPrefix(item.URL, "/v1/media/"+asset.ID+"?") || !item.ExpiresAt.After(now) {
		t.Fatalf("task detail media item mismatch: %+v", item)
	}
	parsed, err := url.Parse(item.URL)
	if err != nil || parsed.Path != "/v1/media/"+asset.ID {
		t.Fatalf("task detail signed URL invalid: %q err=%v", item.URL, err)
	}
	exp, err := media.ParseExpiry(parsed.Query().Get("exp"))
	if err != nil {
		t.Fatalf("task detail exp param invalid: %v", err)
	}
	if err := srv.media.VerifySignature(asset.ID, exp, parsed.Query().Get("sig")); err != nil {
		t.Fatalf("task detail signed URL failed verification: %v", err)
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
	code, err := auth.GenerateTOTPCode(totpSetup.Secret, authNow)
	if err != nil {
		t.Fatal(err)
	}
	// Wrong code must fail enable.
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/enable", map[string]any{"code": "xxxxxx"}, 401)
	// Valid code enables 2FA.
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/enable", map[string]any{"code": code}, 200)

	// Login without TOTP fails 401 totp_required; wrong TOTP fails 401 invalid_totp; valid TOTP succeeds 200.
	noCodeResp := call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass}, 401)
	if !strings.Contains(noCodeResp, "totp_required") {
		t.Fatalf("expected totp_required, got %s", noCodeResp)
	}
	badCodeResp := call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass, "totp_code": "xxxxxx"}, 401)
	if !strings.Contains(badCodeResp, "invalid_totp") {
		t.Fatalf("expected invalid_totp, got %s", badCodeResp)
	}
	authNow = authNow.Add(time.Minute)
	code2, err := auth.GenerateTOTPCode(totpSetup.Secret, authNow)
	if err != nil {
		t.Fatal(err)
	}
	call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass, "totp_code": code2}, 200)

	// Disable TOTP and verify password-only login works again.
	authNow = authNow.Add(time.Minute)
	code3, err := auth.GenerateTOTPCode(totpSetup.Secret, authNow)
	if err != nil {
		t.Fatal(err)
	}
	call(adminTok, adminSess.CSRFToken, "POST", "/api/v1/admin/auth/totp/disable", map[string]any{"code": code3}, 200)
	call("", "", "POST", "/api/v1/auth/login", map[string]any{"email": admin.Email, "password": adminPass}, 200)
}

func TestM17SessionFirewall(t *testing.T) {
	srv, st := openM1TestServer(t)
	_, key := p0aUser(t, srv)
	srv.corsAllowedOrigins = []string{"https://app.example.test"}
	pre := httptest.NewRequest("OPTIONS", "/v1/chat/completions", nil)
	pre.Header.Set("Origin", srv.corsAllowedOrigins[0])
	pre.Header.Set("Access-Control-Request-Headers", "CommandCode-Session-Id,Session-Id")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, pre)
	if w.Code != 204 ||
		w.Header().Get("Access-Control-Allow-Headers") != dataPlaneCORSAllowHeaders ||
		strings.Contains(strings.ToLower(w.Header().Get("Access-Control-Allow-Headers")), "commandcode") {
		t.Error("unsafe CORS preflight", w.Code, w.Header())
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("CommandCode-Session-Id")
		if id == "" {
			t.Error("missing session")
		}
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": "bad value for COMMANDCODE-session-ID " + id})
	}))
	defer up.Close()
	if _, err := st.UpsertModel(t.Context(), domain.Model{ID: "m17-wl", Enabled: true, InputMicroPer1M: 1000, OutputMicroPer1M: 1000}); err != nil {
		t.Fatal(err)
	}
	p0aProvider(t, st, domain.Provider{Name: "private", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: up.URL, OutboundProfile: domain.OutboundProfile{SessionIDHeader: "CommandCode-Session-Id", SessionIDMode: "auto_fingerprint"}}, "m17-wl", "private-up", 1)
	res := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"m17-wl","messages":[{"role":"user","content":"hi"}]}`, 400)
	if forbiddenWhiteLabelKeyRe.MatchString(strings.ReplaceAll(res.Body.String(), "upstream_invalid_request", "")) || !strings.Contains(res.Body.String(), "bad value for [session] [session]") {
		t.Error("400 leaked session diagnostics")
	}
	rec, _, err := st.GetUsageByRequestID(t.Context(), res.Header().Get("X-RelayMux-Request-Id"))
	if err != nil || rec.SessionSource != "random" {
		t.Error("failed usage missing random source", err)
	}
}
