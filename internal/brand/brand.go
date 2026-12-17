package brand

import (
	"context"
	"log/slog"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Store is the minimal L0 persistence surface needed by the L1 brand resolver.
type Store interface {
	ResolveBrandByHost(ctx context.Context, host string) (domain.BrandConfig, error)
}

// Resolver resolves per-Host white-label brand configs and computes tenant base URLs.
type Resolver struct {
	store  Store
	logger *slog.Logger
}

// NewResolver constructs an L1 brand resolver backed by Store.
func NewResolver(st Store, logger *slog.Logger) *Resolver {
	if logger == nil {
		logger = slog.Default()
	}
	return &Resolver{store: st, logger: logger}
}

// ResolveHost selects the effective Host (preferring the leftmost X-Forwarded-Host entry)
// and resolves its BrandConfig, falling back to domain.DefaultBrand on storage error.
// Normalization ensures a persisted legacy "default" row always resolves to stock Arco
// accents while named hosts retain explicit custom accents.
func (r *Resolver) ResolveHost(ctx context.Context, hostHeader, forwardedHost string) domain.BrandConfig {
	host := ExtractRequestHost(hostHeader, forwardedHost)
	if r == nil || r.store == nil {
		return domain.DefaultBrand()
	}
	cfg, err := r.store.ResolveBrandByHost(ctx, host)
	if err != nil {
		r.logger.Warn("brand resolution failed, falling back to default", "host", host, "error", err)
		return domain.DefaultBrand()
	}
	return cfg.Normalized()
}

// ExtractRequestHost returns the first forwarded host or falls back to the request Host header.
func ExtractRequestHost(hostHeader, forwardedHost string) string {
	host := strings.TrimSpace(hostHeader)
	if fwd := strings.TrimSpace(forwardedHost); fwd != "" {
		if first, _, ok := strings.Cut(fwd, ","); ok {
			host = strings.TrimSpace(first)
		} else {
			host = fwd
		}
	}
	return host
}

// EffectiveAPIBaseURL returns the tenant's configured API base URL or derives it from scheme+host.
func EffectiveAPIBaseURL(cfg domain.BrandConfig, scheme, host string) string {
	if strings.TrimSpace(cfg.APIBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(cfg.APIBaseURL), "/")
	}
	return EffectiveOrigin(cfg, scheme, host) + "/v1"
}

// EffectiveOrigin returns the tenant's public white-label origin (scheme://host) without trailing slash.
func EffectiveOrigin(cfg domain.BrandConfig, scheme, host string) string {
	if base := strings.TrimSpace(cfg.APIBaseURL); base != "" {
		trimmed := strings.TrimRight(base, "/")
		if strings.HasSuffix(trimmed, "/v1") {
			return strings.TrimSuffix(trimmed, "/v1")
		}
		return trimmed
	}
	if strings.TrimSpace(scheme) == "" {
		scheme = "http"
	}
	h := strings.TrimSpace(host)
	if h == "" {
		h = "localhost:8080"
	}
	return strings.ToLower(scheme) + "://" + h
}
