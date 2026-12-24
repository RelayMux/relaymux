package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// WithCORSAllowedOrigins sets fallback allowed browser origins for /v1/* endpoints
// (typically from RELAYMUX_CORS_ALLOWED_ORIGINS). Non-empty Admin console_config
// cors_allowed_origins takes precedence over this startup list.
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

func (s *Server) effectiveCORSOrigins(ctx context.Context) []string {
	if s.fullStore != nil {
		if cfg, err := s.fullStore.ConsoleConfig(ctx); err == nil {
			if list := cfg.CORSAllowedOriginsList(); len(list) > 0 {
				return list
			}
		}
	}
	return s.corsAllowedOrigins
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
//   - Applies ONLY to /v1/* data-plane & media endpoints.
//   - NEVER opens cross-site CORS on cookie-authenticated /api/v1/* (Admin/Portal) or other routes.
//   - NEVER emits Access-Control-Allow-Credentials: true.
func (s *Server) applyDataPlaneCORS(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/v1/") {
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
		if strings.HasPrefix(r.URL.Path, "/v1/media/") {
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Range, Content-Type")
		} else {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-RelayMux-Zone, Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id")
		}
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}
