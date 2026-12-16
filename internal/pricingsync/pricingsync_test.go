package pricingsync

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openSyncStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestParseNewAPIPricingGuards(t *testing.T) {
	ratioJSON := []byte(`{
		"model_ratio": {"model-ok": 1.25, "model-div": 1.0},
		"completion_ratio": {"model-ok": 4.0, "model-div": 2.0}
	}`)
	rc, err := ParseRatioConfig(ratioJSON)
	if err != nil {
		t.Fatal(err)
	}

	pricingJSON := []byte(`{
		"success": true,
		"group_ratio": {"default": 1.0, "vip": 0.8},
		"data": [
			{"model_name": "model-ok", "quota_type": 0, "model_ratio": 1.25, "completion_ratio": 4.0, "cache_ratio": 0.5},
			{"model_name": "model-missing", "quota_type": 0, "model_ratio": 1.5},
			{"model_name": "model-expr", "quota_type": 0, "model_ratio": "1.5*2", "completion_ratio": 2.0},
			{"model_name": "model-zero", "quota_type": 0, "model_ratio": 0, "completion_ratio": 2.0},
			{"model_name": "model-div", "quota_type": 0, "model_ratio": 1.0, "completion_ratio": 3.0},
			{"model_name": "model-qt9", "quota_type": 9, "model_price": 0.5},
			{"model_name": "model-call", "quota_type": 1, "model_price": 0.04}
		]
	}`)

	snap, err := ParseNewAPIPricing(pricingJSON, &rc)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Models["model-ok"].MissingMultiplier || snap.Models["model-ok"].RatioDiverged || snap.Models["model-ok"].UnsupportedReason != "" {
		t.Fatalf("expected clean model-ok, got %+v", snap.Models["model-ok"])
	}
	if !snap.Models["model-missing"].MissingMultiplier {
		t.Fatalf("expected missing multiplier flag: %+v", snap.Models["model-missing"])
	}
	if snap.Models["model-expr"].UnsupportedReason == "" {
		t.Fatalf("expected expression rejected: %+v", snap.Models["model-expr"])
	}
	if !snap.Models["model-zero"].NonPositivePricing {
		t.Fatalf("expected non-positive rejected: %+v", snap.Models["model-zero"])
	}
	if !snap.Models["model-div"].RatioDiverged {
		t.Fatalf("expected >5%% ratio divergence flagged: %+v", snap.Models["model-div"])
	}
	if snap.Models["model-qt9"].UnsupportedReason == "" {
		t.Fatalf("expected unsupported quota_type flagged: %+v", snap.Models["model-qt9"])
	}
	if snap.Models["model-call"].QuotaType != 1 || snap.Models["model-call"].NonPositivePricing {
		t.Fatalf("expected valid per-call model: %+v", snap.Models["model-call"])
	}
}

func TestPreviewDiffGuardsAndSSRF(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/pricing", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"group_ratio": {"default": 1.0},
			"data": [
				{"model_name": "up-ok", "quota_type": 0, "model_ratio": 1.25, "completion_ratio": 4.0},
				{"model_name": "up-jump", "quota_type": 0, "model_ratio": 10.0, "completion_ratio": 4.0},
				{"model_name": "up-div", "quota_type": 0, "model_ratio": 1.0, "completion_ratio": 5.0},
				{"model_name": "up-locked", "quota_type": 0, "model_ratio": 1.5, "completion_ratio": 4.0}
			]
		}`))
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	st := openSyncStore(t)
	ctx := context.Background()
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "newapi-upstream",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      ts.URL + "/v1",
		APIKey:       "secret-upstream-key",
		Enabled:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"m-ok", "m-jump", "m-div", "m-locked"} {
		if _, err := st.UpsertModel(ctx, domain.Model{ID: id, BillingMode: domain.BillingPerToken, InputMicroPer1M: 10_000_000, OutputMicroPer1M: 40_000_000, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}

	baseCost := `{"v":1,"currency":"USD","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":2000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":8000000}]}]}`
	rOK, _ := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "m-ok", ProviderID: prov.ID, UpstreamModel: "up-ok", CostSpecJSON: baseCost, Enabled: true})
	rJump, _ := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "m-jump", ProviderID: prov.ID, UpstreamModel: "up-jump", CostSpecJSON: baseCost, Enabled: true})
	rDiv, _ := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "m-div", ProviderID: prov.ID, UpstreamModel: "up-div", CostSpecJSON: baseCost, Enabled: true})
	rLocked, _ := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "m-locked", ProviderID: prov.ID, UpstreamModel: "up-locked", CostSpecJSON: baseCost, Enabled: true})

	// 1. SSRF guard enabled blocks loopback feed URL!
	strictSvc := NewService(st, egress.NewPool(egress.Options{}))
	if _, err := strictSvc.Preview(ctx, prov.ID, &SyncConfig{Currency: domain.USD}); !errors.Is(err, domain.ErrEgressBlocked) {
		t.Fatalf("expected SSRF block on loopback pricing URL, got %v", err)
	}

	// 2. Allowed test egress verifies diff guards.
	svc := NewService(st, egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	preview, err := svc.Preview(ctx, prov.ID, &SyncConfig{
		Currency:     domain.USD,
		LockedRoutes: []string{rLocked.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]RouteDiff{}
	for _, d := range preview.Routes {
		byID[d.RouteID] = d
	}
	if byID[rOK.ID].Status != "ready" || byID[rOK.ID].ProposedInput != 2_500_000 || byID[rOK.ID].ProposedOutput != 10_000_000 {
		t.Fatalf("expected ready 2.5M/10M for rOK, got %+v", byID[rOK.ID])
	}
	if byID[rJump.ID].Status != "blocked_jump" {
		t.Fatalf("expected blocked_jump (10x jump) for rJump, got %+v", byID[rJump.ID])
	}
	if byID[rDiv.ID].Status != "blocked_divergence" {
		t.Fatalf("expected blocked_divergence (5.0 vs 4.0 ratio) for rDiv, got %+v", byID[rDiv.ID])
	}
	if byID[rLocked.ID].Status != "skipped_locked" {
		t.Fatalf("expected skipped_locked for rLocked, got %+v", byID[rLocked.ID])
	}
}
