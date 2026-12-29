package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestZeroCostProviderProbeDirectAndFailClosedProxy(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer sk-upstream-probe" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	svc := NewService(st, pool)

	pOK, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "openai-ok",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      upstream.URL,
		APIKey:       "sk-upstream-probe",
		EgressMode:   domain.EgressDirect,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	res, err := svc.ProbeProvider(ctx, pOK.ID)
	if err != nil || !res.OK || res.StatusCode != 200 {
		t.Fatalf("ProbeProvider healthy failed: res=%+v err=%v", res, err)
	}

	// proxy_required without proxy must fail closed.
	pBlocked, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "openai-proxy-req",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      upstream.URL,
		APIKey:       "sk-upstream-probe",
		EgressMode:   domain.EgressProxyRequired,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateProvider proxy_req: %v", err)
	}
	resBlocked, err := svc.ProbeProvider(ctx, pBlocked.ID)
	if err != nil || resBlocked.OK || resBlocked.StatusCode != 503 {
		t.Fatalf("expected fail-closed probe 503, got res=%+v err=%v", resBlocked, err)
	}
}

func TestManagedProviderProbeUsesHealthEndpoint(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = st.Close() }()

	var (
		healthHits atomic.Int32
		modelsHits atomic.Int32
		healthCode atomic.Int32
	)
	healthCode.Store(http.StatusOK)

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			healthHits.Add(1)
			if r.Header.Get("Authorization") != "Bearer wk-cv.ws-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.WriteHeader(int(healthCode.Load()))
			_, _ = w.Write([]byte(`{"ok":true,"gpu_awakened":false}`))
		case "/v1/models":
			modelsHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer worker.Close()

	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-cv", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak-cv","token_secret":"as-cv"}`,
		EgressMode:     domain.EgressDirect, Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateComputeConnection: %v", err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-modal-lokarts-cv-onnx-v1", Name: "Lokarts CV", Version: "1.0.0",
		Driver: domain.ComputeDriverModal, Modality: domain.ModalityImage,
		ProtocolPluginID: "managed-image", RuntimeSpecJSON: `{}`, ArtifactSHA256: "abc123", Enabled: true,
	})
	if err != nil {
		t.Fatalf("UpsertComputeArtifact: %v", err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "managed-modal-cv-r1", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: worker.URL, APIKey: "wk-cv.ws-secret",
		EgressMode: domain.EgressDirect, ComputeConnectionID: &conn.ID, Enabled: true,
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "lokarts-cv-onnx", ConnectionID: conn.ID, ArtifactID: art.ID,
		Driver: domain.ComputeDriverModal, AppName: "rm-lokarts-cv-onnx", BaseURL: worker.URL,
	})
	if err != nil {
		t.Fatalf("CreateComputeDeployment: %v", err)
	}
	dep.LifecycleState = domain.ComputeStatePublished
	dep.PublishedProviderID = &prov.ID
	if _, err := st.UpdateComputeDeployment(ctx, actor, "", dep); err != nil {
		t.Fatalf("UpdateComputeDeployment: %v", err)
	}

	// Simulate stale circuit_open from a prior failed probe; probing /health must clear it.
	until := time.Now().UTC().Add(30 * time.Second)
	if err := st.RecordProviderHealth(ctx, prov.ID, "circuit_open", "probe returned HTTP 404", &until); err != nil {
		t.Fatalf("RecordProviderHealth: %v", err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	svc := NewService(st, pool)

	res, err := svc.ProbeProvider(ctx, prov.ID)
	if err != nil || !res.OK || res.StatusCode != http.StatusOK {
		t.Fatalf("managed ProbeProvider failed: res=%+v err=%v", res, err)
	}
	if healthHits.Load() != 1 || modelsHits.Load() != 0 {
		t.Fatalf("expected 1 /health hit and 0 /v1/models hits, got health=%d models=%d", healthHits.Load(), modelsHits.Load())
	}
	updated, err := st.GetProvider(ctx, prov.ID, false)
	if err != nil || updated.HealthStatus != "healthy" || updated.LastError != "" {
		t.Fatalf("expected provider recovered to healthy, got %+v err=%v", updated, err)
	}

	// Non-2xx from /health must trip circuit_open cleanly.
	healthCode.Store(http.StatusServiceUnavailable)
	resFail, err := svc.ProbeProvider(ctx, prov.ID)
	if err != nil || resFail.OK || resFail.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 failure from /health, got res=%+v err=%v", resFail, err)
	}
	tripped, err := st.GetProvider(ctx, prov.ID, false)
	if err != nil || tripped.HealthStatus != "circuit_open" || tripped.LastError != "probe returned HTTP 503" {
		t.Fatalf("expected circuit_open after 503 /health, got %+v err=%v", tripped, err)
	}
}
