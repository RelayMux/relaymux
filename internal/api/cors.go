package api

import (
	"context"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	corsOriginsCacheTTL       = 5 * time.Second
	dataPlaneCORSAllowHeaders = "Authorization, Content-Type, Accept, X-API-Key, anthropic-version, x-goog-api-key, HTTP-Referer, X-Title, X-Requested-With, Idempotency-Key, X-RelayMux-Zone, Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id"
)

type corsOriginsCache struct {
	mu         sync.RWMutex
	generation uint64
	loaded     bool
	origins    []string
	expiresAt  time.Time
}

func (c *corsOriginsCache) get(now time.Time) ([]string, uint64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.loaded && now.Before(c.expiresAt) {
		return c.origins, c.generation, true
	}
	return nil, c.generation, false
}

func (c *corsOriginsCache) setIfGeneration(gen uint64, origins []string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != gen {
		return
	}
	c.origins = origins
	c.loaded = true
	c.expiresAt = now.Add(corsOriginsCacheTTL)
}

func (c *corsOriginsCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.loaded = false
	c.origins = nil
	c.expiresAt = time.Time{}
}

// WithCORSAllowedOrigins sets fallback allowed browser origins for data-plane endpoints
// (/v1/*, /v1beta/*, /v2/*; typically from RELAYMUX_CORS_ALLOWED_ORIGINS). Non-empty
// Admin console_config cors_allowed_origins takes precedence over this startup list.
func WithCORSAllowedOrigins(origins []string) Option {
	return func(o *serverOptions) {
		if len(origins) == 0 {
			o.corsAllowedOrigins = nil
			return
		}
		norm, err := domain.NormalizeCORSOrigins(origins)
		if err == nil {
			o.corsAllowedOrigins = norm
		}
	}
}

func (s *Server) invalidateCORSCache() {
	s.corsCache.invalidate()
}

func (s *Server) effectiveCORSOrigins(ctx context.Context) []string {
	if s.fullStore != nil {
		list, gen, ok := s.corsCache.get(time.Now())
		if !ok {
			cfg, err := s.fullStore.ConsoleConfig(ctx)
			if err != nil {
				return s.corsAllowedOrigins
			}
			list = cfg.CORSAllowedOriginsList()
			s.corsCache.setIfGeneration(gen, list, time.Now())
		}
		if len(list) > 0 {
			return list
		}
	}
	return s.corsAllowedOrigins
}

func isDataPlaneCORSPath(p string) bool {
	clean := path.Clean("/" + p)
	return strings.HasPrefix(clean, "/v1/") ||
		strings.HasPrefix(clean, "/v1beta/") ||
		strings.HasPrefix(clean, "/v2/")
}

func matchCORSOrigin(requestOrigin string, allowed []string) (string, bool) {
	if len(allowed) == 0 {
		return "", false
	}
	normReq, err := domain.NormalizeCORSOrigin(requestOrigin)
	if err != nil || normReq == "*" {
		return "", false
	}
	wildcard := false
	for _, entry := range allowed {
		if entry == "*" {
			wildcard = true
			continue
		}
		if entry == normReq {
			return requestOrigin, true
		}
	}
	if wildcard {
		return "*", true
	}
	return "", false
}

// applyDataPlaneCORS enforces strict tiered CORS:
//   - Applies ONLY to /v1/*, /v1beta/*, and /v2/* data-plane & media endpoints.
//   - NEVER opens cross-site CORS on cookie-authenticated /api/v1/* (Admin/Portal) or other routes.
//   - NEVER emits Access-Control-Allow-Credentials: true.
//   - NEVER reflects client Access-Control-Request-Headers (white-label firewall).
func (s *Server) applyDataPlaneCORS(w http.ResponseWriter, r *http.Request) bool {
	cleanPath := path.Clean("/" + r.URL.Path)
	if !isDataPlaneCORSPath(cleanPath) {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	allowed := s.effectiveCORSOrigins(r.Context())
	allowOrigin, ok := matchCORSOrigin(origin, allowed)
	if !ok {
		if r.Method == http.MethodOptions {
			w.Header().Add("Vary", "Origin")
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	}

	w.Header().Set("Access-Control-Allow-Origin", allowOrigin)
	w.Header().Add("Vary", "Origin")
	w.Header().Set("Access-Control-Expose-Headers", "X-RelayMux-Request-Id, Content-Type, Content-Length, Content-Range, Accept-Ranges")

	if r.Method == http.MethodOptions {
		w.Header().Add("Vary", "Access-Control-Request-Method")
		w.Header().Add("Vary", "Access-Control-Request-Headers")
		if strings.HasPrefix(cleanPath, "/v1/media/") {
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Range, Content-Type")
		} else {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", dataPlaneCORSAllowHeaders)
		}
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}
