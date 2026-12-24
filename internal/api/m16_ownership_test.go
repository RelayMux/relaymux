package api

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openM16Server(t *testing.T, dsn string, opts ...Option) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       dsn,
		SecretKey: "test-m16-api-secret-key-32bytes!",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, nil, "test-m16", nil, opts...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCommerceSettings(t.Context(), domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}, domain.CommerceSettings{
		BaseCurrency:   domain.Currency("USD"),
		MarginFloorBPS: 0,
	}); err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func TestM16FailClosedBoundAndDisabledConnectionZeroDirectHits(t *testing.T) {
	ctx := t.Context()
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","model":"up","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`))
	}))
	defer upstream.Close()

	srv, st := openM16Server(t, ":memory:",
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}}),
		WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(compute.NewFakeDriver(upstream.URL, ""))),
	)
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "m16-fc-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	user, err := srv.AuthService().CreateUser(ctx, "m16-fc-user@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "k1", nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Create a disabled compute connection + provider bound to it.
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-disabled-acct", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak-fc","token_secret":"as-fc"}`,
		EgressMode:     domain.EgressDirect, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "modal-fc-prov", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: upstream.URL, APIKey: "wk-fc.ws-fc",
		ComputeConnectionID: &conn.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "m16-fc-model", DisplayName: "M16 FC", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall,
		FixedMicro: 50000, MinHoldMicro: 50000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "m16-fc-model", ProviderID: prov.ID, UpstreamModel: "up",
		Priority: 10, Weight: 100,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":1000}]}]}`,
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Data-plane inference MUST fail closed with 503 and ZERO direct hits when owning connection is disabled.
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m16-fc-model","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+rawKey)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "egress_proxy_blocked") {
		t.Fatalf("expected 503 egress_proxy_blocked for disabled owning connection, got %d body=%s", rec.Code, rec.Body.String())
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("FAIL-CLOSED VIOLATION: upstream received %d direct hits", upstreamHits.Load())
	}

	// 2. Admin zero-cost probe MUST also fail closed with ZERO direct hits.
	probeReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/providers/"+prov.ID+"/probe", nil)
	probeReq.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
	probeReq.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
	probeRec := httptest.NewRecorder()
	srv.ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusOK || strings.Contains(probeRec.Body.String(), `"ok":true`) {
		t.Fatalf("expected probe failure for disabled connection, got %d body=%s", probeRec.Code, probeRec.Body.String())
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("FAIL-CLOSED VIOLATION on probe: upstream received %d direct hits", upstreamHits.Load())
	}

	// 3. Re-enable connection in proxy_required mode with a disabled proxy -> STILL fail closed, 0 direct hits.
	disabledPrx, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "m16-dis-prx", Protocol: "socks5h", Host: "127.0.0.1", Port: 19999, Enabled: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateComputeConnection(ctx, actor, domain.ComputeConnection{
		ID: conn.ID, Name: conn.Name, Driver: conn.Driver,
		EgressMode: domain.EgressProxyRequired, ProxyID: &disabledPrx.ID, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.ResetProviderCircuit(ctx, prov.ID)
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"m16-fc-model","messages":[{"role":"user","content":"hi"}]}`))
	req2.Header.Set("Authorization", "Bearer "+rawKey)
	req2.Header.Set("Content-Type", "application/json")
	srv.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable || !strings.Contains(rec2.Body.String(), "egress_proxy_blocked") || upstreamHits.Load() != 0 {
		t.Fatalf("expected 503 egress_proxy_blocked & 0 direct hits for disabled proxy, got %d hits=%d body=%s", rec2.Code, upstreamHits.Load(), rec2.Body.String())
	}
}

func TestM16AdminAPIEnrichmentModalAppNameGuardAndNoSecretLeak(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "m16.db")
	fakeModal := compute.NewModalDriver(compute.ModalDriverConfig{})
	srv, st := openM16Server(t, dbPath,
		WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(fakeModal, compute.NewFakeDriver("https://org--m16-app.modal.run", ""))),
	)
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "m16-enrich-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	doAdmin := func(method, path, body string) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != "" {
			rdr = bytes.NewReader([]byte(body))
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	const (
		secretProxyPass = "SUPER_SECRET_PROXY_PW_999"
		secretTokenID   = "ak-SUPER_SECRET_MODAL_ID_888"
		secretTokenVal  = "as-SUPER_SECRET_MODAL_SEC_777"
		secretAPIKey    = "wk-SUPER_SECRET_KEY.ws-SUPER_SECRET_VAL"
	)

	prx1, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "hk-res-1", Protocol: "socks5", Host: "127.0.0.1", Port: 1081,
		Username: "u1", Password: secretProxyPass, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	prx2, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "jp-res-2", Protocol: "http", Host: "127.0.0.1", Port: 1082, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create two Modal connections with unique proxies and same measured egress IP to exercise collision enrichment.
	c1Rec := doAdmin(http.MethodPost, "/api/v1/admin/compute/connections",
		`{"name":"modal-acct-1","driver":"modal","credential_json":"{\"token_id\":\"`+secretTokenID+`\",\"token_secret\":\"`+secretTokenVal+`\"}","egress_mode":"proxy_required","proxy_id":"`+prx1.ID+`","namespace_prefix":"m16aaa1","workspace_id":"ta-m16","environment_name":"staging"}`)
	if c1Rec.Code != http.StatusCreated {
		t.Fatalf("create c1 status=%d body=%s", c1Rec.Code, c1Rec.Body.String())
	}
	var c1 domain.ComputeConnection
	_ = json.Unmarshal(c1Rec.Body.Bytes(), &c1)

	c2Rec := doAdmin(http.MethodPost, "/api/v1/admin/compute/connections",
		`{"name":"modal-acct-2","driver":"modal","credential_json":"{\"token_id\":\"ak-2\",\"token_secret\":\"as-2\"}","egress_mode":"proxy_required","proxy_id":"`+prx2.ID+`"}`)
	if c2Rec.Code != http.StatusCreated {
		t.Fatalf("create c2 status=%d body=%s", c2Rec.Code, c2Rec.Body.String())
	}
	var c2 domain.ComputeConnection
	_ = json.Unmarshal(c2Rec.Body.Bytes(), &c2)
	_, _ = st.RecordComputeConnectionEgressIP(ctx, c1.ID, "198.51.100.9")
	_, _ = st.RecordComputeConnectionEgressIP(ctx, c2.ID, "198.51.100.9")

	// Reject deleting a proxy bound to a Modal connection with 409 naming the account.
	if delRec := doAdmin(http.MethodDelete, "/api/v1/admin/proxies/"+prx1.ID, ""); delRec.Code != http.StatusConflict || !strings.Contains(delRec.Body.String(), "modal-acct-1") {
		t.Fatalf("expected 409 naming modal-acct-1 on proxy delete, got %d body=%s", delRec.Code, delRec.Body.String())
	}

	// Reject Modal deployment whose app_name lacks the connection's namespace prefix.
	badDep := doAdmin(http.MethodPost, "/api/v1/admin/compute/deployments",
		`{"slug":"vllm-bad","connection_id":"`+c1.ID+`","artifact_id":"art-modal-vllm-serverless-llm-v2","app_name":"rm-vllm-bad"}`)
	if badDep.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for rm- app_name on Modal connection, got %d body=%s", badDep.Code, badDep.Body.String())
	}

	// Omitting app_name defaults to <ns>-<slug>.
	okDep := doAdmin(http.MethodPost, "/api/v1/admin/compute/deployments",
		`{"slug":"vllm-one","connection_id":"`+c1.ID+`","artifact_id":"art-modal-vllm-serverless-llm-v2"}`)
	if okDep.Code != http.StatusCreated {
		t.Fatalf("create deployment status=%d body=%s", okDep.Code, okDep.Body.String())
	}
	var dep domain.ComputeDeployment
	_ = json.Unmarshal(okDep.Body.Bytes(), &dep)
	if dep.AppName != "m16aaa1-vllm-one" || dep.ResourceNamespace != "m16aaa1" {
		t.Fatalf("unexpected deployment app_name/resource_namespace: %+v", dep)
	}

	// Mark deployment healthy and publish via ComputeService to verify managed provider ownership & naming.
	dep.BaseURL = "https://org--m16aaa1-vllm-one-web.modal.run"
	dep.InferenceSecret = secretAPIKey
	dep.HealthStatus = "healthy"
	dep.LifecycleState = domain.ComputeStateHealthy
	if _, err := st.UpdateComputeDeployment(ctx, actor, "test.healthy", dep); err != nil {
		t.Fatal(err)
	}
	pub, err := srv.compute.Publish(ctx, actor, dep.ID, compute.PublishRequest{
		ModelID: "m16-vllm", DisplayName: "M16 vLLM", FixedMicro: 200000,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
	})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if pub.Provider.ComputeConnectionID == nil || *pub.Provider.ComputeConnectionID != c1.ID {
		t.Fatalf("published provider missing compute_connection_id: %+v", pub.Provider)
	}
	if pub.Provider.Name != "managed-modal-acct-1-vllm-one-r1" {
		t.Fatalf("unexpected managed provider name %q", pub.Provider.Name)
	}

	// Also attach a pre-existing orphan modal provider to the same model so routes view shows both bound and orphan!
	orphanProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "orphan-direct-modal", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://org--m16-orphan.modal.run", EgressMode: domain.EgressProxyRequired, ProxyID: &prx2.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Detach proxy in DB to simulate legacy orphan direct modal provider.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawDB.Close() }()
	if _, err := rawDB.ExecContext(ctx, `UPDATE providers SET egress_mode='direct', proxy_id=NULL WHERE id=?`, orphanProv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "m16-vllm", ProviderID: orphanProv.ID, UpstreamModel: "qwen",
		Priority: 20, Weight: 100,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	// Check all 5 Admin enriched endpoints & assert zero secret leakage.
	endpoints := []string{
		"/api/v1/admin/compute/connections",
		"/api/v1/admin/compute/deployments",
		"/api/v1/admin/proxies",
		"/api/v1/admin/providers",
		"/api/v1/admin/models/m16-vllm/routes",
	}
	bodies := map[string]string{}
	for _, ep := range endpoints {
		rec := doAdmin(http.MethodGet, ep, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d body=%s", ep, rec.Code, rec.Body.String())
		}
		raw := rec.Body.String()
		for _, sec := range []string{secretProxyPass, secretTokenID, secretTokenVal, secretAPIKey} {
			if strings.Contains(raw, sec) {
				t.Fatalf("SECRET LEAK on %s: found %q", ep, sec)
			}
		}
		bodies[ep] = raw
	}

	// 1. Connections enrichment
	var connsResp struct {
		Data []struct {
			ID                  string            `json:"id"`
			ProxyName           string            `json:"proxy_name"`
			ProxyProtocol       string            `json:"proxy_protocol"`
			DeploymentCount     int               `json:"deployment_count"`
			ProviderCount       int               `json:"provider_count"`
			IPCollisionAccounts []domain.OwnerRef `json:"ip_collision_accounts"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(bodies["/api/v1/admin/compute/connections"]), &connsResp)
	foundC1 := false
	for _, item := range connsResp.Data {
		if item.ID == c1.ID {
			foundC1 = true
			if item.ProxyName != "hk-res-1" || item.ProxyProtocol != "socks5h" || item.DeploymentCount != 1 || item.ProviderCount != 1 || len(item.IPCollisionAccounts) != 1 || item.IPCollisionAccounts[0].Name != "modal-acct-2" {
				t.Fatalf("unexpected connection enrichment: %+v", item)
			}
		}
	}
	if !foundC1 {
		t.Fatal("c1 missing from connections list")
	}

	// 2. Deployments enrichment
	var depsResp struct {
		Data []struct {
			ID                   string `json:"id"`
			ConnectionName       string `json:"connection_name"`
			ConnectionNamespace  string `json:"connection_namespace"`
			ConnectionEgressMode string `json:"connection_egress_mode"`
			ProxyName            string `json:"proxy_name"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(bodies["/api/v1/admin/compute/deployments"]), &depsResp)
	if len(depsResp.Data) != 1 || depsResp.Data[0].ConnectionName != "modal-acct-1" || depsResp.Data[0].ConnectionNamespace != "m16aaa1" || depsResp.Data[0].ConnectionEgressMode != "proxy_required" || depsResp.Data[0].ProxyName != "hk-res-1" {
		t.Fatalf("unexpected deployment enrichment: %+v", depsResp.Data)
	}

	// 3. Proxies enrichment
	var prxResp struct {
		Data []struct {
			ID                  string `json:"id"`
			BoundConnectionID   string `json:"bound_connection_id"`
			BoundConnectionName string `json:"bound_connection_name"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(bodies["/api/v1/admin/proxies"]), &prxResp)
	foundPrx1 := false
	for _, p := range prxResp.Data {
		if p.ID == prx1.ID {
			foundPrx1 = true
			if p.BoundConnectionID != c1.ID || p.BoundConnectionName != "modal-acct-1" {
				t.Fatalf("unexpected proxy enrichment: %+v", p)
			}
		}
	}
	if !foundPrx1 {
		t.Fatal("prx1 missing from proxies list")
	}

	// 4. Providers enrichment
	var provResp struct {
		Data []struct {
			ID                         string  `json:"id"`
			ComputeConnectionID        *string `json:"compute_connection_id"`
			ComputeConnectionName      string  `json:"compute_connection_name"`
			ComputeConnectionNamespace string  `json:"compute_connection_namespace"`
			ProxyName                  string  `json:"proxy_name"`
			IsOrphanModal              bool    `json:"is_orphan_modal"`
			ProviderHost               string  `json:"provider_host"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(bodies["/api/v1/admin/providers"]), &provResp)
	var sawBoundProv, sawOrphanProv bool
	for _, p := range provResp.Data {
		if p.ID == pub.Provider.ID {
			sawBoundProv = true
			if p.ComputeConnectionID == nil || *p.ComputeConnectionID != c1.ID || p.ComputeConnectionName != "modal-acct-1" || p.ComputeConnectionNamespace != "m16aaa1" || p.ProxyName != "hk-res-1" || p.IsOrphanModal {
				t.Fatalf("unexpected bound provider enrichment: %+v", p)
			}
		}
		if p.ID == orphanProv.ID {
			sawOrphanProv = true
			if !p.IsOrphanModal || p.ProviderHost != "org--m16-orphan.modal.run" {
				t.Fatalf("unexpected orphan provider enrichment: %+v", p)
			}
		}
	}
	if !sawBoundProv || !sawOrphanProv {
		t.Fatalf("missing providers: bound=%v orphan=%v", sawBoundProv, sawOrphanProv)
	}

	// 5. Model routes enrichment
	var routesResp struct {
		Data []struct {
			ProviderName               string  `json:"provider_name"`
			ComputeConnectionID        *string `json:"compute_connection_id"`
			ComputeConnectionName      string  `json:"compute_connection_name"`
			ComputeConnectionNamespace string  `json:"compute_connection_namespace"`
			ProxyName                  string  `json:"proxy_name"`
			IsOrphanModal              bool    `json:"is_orphan_modal"`
			ProviderHost               string  `json:"provider_host"`
		} `json:"data"`
	}
	_ = json.Unmarshal([]byte(bodies["/api/v1/admin/models/m16-vllm/routes"]), &routesResp)
	if len(routesResp.Data) != 2 {
		t.Fatalf("expected 2 routes, got %d", len(routesResp.Data))
	}
	r0, r1 := routesResp.Data[0], routesResp.Data[1]
	if r0.ProviderName != "managed-modal-acct-1-vllm-one-r1" || r0.ComputeConnectionName != "modal-acct-1" || r0.ComputeConnectionNamespace != "m16aaa1" || r0.ProxyName != "hk-res-1" || r0.IsOrphanModal {
		t.Fatalf("unexpected bound route enrichment: %+v", r0)
	}
	if r1.ProviderName != "orphan-direct-modal" || !r1.IsOrphanModal || r1.ProviderHost != "org--m16-orphan.modal.run" {
		t.Fatalf("unexpected orphan route enrichment: %+v", r1)
	}

	// 6. Clearing proxy_id via explicit null on PUT compute/connections/{id} clears proxy_id and allows deleting proxy.
	clearRec := doAdmin(http.MethodPut, "/api/v1/admin/compute/connections/"+c2.ID,
		`{"name":"modal-acct-2","egress_mode":"direct","proxy_id":null}`)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear proxy_id failed: %d body=%s", clearRec.Code, clearRec.Body.String())
	}
	var c2Cleared domain.ComputeConnection
	_ = json.Unmarshal(clearRec.Body.Bytes(), &c2Cleared)
	if c2Cleared.ProxyID != nil {
		t.Fatalf("expected proxy_id cleared to nil, got %v", *c2Cleared.ProxyID)
	}
	if delPrx2 := doAdmin(http.MethodDelete, "/api/v1/admin/proxies/"+prx2.ID, ""); delPrx2.Code != http.StatusOK {
		t.Fatalf("expected unreferenced proxy delete 200, got %d body=%s", delPrx2.Code, delPrx2.Body.String())
	}
}
