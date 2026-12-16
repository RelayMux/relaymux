package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricingsync"
)

func TestAdminPricingSyncPreviewAndApply(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	pass := rand.Text() + "S1!"
	admin, err := srv.AuthService().CreateUser(ctx, "sync-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, sess, err := srv.AuthService().Login(ctx, admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, body any, want int) string {
		t.Helper()
		raw := ""
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(b)
		}
		req := httptest.NewRequest(method, "/api/v1/admin/"+path, strings.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		req.Header.Set(auth.CSRFHeaderName, sess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}

	call("PUT", "settings", domain.CommerceSettings{BaseCurrency: domain.USD}, 200)

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"group_ratio": {"default": 1.0},
			"data": [
				{"model_name": "gpt-sync", "quota_type": 0, "model_ratio": 1.25, "completion_ratio": 4.0},
				{"model_name": "gpt-lossy", "quota_type": 0, "model_ratio": 10.0, "completion_ratio": 4.0}
			]
		}`))
	}))
	defer up.Close()

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "sync-prov",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      up.URL + "/v1",
		APIKey:       "k",
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mSafe := domain.Model{ID: "m-sync-safe", BillingMode: domain.BillingPerToken, InputMicroPer1M: 5_000_000, OutputMicroPer1M: 20_000_000, Enabled: true}
	mTight := domain.Model{ID: "m-sync-tight", BillingMode: domain.BillingPerToken, InputMicroPer1M: 5_000_000, OutputMicroPer1M: 20_000_000, Enabled: true}
	call("POST", "models", mSafe, 200)
	call("POST", "models", mTight, 200)

	initCost := `{"v":1,"currency":"USD","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":2000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":8000000}]}]}`
	rSafe, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: mSafe.ID, ProviderID: prov.ID, UpstreamModel: "gpt-sync", CostSpecJSON: initCost, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	rTight, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: mTight.ID, ProviderID: prov.ID, UpstreamModel: "gpt-lossy", CostSpecJSON: initCost, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	rawPrev := call("POST", "providers/"+prov.ID+"/pricing-sync/preview", map[string]any{"currency": "USD"}, 200)
	var prev pricingsync.PreviewResult
	if err := json.Unmarshal([]byte(rawPrev), &prev); err != nil {
		t.Fatal(err)
	}
	var safeDiff pricingsync.RouteDiff
	for _, d := range prev.Routes {
		if d.RouteID == rSafe.ID {
			safeDiff = d
		}
	}
	if safeDiff.Status != "ready" {
		t.Fatalf("expected ready diff, got %+v", safeDiff)
	}

	// Missing confirm must be rejected.
	call("POST", "providers/"+prov.ID+"/pricing-sync/apply", map[string]any{
		"confirm": false,
		"updates": []map[string]any{{"route_id": rSafe.ID, "cost_revision": rSafe.CostRevision, "cost_spec_json": safeDiff.ProposedCostSpec}},
	}, 400)

	// Margin inversion must return 409 and leave routes untouched.
	lossySpec := `{"v":1,"currency":"USD","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":20000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":80000000}]}]}`
	call("POST", "providers/"+prov.ID+"/pricing-sync/apply", map[string]any{
		"confirm": true,
		"updates": []map[string]any{{"route_id": rTight.ID, "cost_revision": rTight.CostRevision, "cost_spec_json": lossySpec}},
	}, 409)

	// Valid confirmed apply succeeds, increments cost_revision, and records audit log.
	call("POST", "providers/"+prov.ID+"/pricing-sync/apply", map[string]any{
		"confirm": true,
		"updates": []map[string]any{{"route_id": rSafe.ID, "cost_revision": rSafe.CostRevision, "cost_spec_json": safeDiff.ProposedCostSpec}},
	}, 200)

	// Replaying with stale revision returns 409 conflict.
	call("POST", "providers/"+prov.ID+"/pricing-sync/apply", map[string]any{
		"confirm": true,
		"updates": []map[string]any{{"route_id": rSafe.ID, "cost_revision": rSafe.CostRevision, "cost_spec_json": safeDiff.ProposedCostSpec}},
	}, 409)

	updated, err := st.GetRoute(ctx, rSafe.ID)
	if err != nil || updated.CostRevision != rSafe.CostRevision+1 {
		t.Fatalf("expected bumped revision, got %+v %v", updated, err)
	}
	audits := call("GET", "audit-logs", nil, 200)
	if !strings.Contains(audits, "pricing_sync.apply") {
		t.Fatalf("expected pricing_sync.apply audit entry, got %s", audits)
	}
}
