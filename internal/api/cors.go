package api

import (
	"net/http"
	"path"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

const dataPlaneCORSAllowHeaders = "Authorization, Content-Type, Accept, X-API-Key, anthropic-version, x-goog-api-key, HTTP-Referer, X-Title, X-Requested-With, Idempotency-Key, X-RelayMux-Zone, Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id"

// WithCORSAllowedOrigins configures allowed browser origins for data-plane endpoints
// (/v1/*, /v1beta/*, /v2/*; typically from RELAYMUX_CORS_ALLOWED_ORIGINS).
// Passing nil keeps the default wildcard policy ("*"); passing a non-nil empty slice
// (e.g. from RELAYMUX_CORS_ALLOWED_ORIGINS=none) disables cross-origin data-plane CORS.
func WithCORSAllowedOrigins(origins []string) Option {
	return func(o *serverOptions) {
		if origins == nil {
			o.corsAllowedOrigins = []string{"*"}
			return
		}
		if len(origins) == 0 {
			o.corsAllowedOrigins = []string{}
			return
		}
		norm, err := domain.NormalizeCORSOrigins(origins)
		if err != nil {
			o.corsAllowedOrigins = []string{}
			return
		}
		o.corsAllowedOrigins = norm
	}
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
//   - Defaults to wildcard "*" for valid http(s) and browser-extension origins unless
//     restricted or disabled via startup configuration (RELAYMUX_CORS_ALLOWED_ORIGINS).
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
	allowOrigin, ok := matchCORSOrigin(origin, s.corsAllowedOrigins)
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
