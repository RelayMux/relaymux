package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
	"modernc.org/sqlite"
)

func TestM10AdminModelMargins(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	pass := rand.Text() + "A1!"
	user, err := srv.AuthService().CreateUser(ctx, "m10@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := srv.AuthService().Login(ctx, user.Email, pass, "127.0.0.1", "m10")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: user.ID}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY, MarginFloorBPS: 1000}); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "m10", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "http://127.0.0.1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	createModel := func(id string) {
		t.Helper()
		if _, err := st.UpsertModel(ctx, domain.Model{ID: id, BillingMode: domain.BillingPerCall, FixedMicro: 10_000_000, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	addRoute := func(id, spec string, priority int, enabled, override bool, drain domain.RouteDrainState) {
		t.Helper()
		if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: id, ProviderID: p.ID, UpstreamModel: fmt.Sprintf("%s-%d", id, priority), CostSpecJSON: spec, Priority: priority, Enabled: enabled, AllowLossyFailover: override, DrainState: drain}); err != nil {
			t.Fatal(err)
		}
	}
	callCost := func(currency string, micro int64) string {
		return fmt.Sprintf(`{"v":1,"currency":%q,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":%d}]}]}`, currency, micro)
	}
	var selects atomic.Int64
	conn, err := st.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthSelect {
				selects.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	type margin struct {
		Status            string `json:"status"`
		RouteCount        int    `json:"route_count"`
		EnabledRouteCount int    `json:"enabled_route_count"`
		Currency          string `json:"primary_cost_currency"`
		Primary           string `json:"primary_cost_summary"`
		Min               *int64 `json:"min_margin_bps"`
		Max               *int64 `json:"max_margin_bps"`
		Override          bool   `json:"has_lossy_override"`
	}
	list := func() (map[string]*margin, int64) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/models", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		w := httptest.NewRecorder()
		before := selects.Load()
		srv.ServeHTTP(w, req)
		count := selects.Load() - before
		var out struct {
			Data []struct {
				domain.Model
				Margin *margin `json:"margin_summary"`
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("models list returned %d: %s", w.Code, w.Body)
		}
		results := make(map[string]*margin, len(out.Data))
		for _, model := range out.Data {
			if model.FixedMicro != 10_000_000 || model.Margin == nil {
				t.Fatalf("%s: expected unchanged model fields and margin_summary, got %+v", model.ID, model)
			}
			results[model.ID] = model.Margin
		}
		return results, count
	}

	createModel("fx")
	addRoute("fx", callCost("USD", 1_000_000), 1, true, false, "")
	initial, baseline := list()
	if got := initial["fx"]; got == nil || got.Status != "cost_unknown" {
		t.Fatalf("missing FX: %+v", got)
	}
	now := time.Now().UTC()
	if _, err := st.RecordFX(ctx, actor, domain.FXQuote{RatePPM: 7_000_000, Source: "fixture", QuotedAt: now, FetchedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"low", "loss", "override", "unknown", "none", "monthly", "guard-floor"} {
		createModel(id)
	}
	addRoute("fx", callCost("CNY", 3_000_000), 2, true, false, "")
	addRoute("fx", "{}", 0, false, true, "")
	addRoute("low", callCost("CNY", 9_500_000), 1, true, false, "")
	addRoute("loss", callCost("CNY", 11_000_000), 1, true, false, "")
	addRoute("override", callCost("CNY", 12_000_000), 1, true, true, "")
	addRoute("override", "{}", 2, true, false, "")
	addRoute("unknown", "{}", 1, true, false, "")
	addRoute("none", callCost("USD", 1_000_000), 1, true, true, domain.RouteDrainDraining)
	addRoute("monthly", `{"v":1,"currency":"USD","monthly_fee_micro":100000000}`, 1, true, false, "")
	addRoute("guard-floor", callCost("CNY", 9_000_001), 1, true, false, "")
	for i := range 24 {
		id := fmt.Sprintf("extra-%02d", i)
		createModel(id)
		addRoute(id, callCost("CNY", 1_000_000), 1, true, false, "")
	}
	got, count := list()
	if count != baseline || count < 4 || len(got) != 32 {
		t.Fatalf("list used %d SELECTs for %d models vs %d SELECTs for one model", count, len(got), baseline)
	}
	t.Logf("%d SELECTs with one model and %d SELECTs with %d models", baseline, count, len(got))
	for id, want := range map[string]string{"fx": "healthy", "low": "low_margin", "loss": "lossy", "override": "lossy", "unknown": "cost_unknown", "none": "no_routes", "monthly": "healthy", "guard-floor": "low_margin"} {
		if got[id].Status != want {
			t.Errorf("%s: status=%s want %s", id, got[id].Status, want)
		}
	}
	if fx := got["fx"]; fx.RouteCount != 3 || fx.EnabledRouteCount != 2 || fx.Currency != "USD" || fx.Primary == "" || fx.Min == nil || *fx.Min != 3000 || fx.Max == nil || *fx.Max != 7000 || fx.Override {
		t.Errorf("FX summary: %+v", fx)
	}
	if got["loss"].Override || !got["override"].Override || got["none"].EnabledRouteCount != 0 || got["monthly"].Primary == "" || got["monthly"].Min != nil {
		t.Errorf("unexpected override, drain, or monthly summary")
	}
}

func TestM101CrossMeterAndSpecMarginSummary(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	pass := rand.Text() + "A1!"
	user, err := srv.AuthService().CreateUser(ctx, "m101@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := srv.AuthService().Login(ctx, user.Email, pass, "127.0.0.1", "m101")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: user.ID}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY, MarginFloorBPS: 1500}); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "m101-p", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "http://127.0.0.1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// Resolution-tiered video retail: 480p ¥0.25/s, 720p ¥0.45/s, 1080p ¥0.95/s.
	retailJSON := `{"v":1,"specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_video_ms","basis":1000,"when":{"resolution":"480p"},"tiers":[{"price_micro":250000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"720p"},"tiers":[{"price_micro":450000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":950000}]}]}`
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:             "seedance-mixed",
		Modality:       domain.ModalityVideo,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: retailJSON,
		Enabled:        true,
	}); err != nil {
		t.Fatal(err)
	}
	// Route 1 (priority 1): Volcengine token-billed ¥15/1M out (480p: 10k->40%, 720p: 22k->26.67%, 1080p: 50k->21.05%).
	routeTok := `{"v":1,"currency":"CNY","specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_tokens","basis":1000000,"max_per_unit":10000,"when":{"resolution":"480p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":22000,"when":{"resolution":"720p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":50000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":15000000}]}]}`
	// Route 2 (priority 2): Native per-second supplier (480p: ¥0.15/s->40%, 720p: ¥0.30/s->33.3%, 1080p: ¥0.85/s->10.52% < 15% floor!).
	routeSec := `{"v":1,"currency":"CNY","specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_video_ms","basis":1000,"when":{"resolution":"480p"},"tiers":[{"price_micro":150000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"720p"},"tiers":[{"price_micro":300000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":850000}]}]}`
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "seedance-mixed", ProviderID: p.ID, UpstreamModel: "seedance-tok", CostSpecJSON: routeTok, Priority: 1, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "seedance-mixed", ProviderID: p.ID, UpstreamModel: "seedance-sec", CostSpecJSON: routeSec, Priority: 2, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/models", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	var out struct {
		Data []struct {
			ID     string              `json:"id"`
			Margin *ModelMarginSummary `json:"margin_summary"`
		} `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Data) != 1 || out.Data[0].Margin == nil {
		t.Fatalf("unexpected response %d: %s", w.Code, w.Body)
	}
	mg := out.Data[0].Margin
	// Worst tier across both routes is Route 2's 1080p (10.52% = 1052 bps), below 15% floor -> low_margin.
	if mg.Status != "low_margin" {
		t.Fatalf("expected low_margin from worst 1080p tier, got %+v", mg)
	}
	if mg.MinMarginBPS == nil || *mg.MinMarginBPS != 1052 {
		t.Fatalf("expected min_margin_bps=1052, got %+v", mg.MinMarginBPS)
	}
	if mg.PrimaryCostSummary != "¥15.00 / 1M out" {
		t.Fatalf("expected crisp primary cost summary, got %q", mg.PrimaryCostSummary)
	}
}

func BenchmarkM10AdminModelMargins100(b *testing.B) {
	ctx := b.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "test"}, domain.CommerceSettings{BaseCurrency: domain.CNY, MarginFloorBPS: 1000}); err != nil {
		b.Fatal(err)
	}
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "bench", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "http://127.0.0.1", Enabled: true})
	if err != nil {
		b.Fatal(err)
	}
	const spec = `{"v":1,"currency":"CNY","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":2000000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":6000000}]}]}`
	for i := range 100 {
		id := fmt.Sprintf("m10-%03d", i)
		if _, err := st.UpsertModel(ctx, domain.Model{ID: id, BillingMode: domain.BillingPerToken, InputMicroPer1M: 10_000_000, OutputMicroPer1M: 15_000_000, Enabled: true}); err != nil {
			b.Fatal(err)
		}
		for priority := range 2 {
			if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: id, ProviderID: p.ID, UpstreamModel: fmt.Sprintf("%s-%d", id, priority), CostSpecJSON: spec, Priority: priority, Enabled: true}); err != nil {
				b.Fatal(err)
			}
		}
	}
	srv := &Server{fullStore: st}
	for b.Loop() {
		items, err := srv.adminModelsWithMargins(ctx)
		if err != nil || len(items) != 100 {
			b.Fatalf("list returned %d models: %v", len(items), err)
		}
	}
}
