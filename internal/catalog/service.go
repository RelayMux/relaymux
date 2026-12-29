package catalog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
// A provider owned by a compute connection never falls back to direct egress when that owner is unusable.
func (s *Service) ResolveProxy(ctx context.Context, p domain.Provider) (*domain.EgressProxy, error) {
	if g := p.ConnectionGate; g != nil {
		switch {
		case g.Missing || !g.Enabled:
			return nil, fmt.Errorf("%w: provider %q belongs to an unavailable compute connection", domain.ErrEgressBlocked, p.Name)
		case g.EgressMode == domain.EgressProxyRequired && (g.ProxyID == nil || strings.TrimSpace(*g.ProxyID) == ""):
			return nil, fmt.Errorf("%w: provider %q compute connection requires a proxy but none is bound", domain.ErrEgressBlocked, p.Name)
		case g.EgressMode != p.EgressMode || derefID(g.ProxyID) != derefID(p.ProxyID):
			return nil, fmt.Errorf("%w: provider %q egress drifted from its compute connection", domain.ErrEgressBlocked, p.Name)
		}
	}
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

func derefID(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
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
	managed, err := s.store.IsPublishedManagedProvider(ctx, providerID)
	if err != nil {
		return ProbeResult{}, err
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

	var probeURL string
	if managed && p.OutboundProfile.CloudProvider == "" && p.OutboundProfile.OperationPaths[domain.OpModels] == "" {
		probeURL, err = managedHealthProbeURL(p.BaseURL)
	} else {
		probeURL, err = p.OutboundProfile.Endpoint(p.BaseURL, p.ProtocolType, domain.OpModels, "")
		if errors.Is(err, domain.ErrUnsupportedProtocol) && p.OutboundProfile.CloudProvider != "" {
			return ProbeResult{ProviderID: p.ID, Error: "zero-cost model probe unavailable for this cloud endpoint"}, nil
		}
	}
	if err != nil {
		return ProbeResult{}, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, probeURL, nil)
	if err != nil {
		return ProbeResult{ProviderID: p.ID, OK: false, Error: err.Error()}, nil
	}
	if p.OutboundProfile.CloudProvider == "" {
		applyProviderProbeAuth(req, p)
	}

	start := time.Now()
	resp, err := s.egress.DoProvider(req, p, egress.RequestOptions{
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

func managedHealthProbeURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%w: invalid managed provider base URL", domain.ErrInvalidConfig)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/health"
	u.RawPath = ""
	u.RawQuery = ""
	return u.String(), nil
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
