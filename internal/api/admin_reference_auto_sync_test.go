package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/pricingsync"
	"github.com/RelayMux/relaymux/internal/store"
)

type refTestEnv struct {
	t      *testing.T
	srv    *Server
	st     *store.Store
	cookie string
	csrf   string
}

func newRefTestEnv(t *testing.T) *refTestEnv {
	t.Helper()
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	pass := rand.Text() + "R34!"
	admin, err := srv.AuthService().CreateUser(ctx, "sync-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, sess, err := srv.AuthService().Login(ctx, admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	env := &refTestEnv{t: t, srv: srv, st: st, cookie: token, csrf: sess.CSRFToken}
	env.call("PUT", "/api/v1/admin/settings", `{"revision":0,"base_currency":"USD","margin_floor_bps":1000,"sync_fx":false}`, http.StatusOK)
	return env
}

func (e *refTestEnv) call(method, path, body string, want int) string {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if e.cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: e.cookie})
	}
	if e.csrf != "" && method != http.MethodGet {
		req.Header.Set(auth.CSRFHeaderName, e.csrf)
	}
	w := httptest.NewRecorder()
	e.srv.ServeHTTP(w, req)
	if w.Code != want {
		e.t.Fatalf("%s %s status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

func (e *refTestEnv) applyFeed(ctx context.Context, sourceID, digest string, prices []domain.ReferencePrice, fetchErr string) pricingsync.ReferenceRefreshResult {
	e.t.Helper()
	res := pricingsync.ReferenceRefreshResult{SourceID: sourceID}
	now := time.Now().UTC()
	state, lease, err := e.st.ClaimReferenceSource(ctx, sourceID, now, time.Minute, true)
	if err != nil {
		res.Status = "failed"
		res.Error = err.Error()
		return res
	}
	res.ActiveID = state.ActiveVersionID
	if fetchErr != "" {
		_ = e.st.CompleteReferenceSource(ctx, sourceID, lease, now, now.Add(time.Hour), store.ReferenceCheck{
			Version: domain.ReferenceVersion{ParserVersion: 1},
			Failure: fetchErr,
		})
		res.Status = "failed"
		res.Error = fetchErr
		return res
	}
	var previous []domain.ReferencePrice
	if state.ActiveVersionID != "" {
		_, previous, _ = e.st.ReferenceVersion(ctx, state.ActiveVersionID)
	}
	bindings, _ := e.st.ListModelReferencePricing(ctx)
	bound := map[string]bool{}
	for _, b := range bindings {
		if b.PricingMode == domain.ReferencePricingModeFollow && b.ReferenceModel != "" {
			bound[strings.ToLower(b.ReferenceModel)] = true
		}
	}
	guard := pricingsync.EvaluateReferenceGuardrails(previous, prices, bound)
	check := store.ReferenceCheck{
		Version:        domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
		Prices:         prices,
		BreakerTripped: guard.Tripped,
		BreakerReason:  guard.Reason,
		BreakerAlerts:  guard.Alerts,
	}
	if err := e.st.CompleteReferenceSource(ctx, sourceID, lease, now, now.Add(time.Hour), check); err != nil {
		e.t.Fatalf("complete source %s: %v", sourceID, err)
	}
	updated, _ := e.st.ReferenceSource(ctx, sourceID)
	res.ActiveID = updated.ActiveVersionID
	res.PendingID = updated.PendingVersionID
	if guard.Tripped {
		res.Status = "tripped"
		res.BreakerTripped = true
		res.BreakerReason = guard.Reason
		res.BreakerAlerts = guard.Alerts
		return res
	}
	if updated.ActiveVersionID == state.ActiveVersionID {
		res.Status = "unchanged"
		return res
	}
	res.Status = "applied"
	return res
}

func makeTestDigest(seed string) string {
	return strings.Repeat(seed[:1], 64)
}

func TestAdminReferenceAutoSyncBreakerReleaseAndFirewall(t *testing.T) {
	env := newRefTestEnv(t)
	ctx := t.Context()

	// 1. Seed a fixed model and followed models (OpenAI auto, Claude, Gemini, DeepSeek).
	env.call("POST", "/api/v1/admin/models", `{
		"id":"gpt-4o","display_name":"GPT-4o","billing_mode":"per_token","modality":"llm",
		"enabled":true,"visible_in_storefront":true,
		"pricing_mode":"follow_reference","reference_model":"gpt-4o","multiplier_ppm":1000000
	}`, http.StatusOK)
	env.call("POST", "/api/v1/admin/models", `{
		"id":"claude-sonnet-4-6","display_name":"Claude Sonnet 4.6","billing_mode":"per_token","modality":"llm",
		"enabled":true,"visible_in_storefront":true,
		"pricing_mode":"follow_reference","reference_model":"claude-sonnet-4-6","multiplier_ppm":1200000
	}`, http.StatusOK)
	env.call("POST", "/api/v1/admin/models", `{
		"id":"gemini-2.5-pro","display_name":"Gemini 2.5 Pro","billing_mode":"per_token","modality":"llm",
		"enabled":true,"visible_in_storefront":true,
		"pricing_mode":"follow_reference","reference_model":"gemini-2.5-pro","multiplier_ppm":1000000
	}`, http.StatusOK)
	env.call("POST", "/api/v1/admin/models", `{
		"id":"deepseek-chat","display_name":"DeepSeek Chat","billing_mode":"per_token","modality":"llm",
		"enabled":true,"visible_in_storefront":true,
		"pricing_mode":"follow_reference","reference_model":"deepseek-chat","multiplier_ppm":1000000
	}`, http.StatusOK)
	env.call("POST", "/api/v1/admin/models", `{
		"id":"custom-fixed","display_name":"Custom Fixed","billing_mode":"per_token","modality":"llm",
		"input_micro_per_1m":9000000,"output_micro_per_1m":18000000,"enabled":true,"visible_in_storefront":true,
		"pricing_mode":"fixed","reference_model":"gpt-4o","multiplier_ppm":1000000
	}`, http.StatusOK)

	// Cold-start catalog should report fallback_active=true and 1-row-per-model.
	rawCat := env.call("GET", referenceAdminPath+"/catalog?scope=active", "", http.StatusOK)
	var cat struct {
		Scope           string                `json:"scope"`
		FallbackActive  bool                  `json:"fallback_active"`
		AutoSyncEnabled bool                  `json:"auto_sync_enabled"`
		BaseCurrency    string                `json:"base_currency"`
		Rows            []referenceCatalogRow `json:"rows"`
	}
	if err := json.Unmarshal([]byte(rawCat), &cat); err != nil {
		t.Fatal(err)
	}
	if cat.Scope != "active" || !cat.FallbackActive || cat.BaseCurrency != "USD" || len(cat.Rows) != 5 {
		t.Fatalf("unexpected cold-start catalog: %+v", cat)
	}

	// Verify /match recommends gpt-4o.
	rawMatch := env.call("GET", referenceAdminPath+"/match?model_id=openai/gpt-4o-2026-01-01", "", http.StatusOK)
	if !strings.Contains(rawMatch, `"reference_model":"gpt-4o"`) {
		t.Fatalf("expected match recommendation for gpt-4o, got %s", rawMatch)
	}

	// Toggle auto-sync on and off via PUT /auto-sync.
	env.call("PUT", referenceAdminPath+"/auto-sync", `{"enabled":true}`, http.StatusOK)
	srcAfter := env.call("GET", referenceAdminPath+"/sources", "", http.StatusOK)
	if strings.Count(srcAfter, `"enabled":true`) < 2 {
		t.Fatalf("expected all sources enabled, got %s", srcAfter)
	}

	// Verify initial white-label firewall on /api/v1/public/models and /api/v1/portal/models.
	assertWhiteLabel := func() {
		t.Helper()
		for _, path := range []string{"/api/v1/public/models"} {
			body := env.call("GET", path, "", http.StatusOK)
			for _, forbidden := range []string{"reference_pricing", "multiplier_ppm", "litellm", "breaker_status", "breaker_alerts", "resolved_source"} {
				if strings.Contains(strings.ToLower(body), forbidden) {
					t.Fatalf("white-label leak on %s: found %q in %s", path, forbidden, body)
				}
			}
		}
	}
	assertWhiteLabel()

	// 2. Normal sync updates Official (OpenAI) & LiteLLM (Claude/Gemini/DeepSeek); fixed model untouched.
	baseOfficial := []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Context: "short", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 2_500_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Context: "short", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
	}
	baseLiteLLM := []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 2_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 8_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 3_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 15_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "google", Model: "gemini-2.5-pro", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 1_250_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "google", Model: "gemini-2.5-pro", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "deepseek", Model: "deepseek-chat", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 300_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "deepseek", Model: "deepseek-chat", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 1_200_000, Basis: 1_000_000},
	}

	r1 := env.applyFeed(ctx, domain.PriceSourceOpenAIStandard, makeTestDigest("1"), baseOfficial, "")
	r2 := env.applyFeed(ctx, domain.PriceSourceLiteLLM, makeTestDigest("2"), baseLiteLLM, "")
	if r1.Status != "applied" || r2.Status != "applied" {
		t.Fatalf("expected initial baseline applied: %+v %+v", r1, r2)
	}
	env.srv.onReferenceActivated(ctx, domain.PriceSourceOpenAIStandard, r1.ActiveID)

	// Verify DeepSeek updated from LiteLLM; GPT-4o stayed Official ($2.50, not LiteLLM $2.00); fixed untouched.
	ds, _ := env.st.GetModel(ctx, "deepseek-chat")
	if ds.InputMicroPer1M != 300_000 || ds.OutputMicroPer1M != 1_200_000 {
		t.Fatalf("expected deepseek synced from litellm, got %+v", ds)
	}
	gpt, _ := env.st.GetModel(ctx, "gpt-4o")
	if gpt.InputMicroPer1M != 2_500_000 {
		t.Fatalf("expected official source to override litellm for gpt-4o, got %+v", gpt)
	}
	fixed, _ := env.st.GetModel(ctx, "custom-fixed")
	if fixed.InputMicroPer1M != 9_000_000 || fixed.OutputMicroPer1M != 18_000_000 {
		t.Fatalf("fixed model was mutated by sync: %+v", fixed)
	}

	// Normal <=50% change (+20% on gpt-4o input: 2.5 -> 3.0) auto-applies immediately.
	updatedOfficial := []domain.ReferencePrice{
		{ReferenceKey: baseOfficial[0].ReferenceKey, State: "priced", PriceMicro: 3_000_000, Basis: 1_000_000},
		{ReferenceKey: baseOfficial[1].ReferenceKey, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
	}
	r3 := env.applyFeed(ctx, domain.PriceSourceOpenAIStandard, makeTestDigest("3"), updatedOfficial, "")
	if r3.Status != "applied" {
		t.Fatalf("expected +20%% change applied, got %+v", r3)
	}
	env.srv.onReferenceActivated(ctx, domain.PriceSourceOpenAIStandard, r3.ActiveID)
	gpt, _ = env.st.GetModel(ctx, "gpt-4o")
	if gpt.InputMicroPer1M != 3_000_000 {
		t.Fatalf("expected auto-recalculated gpt-4o input=3000000, got %d", gpt.InputMicroPer1M)
	}

	// 3a. Breaker #1: Price spike > ±50% (3.0 -> 6.0 = +100%).
	spikeOfficial := []domain.ReferencePrice{
		{ReferenceKey: baseOfficial[0].ReferenceKey, State: "priced", PriceMicro: 6_000_000, Basis: 1_000_000},
		{ReferenceKey: baseOfficial[1].ReferenceKey, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
	}
	rs := env.applyFeed(ctx, domain.PriceSourceOpenAIStandard, makeTestDigest("4"), spikeOfficial, "")
	if !rs.BreakerTripped || rs.PendingID == "" {
		t.Fatalf("expected price_spike breaker tripped, got %+v", rs)
	}
	gpt, _ = env.st.GetModel(ctx, "gpt-4o")
	if gpt.InputMicroPer1M != 3_000_000 {
		t.Fatalf("tripped spike must not mutate live model price: %d", gpt.InputMicroPer1M)
	}
	// While breaker is tripped, following model reports breaker_tripped while fixed model stays fixed.
	trippedCatRaw := env.call("GET", referenceAdminPath+"/catalog?scope=active", "", http.StatusOK)
	var trippedCat struct {
		Rows []referenceCatalogRow `json:"rows"`
	}
	if err := json.Unmarshal([]byte(trippedCatRaw), &trippedCat); err != nil {
		t.Fatal(err)
	}
	statusByModel := make(map[string]string, len(trippedCat.Rows))
	for _, row := range trippedCat.Rows {
		statusByModel[row.ModelID] = row.Status
	}
	if statusByModel["gpt-4o"] != "breaker_tripped" {
		t.Fatalf("expected following gpt-4o status=breaker_tripped, got %q", statusByModel["gpt-4o"])
	}
	if statusByModel["custom-fixed"] != "fixed" {
		t.Fatalf("expected manual custom-fixed status=fixed while breaker is tripped, got %q", statusByModel["custom-fixed"])
	}
	// Release via Admin HTTP API -> immediately applies and recalculates gpt-4o!
	relBody := fmt.Sprintf(`{"version_id":%q,"reason":"confirmed vendor price update"}`, rs.PendingID)
	relResp := env.call("POST", referenceAdminPath+"/sources/"+domain.PriceSourceOpenAIStandard+"/release", relBody, http.StatusOK)
	if !strings.Contains(relResp, `"recalculated_models":1`) || !strings.Contains(relResp, `"breaker_status":"normal"`) {
		t.Fatalf("unexpected release response: %s", relResp)
	}
	gpt, _ = env.st.GetModel(ctx, "gpt-4o")
	if gpt.InputMicroPer1M != 6_000_000 {
		t.Fatalf("released breaker version did not recalculate gpt-4o: %d", gpt.InputMicroPer1M)
	}

	// 3b. Breaker #2: Non-positive price (bound model input <= 0).
	zeroOfficial := []domain.ReferencePrice{
		{ReferenceKey: baseOfficial[0].ReferenceKey, State: "priced", PriceMicro: 0, Basis: 1_000_000},
		{ReferenceKey: baseOfficial[1].ReferenceKey, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
	}
	rz := env.applyFeed(ctx, domain.PriceSourceOpenAIStandard, makeTestDigest("5"), zeroOfficial, "")
	if !rz.BreakerTripped {
		t.Fatalf("expected non_positive_price breaker tripped, got %+v", rz)
	}
	// Dismiss via Admin HTTP API -> keeps active price intact.
	disBody := fmt.Sprintf(`{"version_id":%q,"reason":"bad upstream zero row"}`, rz.PendingID)
	env.call("POST", referenceAdminPath+"/sources/"+domain.PriceSourceOpenAIStandard+"/dismiss", disBody, http.StatusOK)
	gpt, _ = env.st.GetModel(ctx, "gpt-4o")
	if gpt.InputMicroPer1M != 6_000_000 {
		t.Fatalf("dismissed breaker changed live model price: %d", gpt.InputMicroPer1M)
	}

	// 3c. Breaker #3: Coverage drop > 25% (8 entries -> 2 entries = -75%).
	shrunkLiteLLM := baseLiteLLM[:2]
	rc := env.applyFeed(ctx, domain.PriceSourceLiteLLM, makeTestDigest("6"), shrunkLiteLLM, "")
	if !rc.BreakerTripped || rc.PendingID == "" {
		t.Fatalf("expected coverage_drop breaker tripped, got %+v", rc)
	}
	ds, _ = env.st.GetModel(ctx, "deepseek-chat")
	if ds.InputMicroPer1M != 300_000 {
		t.Fatalf("coverage drop must not clear live model price: %+v", ds)
	}
	env.call("POST", referenceAdminPath+"/sources/"+domain.PriceSourceLiteLLM+"/dismiss",
		fmt.Sprintf(`{"version_id":%q,"reason":"truncated feed"}`, rc.PendingID), http.StatusOK)

	// 4. Remote failure / 500 retains last active version and never zeroes prices.
	rf := env.applyFeed(ctx, domain.PriceSourceLiteLLM, "", nil, "reference feed HTTP 500")
	if rf.Status != "failed" {
		t.Fatalf("expected failed status, got %+v", rf)
	}
	liteState, _ := env.st.ReferenceSource(ctx, domain.PriceSourceLiteLLM)
	if liteState.ActiveVersionID != r2.ActiveID {
		t.Fatalf("failed fetch cleared active_version_id: %s != %s", liteState.ActiveVersionID, r2.ActiveID)
	}
	ds, _ = env.st.GetModel(ctx, "deepseek-chat")
	if ds.InputMicroPer1M != 300_000 {
		t.Fatalf("failed fetch zeroed deepseek price: %+v", ds)
	}

	// 5. Verify audit logs recorded auto_sync_applied, breaker_tripped, breaker_released, breaker_dismissed, recalculated.
	logs := env.call("GET", "/api/v1/admin/audit-logs?limit=100", "", http.StatusOK)
	for _, action := range []string{
		"price_reference.auto_sync_applied",
		"price_reference.breaker_tripped",
		"price_reference.breaker_released",
		"price_reference.breaker_dismissed",
		"model.reference_price_recalculated",
		"price_reference.configure_all",
	} {
		if !strings.Contains(logs, action) {
			t.Fatalf("expected audit action %q in logs: %s", action, logs)
		}
	}

	// 6. Verify admin model list includes reference_pricing while public/portal surfaces do not.
	adminList := env.call("GET", "/api/v1/admin/models", "", http.StatusOK)
	if !strings.Contains(adminList, `"reference_pricing"`) || !strings.Contains(adminList, `"follow_reference"`) {
		t.Fatalf("admin model list missing reference_pricing: %s", adminList)
	}
	userPass := rand.Text() + "U34!"
	user, err := env.srv.AuthService().CreateUser(ctx, "sync-user@example.test", userPass, domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, userTok, _, err := env.srv.AuthService().Login(ctx, user.Email, userPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/public/models", "/api/v1/portal/models"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if strings.HasPrefix(path, "/api/v1/portal/") {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: userTok})
		}
		w := httptest.NewRecorder()
		env.srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, w.Code, w.Body.String())
		}
		lower := strings.ToLower(w.Body.String())
		for _, forbidden := range []string{"reference_pricing", "multiplier_ppm", "litellm", "breaker_status", "breaker_alerts", "resolved_source"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("white-label firewall violation on %s: leaked %q", path, forbidden)
			}
		}
	}
}

func TestAdminReferenceMarginFloorAndSyncEndpoint(t *testing.T) {
	env := newRefTestEnv(t)
	ctx := t.Context()

	// Seed a provider and route whose upstream cost is $2.50/1M input, $10.00/1M output.
	prov, err := env.st.CreateProvider(ctx, domain.Provider{
		Name: "cost-check-provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://upstream.example.test", APIKey: "sk-test", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Follow gpt-4o at 1.0x from builtin fallback ($2.50 in / $10.00 out).
	env.call("POST", "/api/v1/admin/models", `{
		"id":"margin-guard-model","display_name":"Margin Guard","billing_mode":"per_token","modality":"llm",
		"enabled":true,"pricing_mode":"follow_reference","reference_model":"gpt-4o","multiplier_ppm":1000000
	}`, http.StatusOK)

	// Cost of $2.50/1M vs retail $2.50/1M fails 10% margin floor (409 margin_inversion).
	env.call("POST", "/api/v1/admin/models/margin-guard-model/routes", fmt.Sprintf(`{
		"provider_id":%q,"upstream_model":"gpt-4o","enabled":true,
		"cost_spec_json":"{\"v\":1,\"currency\":\"USD\",\"items\":[{\"meter\":\"input_tokens\",\"basis\":1000000,\"tiers\":[{\"price_micro\":2500000}]},{\"meter\":\"output_tokens\",\"basis\":1000000,\"tiers\":[{\"price_micro\":10000000}]}]}"
	}`, prov.ID), http.StatusConflict)

	// Cost of $2.00/$8.00 passes 10% margin floor.
	env.call("POST", "/api/v1/admin/models/margin-guard-model/routes", fmt.Sprintf(`{
		"provider_id":%q,"upstream_model":"gpt-4o","enabled":true,
		"cost_spec_json":"{\"v\":1,\"currency\":\"USD\",\"items\":[{\"meter\":\"input_tokens\",\"basis\":1000000,\"tiers\":[{\"price_micro\":2000000}]},{\"meter\":\"output_tokens\",\"basis\":1000000,\"tiers\":[{\"price_micro\":8000000}]}]}"
	}`, prov.ID), http.StatusCreated)

	// Updating follow_reference multiplier to 0.5x drops retail below cost -> blocked by validateRetail (409).
	env.call("POST", "/api/v1/admin/models", `{
		"id":"margin-guard-model","display_name":"Margin Guard","billing_mode":"per_token","modality":"llm",
		"enabled":true,"retail_revision":0,"pricing_mode":"follow_reference","reference_model":"gpt-4o","multiplier_ppm":500000
	}`, http.StatusConflict)

	// Verify router MarginEvaluator still marks a lossy route after upstream/retail drift.
	m, _ := env.st.GetModel(ctx, "margin-guard-model")
	m.InputMicroPer1M = 1_500_000
	m.OutputMicroPer1M = 6_000_000
	pc, err := pricing.LoadPriceContext(ctx, env.st, m)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := env.st.ListRoutesForModel(ctx, m.ID, false)
	if err != nil || len(routes) != 1 {
		t.Fatalf("expected 1 route, got %d err=%v", len(routes), err)
	}
	dec := env.srv.evaluator(ctx, pc)(m, routes[0])
	if !dec.IsLossy {
		t.Fatalf("expected router MarginEvaluator to block lossy dispatch, got %+v", dec)
	}

	// Verify POST /sync endpoint returns structured per-source results even when remote is unreachable.
	env.srv.pricingsync = pricingsync.NewService(env.st, egress.NewPool(egress.Options{DialTimeout: 50 * time.Millisecond}))
	syncResp := env.call("POST", referenceAdminPath+"/sync", `{"source_id":"openai-standard"}`, http.StatusOK)
	if !strings.Contains(syncResp, `"source_id":"openai-standard"`) || !strings.Contains(syncResp, `"results"`) {
		t.Fatalf("unexpected sync response: %s", syncResp)
	}

	// Invalid source_id returns 404.
	env.call("POST", referenceAdminPath+"/sync", `{"source_id":"nonexistent-source"}`, http.StatusNotFound)

	// follow_reference on non-per_token billing modes must be rejected with 400.
	env.call("POST", "/api/v1/admin/models", `{
		"id":"bad-per-call-follow","display_name":"Bad Follow","billing_mode":"per_call","modality":"llm",
		"fixed_micro":100000,"enabled":true,"pricing_mode":"follow_reference","reference_model":"gpt-4o","multiplier_ppm":1000000
	}`, http.StatusBadRequest)
	env.call("POST", "/api/v1/admin/models", `{
		"id":"bad-items-follow","display_name":"Bad Items Follow","billing_mode":"items","modality":"llm",
		"enabled":true,"pricing_mode":"follow_reference","reference_model":"gpt-4o","multiplier_ppm":1000000
	}`, http.StatusBadRequest)
}
