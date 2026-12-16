package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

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
