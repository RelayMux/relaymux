package catalog

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

// ProbeResult reports the outcome of a zero-cost upstream health check.
type ProbeResult struct {
	ProviderID string `json:"provider_id"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// Service owns the unified all-modality Model-First catalog and zero-cost health probes.
type Service struct {
	store  *store.Store
	egress *egress.Pool
}

// NewService creates a catalog service backed by Store and isolated Egress pool.
func NewService(st *store.Store, pool *egress.Pool) *Service {
	return &Service{store: st, egress: pool}
}

// ResolveProxy loads the bound proxy record for a provider, failing closed if required or missing.
func (s *Service) ResolveProxy(ctx context.Context, p domain.Provider) (*domain.EgressProxy, error) {
	if p.ProxyID == nil || strings.TrimSpace(*p.ProxyID) == "" {
		if p.EgressMode == domain.EgressProxyRequired {
			return nil, fmt.Errorf("%w: provider %q requires a proxy but none is bound", domain.ErrEgressBlocked, p.Name)
		}
		return nil, nil
	}
	rec, err := s.store.GetProxy(ctx, *p.ProxyID, true)
	if err != nil {
		return nil, fmt.Errorf("%w: bound proxy %q unavailable: %v", domain.ErrEgressBlocked, *p.ProxyID, err)
	}
	if !rec.Enabled {
		return nil, fmt.Errorf("%w: bound proxy %q is disabled", domain.ErrEgressBlocked, rec.Name)
	}
	return &rec, nil
}

// ProbeProvider sends a lightweight, zero-cost HTTP probe to check provider reachability and auth.
func (s *Service) ProbeProvider(ctx context.Context, providerID string) (ProbeResult, error) {
	_, target, err := s.store.ManagedTarget(ctx, "", providerID)
	if err != nil {
		return ProbeResult{}, err
	}
	if target.Durable() {
		return ProbeResult{ProviderID: providerID, Error: "GPU readiness unknown until inference"}, nil
	}
	p, err := s.store.GetProvider(ctx, providerID, true)
	if err != nil {
		return ProbeResult{}, err
	}
	proxyRec, err := s.ResolveProxy(ctx, p)
	if err != nil {
		cleanErr := egress.ScrubCredentials(err.Error(), p.APIKey)
		until := time.Now().UTC().Add(30 * time.Second)
		_ = s.store.RecordProviderHealth(ctx, p.ID, "circuit_open", cleanErr, &until)
		return ProbeResult{ProviderID: p.ID, OK: false, StatusCode: 503, Error: cleanErr}, nil
	}

	probeURL := buildProbeURL(p)
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return ProbeResult{ProviderID: p.ID, OK: false, Error: err.Error()}, nil
	}
	applyProviderProbeAuth(req, p)

	start := time.Now()
	resp, err := s.egress.Do(req, egress.RequestOptions{
		Mode:         p.EgressMode,
		ProxyRecord:  proxyRec,
		ExtraSecrets: []string{p.APIKey},
	})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		cleanErr := egress.ScrubCredentials(err.Error(), p.APIKey)
		until := time.Now().UTC().Add(30 * time.Second)
		_ = s.store.RecordProviderHealth(ctx, p.ID, "circuit_open", cleanErr, &until)
		return ProbeResult{ProviderID: p.ID, OK: false, StatusCode: 503, LatencyMs: latency, Error: cleanErr}, nil
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_ = s.store.RecordProviderHealth(ctx, p.ID, "healthy", "", nil)
		return ProbeResult{ProviderID: p.ID, OK: true, StatusCode: resp.StatusCode, LatencyMs: latency}, nil
	}

	errMsg := fmt.Sprintf("probe returned HTTP %d", resp.StatusCode)
	until := time.Now().UTC().Add(30 * time.Second)
	if resp.StatusCode == 401 || resp.StatusCode == 402 || resp.StatusCode == 403 {
		until = time.Now().UTC().Add(60 * time.Second)
	}
	_ = s.store.RecordProviderHealth(ctx, p.ID, "circuit_open", errMsg, &until)
	return ProbeResult{ProviderID: p.ID, OK: false, StatusCode: resp.StatusCode, LatencyMs: latency, Error: errMsg}, nil
}

func buildProbeURL(p domain.Provider) string {
	base := strings.TrimRight(p.BaseURL, "/")
	switch p.ProtocolType {
	case domain.ProtocolGemini:
		if strings.HasSuffix(base, "/v1beta") {
			return base + "/models"
		}
		return base + "/v1beta/models"
	case domain.ProtocolAnthropic:
		if strings.HasSuffix(base, "/v1") {
			return base + "/models"
		}
		return base + "/v1/models"
	default:
		if strings.HasSuffix(base, "/v1") {
			return base + "/models"
		}
		return base + "/v1/models"
	}
}

func applyProviderProbeAuth(req *http.Request, p domain.Provider) {
	for k, v := range p.ExtraHeaders {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	if p.APIKey == "" {
		return
	}
	switch p.ProtocolType {
	case domain.ProtocolAnthropic:
		req.Header.Set("x-api-key", p.APIKey)
		if req.Header.Get("anthropic-version") == "" {
			req.Header.Set("anthropic-version", "2023-06-01")
		}
	case domain.ProtocolGemini:
		req.Header.Set("x-goog-api-key", p.APIKey)
	default:
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
}
