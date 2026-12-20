package api

import (
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
)

// WithTrustedProxyCIDRs enables client IP forwarding from explicitly trusted peers.
func WithTrustedProxyCIDRs(prefixes []netip.Prefix) Option {
	trusted := slices.Clone(prefixes)
	return func(o *serverOptions) { o.trustedProxies = trusted }
}

func WithAuthActionRateLimitForTest(maxReq int, window time.Duration) Option {
	return func(o *serverOptions) {
		if maxReq > 0 {
			o.authActionMaxReq = maxReq
		}
		if window > 0 {
			o.authActionWindow = window
		}
	}
}

type LoginGuardTestConfig struct {
	Now func() time.Time
}

func WithLoginGuardConfigForTest(cfg LoginGuardTestConfig) Option {
	return func(o *serverOptions) { o.loginGuardClock = cfg.Now }
}

func (s *Server) clientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(ctxKeyClientIP).(string); ok {
		return ip
	}
	return auth.ClientIP(r, s.trustedProxies)
}

func requestClientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(ctxKeyClientIP).(string); ok {
		return ip
	}
	return auth.ClientIP(r, nil)
}
