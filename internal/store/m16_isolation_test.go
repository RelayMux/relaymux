package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestM16Migration0014DualEngineParity(t *testing.T) {
	sqliteMigs, err := migrations.ForDialect("sqlite")
	if err != nil {
		t.Fatal(err)
	}
	pgMigs, err := migrations.ForDialect("postgres")
	if err != nil {
		t.Fatal(err)
	}
	if len(sqliteMigs) != len(pgMigs) {
		t.Fatalf("migration count mismatch: sqlite=%d pg=%d", len(sqliteMigs), len(pgMigs))
	}
	var s14, p14 string
	for i := range sqliteMigs {
		if strings.HasPrefix(sqliteMigs[i].Version, "0014_m16_modal_isolation") {
			s14 = sqliteMigs[i].SQL
		}
		if strings.HasPrefix(pgMigs[i].Version, "0014_m16_modal_isolation") {
			p14 = pgMigs[i].SQL
		}
	}
	if s14 == "" || p14 == "" {
		t.Fatalf("missing 0014 migration: sqlite=%v pg=%v", s14 != "", p14 != "")
	}
	for _, tok := range []string{"synthetic_hostname", "namespace_prefix", "last_egress_ip", "resource_namespace", "compute_connection_id", "idx_providers_compute_conn"} {
		if !strings.Contains(s14, tok) || !strings.Contains(p14, tok) {
			t.Fatalf("migration 0014 missing %q in sqlite or postgres", tok)
		}
	}
}

func strPtr(s string) *string { return &s }

func openM16TestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(context.Background(), Config{
		Driver:    DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-for-m16-isolation-32b",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestM16ModalProxyExclusiveHttpsRejectionAndDeleteDisableConflict(t *testing.T) {
	st := openM16TestStore(t)
	ctx := context.Background()
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	pSocks, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "socks-a", Protocol: "socks5", Host: "127.0.0.1", Port: 1080, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if pSocks.Protocol != "socks5h" {
		t.Fatalf("expected socks5 upgraded to socks5h, got %q", pSocks.Protocol)
	}
	pHTTPS, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "https-only", Protocol: "https", Host: "127.0.0.1", Port: 8443, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Modal rejects https:// proxy.
	if _, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-https", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressProxyRequired, ProxyID: &pHTTPS.ID, Enabled: true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for https proxy on Modal, got %v", err)
	}

	// Reject real host name as synthetic_hostname.
	if realHost, hErr := os.Hostname(); hErr == nil && strings.TrimSpace(realHost) != "" {
		if _, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
			Name: "modal-realhost", Driver: domain.ComputeDriverModal,
			EgressMode: domain.EgressDirect, SyntheticHostname: strings.ToLower(strings.TrimSpace(realHost)), Enabled: true,
		}); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig for real hostname, got %v", err)
		}
	}

	// Auto-generate unique namespace_prefix and synthetic_hostname.
	c1, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-alpha", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressProxyRequired, ProxyID: &pSocks.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c1.NamespacePrefix, "m") || len(c1.NamespacePrefix) != 7 {
		t.Fatalf("unexpected generated namespace_prefix %q", c1.NamespacePrefix)
	}
	if !domain.IsolationNameRE.MatchString(c1.SyntheticHostname) {
		t.Fatalf("unexpected generated synthetic_hostname %q", c1.SyntheticHostname)
	}

	// 1:1 proxy exclusivity: second Modal connection on same proxy fails with ErrConflict naming occupant.
	if _, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-beta", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressProxyRequired, ProxyID: &pSocks.ID, Enabled: true,
	}); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "modal-alpha") {
		t.Fatalf("expected conflict naming modal-alpha, got %v", err)
	}

	// Duplicate synthetic_hostname or namespace_prefix rejected.
	if _, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-dup-ns", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressDirect, NamespacePrefix: c1.NamespacePrefix, Enabled: true,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected conflict for duplicate namespace_prefix, got %v", err)
	}
	if _, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-dup-host", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressDirect, SyntheticHostname: c1.SyntheticHostname, Enabled: true,
	}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected conflict for duplicate synthetic_hostname, got %v", err)
	}

	// Disabling or deleting a proxy referenced by a Modal connection returns ErrConflict naming the connection.
	pSocks.Enabled = false
	if _, err := st.UpdateProxy(ctx, pSocks, true); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "modal-alpha") {
		t.Fatalf("expected conflict disabling bound proxy, got %v", err)
	}
	pSocks.Enabled = true
	pSocks.Protocol = "https"
	if _, err := st.UpdateProxy(ctx, pSocks, true); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected invalid config switching Modal-bound proxy to https, got %v", err)
	}
	if err := st.DeleteProxy(ctx, pSocks.ID); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "modal-alpha") {
		t.Fatalf("expected conflict deleting bound proxy, got %v", err)
	}

	// Disabling a proxy referenced by a proxy_required provider also returns ErrConflict naming the provider.
	p2, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "http-prov", Protocol: "http", Host: "127.0.0.1", Port: 8081, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProvider(ctx, domain.Provider{
		Name: "upstream-req", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://api.example.test/v1", EgressMode: domain.EgressProxyRequired, ProxyID: &p2.ID, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	p2.Enabled = false
	if _, err := st.UpdateProxy(ctx, p2, true); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "upstream-req") {
		t.Fatalf("expected conflict disabling provider-referenced proxy, got %v", err)
	}
}

func TestM16ConnectionEgressCascadeTransactionAndCacheInvalidation(t *testing.T) {
	st := openM16TestStore(t)
	ctx := context.Background()
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	p1, err := st.CreateProxy(ctx, domain.EgressProxy{Name: "p1", Protocol: "http", Host: "127.0.0.1", Port: 8101, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.CreateProxy(ctx, domain.EgressProxy{Name: "p2", Protocol: "socks5h", Host: "127.0.0.1", Port: 8102, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-sync", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressProxyRequired, ProxyID: &p1.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordComputeConnectionEgressIP(ctx, conn.ID, "198.51.100.42"); err != nil {
		t.Fatal(err)
	}

	// Create a provider bound to conn, deliberately passing conflicting egress/proxy to prove conn wins.
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "modal-owned-prov", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://org--m16.modal.run", EgressMode: domain.EgressDirect,
		ComputeConnectionID: &conn.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if prov.EgressMode != domain.EgressProxyRequired || prov.ProxyID == nil || *prov.ProxyID != p1.ID {
		t.Fatalf("provider did not inherit connection egress: mode=%s proxy=%v", prov.EgressMode, prov.ProxyID)
	}

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "m16-cascade-model", DisplayName: "M16 Cascade", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "m16-cascade-model", ProviderID: prov.ID, UpstreamModel: "m16-up",
		Priority: 10, Weight: 100, CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100}]}]}`, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Warm both provider and route hot caches before mutating connection.
	if _, err := st.GetProvider(ctx, prov.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ListRoutesForModel(ctx, "m16-cascade-model", false); err != nil {
		t.Fatal(err)
	}

	// Switch connection to p2: must cascade to owned provider in same tx, clear last_egress_ip, and invalidate hot caches.
	updatedConn, err := st.UpdateComputeConnection(ctx, actor, domain.ComputeConnection{
		ID: conn.ID, Name: conn.Name, Driver: conn.Driver,
		EgressMode: domain.EgressProxyRequired, ProxyID: &p2.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updatedConn.LastEgressIP != "" {
		t.Fatalf("expected last_egress_ip cleared on proxy change, got %q", updatedConn.LastEgressIP)
	}

	gotProv, err := st.GetProvider(ctx, prov.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if gotProv.ProxyID == nil || *gotProv.ProxyID != p2.ID || gotProv.ConnectionGate == nil || gotProv.ConnectionGate.ProxyID == nil || *gotProv.ConnectionGate.ProxyID != p2.ID {
		t.Fatalf("hot-cached provider did not cascade to p2: %+v gate=%+v", gotProv, gotProv.ConnectionGate)
	}
	routes, err := st.ListRoutesForModel(ctx, "m16-cascade-model", false)
	if err != nil || len(routes) != 1 || routes[0].Provider.ProxyID == nil || *routes[0].Provider.ProxyID != p2.ID {
		t.Fatalf("hot-cached route did not cascade to p2: err=%v routes=%+v", err, routes)
	}

	// Editing the bound provider with a forged direct mode must stay locked to connection's p2/proxy_required.
	edited, err := st.UpdateProvider(ctx, domain.Provider{
		ID: prov.ID, Name: prov.Name, ProtocolType: prov.ProtocolType, BaseURL: prov.BaseURL,
		EgressMode: domain.EgressDirect, ProxyID: nil, Enabled: true,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if edited.EgressMode != domain.EgressProxyRequired || edited.ProxyID == nil || *edited.ProxyID != p2.ID {
		t.Fatalf("bound provider drifted away from connection: %+v", edited)
	}

	// Deployment snapshots resource_namespace at creation and does not drift when connection namespace changes later.
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-modal-test-snap", Name: "Snap Test", Version: "1.0.0", Driver: domain.ComputeDriverModal,
		Modality: domain.ModalityAudio, ProtocolPluginID: "managed-music", ArtifactSHA256: strings.Repeat("a", 64), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	origNS := updatedConn.NamespacePrefix
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "snap-1", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: domain.ComputeDriverModal, AppName: origNS + "-snap-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if dep.ResourceNamespace != origNS {
		t.Fatalf("expected deployment resource_namespace %q, got %q", origNS, dep.ResourceNamespace)
	}
	if _, err := st.UpdateComputeConnection(ctx, actor, domain.ComputeConnection{
		ID: conn.ID, Name: conn.Name, Driver: conn.Driver,
		EgressMode: domain.EgressProxyRequired, ProxyID: &p2.ID, NamespacePrefix: "m99new1", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	reloadedDep, err := st.GetComputeDeployment(ctx, dep.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedDep.ResourceNamespace != origNS {
		t.Fatalf("deployment resource_namespace drifted after connection rename: got %q, want %q", reloadedDep.ResourceNamespace, origNS)
	}
}

func TestM16OrphanModalProviderGuardAndRebindAndBackfill(t *testing.T) {
	st := openM16TestStore(t)
	ctx := context.Background()
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	// Unbound direct *.modal.run provider rejected on create.
	if _, err := st.CreateProvider(ctx, domain.Provider{
		Name: "orphan-direct", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://org--minimax-h3.modal.run", EgressMode: domain.EgressDirect, Enabled: true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unbound direct modal provider, got %v", err)
	}

	// Simulate pre-M16 legacy orphan modal provider directly in DB, verify IsOrphanModal=true, then bind to Modal connection.
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO providers (id, name, protocol_type, base_url, api_key_enc, extra_headers_json, egress_mode, proxy_id, timeout_ms, max_concurrency, health_status, last_error, pricing_sync_json, enabled, created_at, updated_at, outbound_profile_json, auth_config_enc)
		VALUES ('prv_legacy_modal', 'minimax-h3-legacy', 'openai_chat', 'https://org--rm-minimax-h3.modal.run', '', '{}', 'direct', NULL, 60000, 10, 'healthy', '', '{}', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '{}', '')
	`); err != nil {
		t.Fatal(err)
	}
	// Simulate pre-M16 Modal connection missing synthetic_hostname and namespace_prefix -> Ensure backfill populates them idempotently.
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO compute_connections (id, name, driver, credential_enc, egress_mode, proxy_id, metadata_json, status, last_error, enabled, created_at, updated_at, synthetic_hostname, namespace_prefix, last_egress_ip)
		VALUES ('ccn_legacy', 'legacy-modal', 'modal', '', 'direct', NULL, '{}', 'unverified', '', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '', '', '')
	`); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	legacyConn, err := st.GetComputeConnection(ctx, "ccn_legacy", false)
	if err != nil {
		t.Fatal(err)
	}
	if legacyConn.NamespacePrefix == "" || legacyConn.SyntheticHostname == "" {
		t.Fatalf("expected startup backfill to populate identities: %+v", legacyConn)
	}
	// Re-running Migrate must keep the same identities.
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	legacyConn2, _ := st.GetComputeConnection(ctx, "ccn_legacy", false)
	if legacyConn2.NamespacePrefix != legacyConn.NamespacePrefix || legacyConn2.SyntheticHostname != legacyConn.SyntheticHostname {
		t.Fatalf("backfill not idempotent: %+v vs %+v", legacyConn, legacyConn2)
	}

	legacyProv, err := st.GetProvider(ctx, "prv_legacy_modal", false)
	if err != nil {
		t.Fatal(err)
	}
	owners, err := st.ProviderOwnerships(ctx, []domain.Provider{legacyProv})
	if err != nil || !owners[legacyProv.ID].IsOrphanModal {
		t.Fatalf("expected legacy modal provider flagged as orphan: err=%v owner=%+v", err, owners[legacyProv.ID])
	}

	p, err := st.CreateProxy(ctx, domain.EgressProxy{Name: "p-rebind", Protocol: "socks5h", Host: "127.0.0.1", Port: 8199, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-owner", Driver: domain.ComputeDriverModal,
		EgressMode: domain.EgressProxyRequired, ProxyID: &p.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rebound, err := st.UpdateProvider(ctx, domain.Provider{
		ID: legacyProv.ID, Name: legacyProv.Name, ProtocolType: legacyProv.ProtocolType,
		BaseURL: legacyProv.BaseURL, ComputeConnectionID: strPtr(conn.ID), Enabled: true,
	}, true)
	if err != nil {
		t.Fatalf("failed to rebind legacy modal provider: %v", err)
	}
	if rebound.EgressMode != domain.EgressProxyRequired || rebound.ProxyID == nil || *rebound.ProxyID != p.ID {
		t.Fatalf("rebound provider did not inherit proxy: %+v", rebound)
	}
	owners2, _ := st.ProviderOwnerships(ctx, []domain.Provider{rebound})
	if owners2[rebound.ID].IsOrphanModal || owners2[rebound.ID].ComputeConnectionName != "modal-owner" {
		t.Fatalf("expected bound non-orphan ownership: %+v", owners2[rebound.ID])
	}
}
