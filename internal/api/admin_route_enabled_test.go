package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminRouteEnabledAccessAndPayload(t *testing.T) {
	srv, st := openM1TestServer(t)
	admin := m6SessionLogin(t, srv, st, "route-admin@example.test", rand.Text()+"A1!", domain.RoleAdmin, "192.0.2.1:1234", "route-test")
	user := m6SessionLogin(t, srv, st, "route-user@example.test", rand.Text()+"A1!", domain.RoleUser, "192.0.2.2:1234", "route-test")
	const path = "/api/v1/admin/routes/missing/enabled"
	const valid = `{"enabled":false,"cost_revision":1}`
	m6SessionCall(t, srv, "PATCH", path, valid, "", "", http.StatusUnauthorized)
	m6SessionCall(t, srv, "PATCH", path, valid, user.token, user.csrf, http.StatusForbidden)
	m6SessionCall(t, srv, "PATCH", path, valid, admin.token, "", http.StatusForbidden)
	m6SessionCall(t, srv, "PATCH", path, valid, admin.token, "incorrect", http.StatusForbidden)
	for _, body := range []string{
		`{"cost_revision":1}`,
		`{"enabled":null,"cost_revision":1}`,
		`{"enabled":"true","cost_revision":1}`,
		`{"enabled":false}`,
		`{"enabled":false,"cost_revision":-1}`,
		`{"enabled":false,"cost_revision":1.5}`,
		`{"enabled":false,"cost_revision":1,"weight":200}`,
		valid + ` {}`,
	} {
		m6SessionCall(t, srv, "PATCH", path, body, admin.token, admin.csrf, http.StatusBadRequest)
	}
	m6SessionCall(t, srv, "PATCH", path, valid, admin.token, admin.csrf, http.StatusNotFound)
}

const routeToggleCost = `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":1000}]}]}`

func routeToggleFixture(t *testing.T) (*Server, *store.Store, m6SessionActor, domain.Model) {
	t.Helper()
	srv, st := openM1TestServer(t)
	admin := m6SessionLogin(t, srv, st, "route-admin@example.test", rand.Text()+"A1!", domain.RoleAdmin, "192.0.2.1:1234", "route-test")
	_, err := st.SaveCommerceSettings(t.Context(), domain.Actor{UserID: admin.user.ID}, domain.CommerceSettings{BaseCurrency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	model, err := st.UpsertModel(t.Context(), domain.Model{
		ID: "toggle-model", Enabled: true, AccessMode: domain.AccessPublic, RoutingStrategy: domain.RoutingFailover,
		BillingMode: domain.BillingPerCall, FixedMicro: 5000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return srv, st, admin, model
}

func patchRouteEnabled(t *testing.T, srv *Server, admin m6SessionActor, route domain.ModelRoute, enabled bool, want int) *httptest.ResponseRecorder {
	t.Helper()
	return m6SessionCall(t, srv, "PATCH", "/api/v1/admin/routes/"+route.ID+"/enabled",
		fmt.Sprintf(`{"enabled":%t,"cost_revision":%d}`, enabled, route.CostRevision), admin.token, admin.csrf, want)
}

func TestAdminRouteEnabledPreservesConfiguration(t *testing.T) {
	srv, st, admin, model := routeToggleFixture(t)
	ctx := t.Context()
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "toggle-provider", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	provider, err = st.GetProvider(ctx, provider.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	otherModel, err := st.UpsertModel(ctx, domain.Model{ID: "other-model", Enabled: true, BillingMode: domain.BillingPerCall, FixedMicro: 3000})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: otherModel.ID, ProviderID: provider.ID, UpstreamModel: "other", CostSpecJSON: routeToggleCost, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "upstream", Enabled: true, Priority: 7, Weight: 43, Zone: "cn",
		CostSpecJSON: `{"v":1,"currency":"CNY","monthly_fee_micro":20000}`, MonthlyContractID: "invoice-a",
		PluginID: "fixture-plugin", PluginConfigJSON: `{"mode":"fixture"}`, AllowLossyFailover: true, DrainState: domain.RouteDrainDraining,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkMonthly := func(enabled bool) {
		t.Helper()
		active, err := st.MonthlyContractRoutes(ctx)
		if err != nil || active[route.ID] != enabled {
			t.Fatalf("monthly contract route active=%v, want %v: %v", active, enabled, err)
		}
	}
	checkMonthly(true)
	disabled := decodeToggledRoute(t, patchRouteEnabled(t, srv, admin, route, false, http.StatusOK))
	checkMonthly(false)
	assertToggledRoute(t, route, disabled, false)

	// The full edit accepts the new revision, and a stale toggle cannot overwrite it.
	edit := disabled
	edit.Weight++
	body, err := json.Marshal(edit)
	if err != nil {
		t.Fatal(err)
	}
	edited := decodeToggledRoute(t, m6SessionCall(t, srv, "PUT", "/api/v1/admin/routes/"+route.ID, string(body), admin.token, admin.csrf, http.StatusOK))
	patchRouteEnabled(t, srv, admin, disabled, true, http.StatusConflict)
	checkMonthly(false)
	enabled := decodeToggledRoute(t, patchRouteEnabled(t, srv, admin, edited, true, http.StatusOK))
	assertToggledRoute(t, edited, enabled, true)
	checkMonthly(true)
	if enabled.Weight != edit.Weight {
		t.Fatalf("concurrent edit weight=%d, want %d", enabled.Weight, edit.Weight)
	}
	if saved, err := st.GetRoute(ctx, other.ID); err != nil || saved != other {
		t.Fatalf("unrelated route changed: %+v %v", saved, err)
	}
	for _, original := range []domain.Model{model, otherModel} {
		if saved, err := st.GetModel(ctx, original.ID); err != nil || !reflect.DeepEqual(saved, original) {
			t.Fatalf("model changed: %+v %v", saved, err)
		}
	}
	if saved, err := st.GetProvider(ctx, provider.ID, false); err != nil || !reflect.DeepEqual(saved, provider) {
		t.Fatalf("provider changed: %+v %v", saved, err)
	}
	logs, err := st.ListAuditLogs(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	audited := map[int64]bool{}
	for _, log := range logs {
		if log.Action != "route.set_enabled" {
			continue
		}
		var detail struct {
			Enabled      *bool `json:"enabled"`
			CostRevision int64 `json:"cost_revision"`
		}
		if err := json.Unmarshal(log.Detail, &detail); err != nil || detail.Enabled == nil || log.Target != route.ID || log.ActorID != admin.user.ID {
			t.Fatalf("unexpected toggle audit: %+v, %v", log, err)
		}
		audited[detail.CostRevision] = *detail.Enabled
	}
	if want := map[int64]bool{disabled.CostRevision: false, enabled.CostRevision: true}; !reflect.DeepEqual(audited, want) {
		t.Fatalf("toggle audit revisions=%v, want %v", audited, want)
	}
}

func decodeToggledRoute(t *testing.T, rec *httptest.ResponseRecorder) (route domain.ModelRoute) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), &route); err != nil {
		t.Fatal(err)
	}
	return route
}

func assertToggledRoute(t *testing.T, before, after domain.ModelRoute, enabled bool) {
	t.Helper()
	if after.UpdatedAt.Before(before.UpdatedAt) {
		t.Fatalf("route timestamp went backward: %s -> %s", before.UpdatedAt, after.UpdatedAt)
	}
	before.Enabled, before.CostRevision, before.UpdatedAt = enabled, before.CostRevision+1, after.UpdatedAt
	if after != before {
		t.Fatalf("route after toggle = %+v, want %+v", after, before)
	}
}

func TestAdminRouteEnabledChecksMarginOnlyOnEnable(t *testing.T) {
	srv, st, admin, model := routeToggleFixture(t)
	provider, err := st.CreateProvider(t.Context(), domain.Provider{Name: "lossy-provider", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// Represents a previously enabled route whose costs now exceed retail.
	route, err := st.CreateRoute(t.Context(), domain.ModelRoute{
		ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "lossy-upstream", Enabled: true,
		CostSpecJSON: strings.Replace(routeToggleCost, "1000", "6000", 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	disabled := decodeToggledRoute(t, patchRouteEnabled(t, srv, admin, route, false, http.StatusOK))
	rejected := patchRouteEnabled(t, srv, admin, disabled, true, http.StatusConflict)
	if !strings.Contains(rejected.Body.String(), `"code":"margin_inversion"`) {
		t.Fatalf("unexpected enable rejection: %s", rejected.Body.String())
	}
	if saved, err := st.GetRoute(t.Context(), route.ID); err != nil || saved != disabled {
		t.Fatalf("rejected toggle changed route: %+v %v", saved, err)
	}
	disabled.AllowLossyFailover = true
	approved, err := st.UpdateRoute(t.Context(), disabled)
	if err != nil {
		t.Fatal(err)
	}
	assertToggledRoute(t, approved, decodeToggledRoute(t, patchRouteEnabled(t, srv, admin, approved, true, http.StatusOK)), true)
}

func TestAdminRouteEnabledLiveChatAndFailover(t *testing.T) {
	srv, st, admin, model := routeToggleFixture(t)
	type upstream struct {
		hits atomic.Int32
		down atomic.Bool
	}
	createRoute := func(name string, priority int, up *upstream) domain.ModelRoute {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			up.hits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if up.down.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":{"message":"unavailable"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":10,"completion_tokens":1}}`)
		}))
		t.Cleanup(server.Close)
		provider, err := st.CreateProvider(t.Context(), domain.Provider{Name: name, ProtocolType: domain.ProtocolOpenAIChat, BaseURL: server.URL, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		route, err := st.CreateRoute(t.Context(), domain.ModelRoute{
			ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: name, Priority: priority, Enabled: true, CostSpecJSON: routeToggleCost,
		})
		if err != nil {
			t.Fatal(err)
		}
		return route
	}
	var a, b upstream
	routeA, routeB := createRoute("route-a", 1, &a), createRoute("route-b", 2, &b)
	user, err := srv.AuthService().CreateUser(t.Context(), "route-client@example.test", rand.Text()+"A1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.AuthService().CreateAPIKey(t.Context(), user.ID, "test", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	chat := func(success bool, wantA, wantB int32) {
		t.Helper()
		beforeA, beforeB := a.hits.Load(), b.hits.Load()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"toggle-model","messages":[{"role":"user","content":"hello"}]}`))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if gotA, gotB := a.hits.Load()-beforeA, b.hits.Load()-beforeB; gotA != wantA || gotB != wantB || (w.Code == http.StatusOK) != success {
			t.Fatalf("chat (expect success=%t) HTTP %d, A=%d B=%d, want A=%d B=%d; %s", success, w.Code, gotA, gotB, wantA, wantB, w.Body.String())
		}
	}
	chat(true, 1, 0) // Warm the router cache with both routes enabled.
	disabled := decodeToggledRoute(t, patchRouteEnabled(t, srv, admin, routeA, false, http.StatusOK))
	chat(true, 0, 1)
	b.down.Store(true)
	chat(false, 0, 1) // B fails and cannot fall back to A, even though A is healthy.
	b.down.Store(false)
	patchRouteEnabled(t, srv, admin, disabled, true, http.StatusOK)
	chat(true, 1, 0)
	a.down.Store(true)
	chat(true, 1, 1) // The original priority and failover order are restored.
	if saved, err := st.GetRoute(t.Context(), routeB.ID); err != nil || saved != routeB {
		t.Fatalf("fallback route changed: %+v %v", saved, err)
	}
}
