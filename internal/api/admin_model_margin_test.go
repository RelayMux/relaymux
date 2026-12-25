package api

import (
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestAdminModelMarginPrimaryRoute(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "test"}, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "North", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "http://127.0.0.1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"missing", "zero", "none"} {
		if _, err := st.UpsertModel(ctx, domain.Model{ID: id, BillingMode: domain.BillingPerCall, FixedMicro: 1_000_000, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	const zero = `{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":0}]}]}`
	for _, route := range []domain.ModelRoute{
		{ID: "later", ModelID: "missing", Priority: 3, Enabled: true, CostSpecJSON: zero},
		{ID: "b-tied", ModelID: "missing", Priority: 2, Enabled: true, CostSpecJSON: zero},
		{ID: "a-tied", ModelID: "missing", Priority: 2, Enabled: true, CostSpecJSON: "{}"},
		{ID: "draining", ModelID: "missing", Priority: 1, Enabled: true, DrainState: domain.RouteDrainDraining, CostSpecJSON: zero},
		{ID: "disabled", ModelID: "missing", Priority: 0, CostSpecJSON: zero},
		{ID: "zero-first", ModelID: "zero", Priority: 0, Enabled: true, CostSpecJSON: zero},
		{ID: "none-disabled", ModelID: "none", Priority: 0, CostSpecJSON: zero},
	} {
		route.ProviderID = provider.ID
		route.UpstreamModel = route.ID + "-upstream"
		if _, err := st.CreateRoute(ctx, route); err != nil {
			t.Fatal(err)
		}
	}
	models, err := srv.adminModelsWithMargins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]*ModelMarginSummary)
	for _, model := range models {
		if model.FixedMicro != 1_000_000 || model.MarginSummary == nil {
			t.Fatalf("unexpected model response: %+v", model)
		}
		byID[model.ID] = model.MarginSummary
	}
	missing := byID["missing"]
	if missing == nil || missing.PrimaryRouteID != "a-tied" || missing.PrimaryPriority == nil || *missing.PrimaryPriority != 2 ||
		missing.PrimaryProviderID != provider.ID || missing.PrimaryProviderName != provider.Name || missing.PrimaryUpstreamModel != "a-tied-upstream" ||
		missing.PrimaryCostSpecJSON == nil || *missing.PrimaryCostSpecJSON != "{}" || missing.PrimaryCostCurrency != "" || missing.PrimaryCostSummary != "" ||
		missing.Status != "cost_unknown" || missing.RouteCount != 5 || missing.EnabledRouteCount != 3 {
		t.Fatalf("missing primary cost: %+v", missing)
	}
	configured := byID["zero"]
	if configured == nil || configured.PrimaryRouteID != "zero-first" || configured.PrimaryPriority == nil || *configured.PrimaryPriority != 0 ||
		configured.PrimaryCostSpecJSON == nil || *configured.PrimaryCostSpecJSON != zero || configured.PrimaryCostCurrency != domain.USD ||
		configured.PrimaryCostSummary != "$0.00 / call" || configured.Status != "healthy" || configured.MinMarginBPS == nil || *configured.MinMarginBPS != 10000 ||
		configured.MaxMarginBPS == nil || *configured.MaxMarginBPS != 10000 || configured.HasLossyOverride {
		t.Fatalf("configured zero: %+v", configured)
	}
	none := byID["none"]
	if none == nil || none.PrimaryRouteID != "" || none.PrimaryPriority != nil || none.PrimaryCostSpecJSON != nil || none.Status != "no_routes" || none.RouteCount != 1 {
		t.Fatalf("no primary: %+v", none)
	}
}
