package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ratelimit"
)

type ctxKey int

const (
	ctxKeyUser ctxKey = iota
	ctxKeySession
	ctxKeyClientIP
	ctxKeyTokenScope
)

type apiTokenScope int

const (
	tokenScopeNone apiTokenScope = iota
	tokenScopeAdmin
	tokenScopeStorefront
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeProtocolError(w, "", http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable", "")
		return
	}
	if !s.allowAuthAction(w, r) {
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid login payload", "")
		return
	}
	ip := s.clientIP(r)
	attempt, retryAfter := s.loginGuard.Begin(req.Email, ip)
	if attempt == nil {
		writeAuthRateLimit(w, retryAfter)
		return
	}
	defer attempt.Cancel()
	user, rawToken, sess, err := s.auth.LoginWithTOTP(r.Context(), req.Email, req.Password, req.TOTPCode, ip, r.UserAgent())
	if err != nil {
		s.handleLoginFailure(w, r, attempt, err)
		return
	}
	attempt.Success()
	s.recordAuthEvent(r, domain.Actor{UserID: user.ID, IP: ip}, "auth.login.succeeded", "authenticated", 0)
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		Expires:  sess.ExpiresAt,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": sess.CSRFToken,
		"expires_at": sess.ExpiresAt,
	})
}

func (s *Server) handleLoginFailure(w http.ResponseWriter, r *http.Request, attempt *ratelimit.LoginAttempt, err error) {
	reason := "invalid_credentials"
	switch {
	case errors.Is(err, domain.ErrInvalidTOTP):
		reason = "invalid_totp"
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrAccountDisabled):
	default:
		writeDomainError(w, "", err, "")
		return
	}
	actor := domain.Actor{IP: s.clientIP(r)}
	allowed, retryAfter := attempt.Fail()
	s.recordAuthEvent(r, actor, "auth.login.failed", reason, 0)
	if !allowed {
		s.recordAuthEvent(r, actor, "auth.login.locked", "failure_limit", retryAfter)
		writeAuthRateLimit(w, retryAfter)
		return
	}
	if reason == "invalid_credentials" {
		writeProtocolError(w, "", http.StatusUnauthorized, reason, "invalid email or password", "")
		return
	}
	writeDomainError(w, "", err, "")
}

func writeAuthRateLimit(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	writeProtocolError(w, "", http.StatusTooManyRequests, "rate_limit_exceeded", "too many authentication attempts; please retry later", "")
}

func (s *Server) recordAuthEvent(r *http.Request, actor domain.Actor, action, reason string, retryAfter int) {
	if actor.UserID == "" {
		actor.UserID = "anonymous"
	}
	detail := map[string]any{"reason": reason}
	if retryAfter > 0 {
		detail["retry_after_sec"] = retryAfter
	}
	s.logger.InfoContext(r.Context(), action, "actor_user_id", actor.UserID, "ip", actor.IP, "reason", reason, "retry_after_sec", retryAfter)
	if err := s.fullStore.RecordSecurityAudit(r.Context(), actor, action, actor.UserID, detail); err != nil {
		s.logger.ErrorContext(r.Context(), "security audit write failed", "action", action, "actor_user_id", actor.UserID)
	}
}

func (s *Server) writeTOTPActionError(w http.ResponseWriter, r *http.Request, actor domain.Actor, action string, err error) {
	if errors.Is(err, domain.ErrInvalidTOTP) {
		s.recordAuthEvent(r, actor, "auth.totp.failed", action, 0)
	}
	writeDomainError(w, "", err, "")
}

func (s *Server) handleAdminTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	u := sessionUser(r.Context())
	brand := s.resolveBrandForRequest(r)
	secret, uri, err := s.auth.SetupTOTP(r.Context(), adminActor(r), u, brand.BrandName)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      secret,
		"otpauth_uri": uri,
	})
}

func (s *Server) handleAdminTOTPEnable(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	code, ok := decodeTOTPCode(w, r)
	if !ok {
		return
	}
	actor := adminActor(r)
	if err := s.auth.EnableTOTP(r.Context(), actor, actor.UserID, code); err != nil {
		s.writeTOTPActionError(w, r, actor, "admin_enable", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": true})
}

func (s *Server) handleAdminTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	code, ok := decodeTOTPCode(w, r)
	if !ok {
		return
	}
	actor := adminActor(r)
	if err := s.auth.DisableTOTP(r.Context(), actor, actor.UserID, code); err != nil {
		s.writeTOTPActionError(w, r, actor, "admin_disable", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": false})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if s.auth != nil {
		if c, err := r.Cookie(auth.SessionCookieName); err == nil {
			_ = s.auth.Logout(r.Context(), c.Value)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeProtocolError(w, "", http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable", "")
		return
	}
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "missing session cookie", "")
		return
	}
	user, sess, err := s.auth.AuthenticateSession(r.Context(), c.Value)
	if err != nil {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "invalid or expired session", "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       user,
		"csrf_token": sess.CSRFToken,
	})
}

func (s *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.auth == nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	c, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	user, sess, err := s.auth.AuthenticateSession(r.Context(), c.Value)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user":          user,
		"csrf_token":    sess.CSRFToken,
	})
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(next, true, false)
}

// requireStorefront permits Admin sessions, RELAYMUX_ADMIN_API_TOKEN, and the
// least-privilege RELAYMUX_STOREFRONT_API_TOKEN on commercial delivery routes.
func (s *Server) requireStorefront(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(next, true, true)
}

func (s *Server) requirePortal(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(next, false, false)
}

func (s *Server) requireSession(next http.HandlerFunc, adminOnly, allowStorefront bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || s.fullStore == nil {
			writeProtocolError(w, "", http.StatusServiceUnavailable, "session_unavailable", "session service unavailable", "")
			return
		}
		if adminOnly && (s.adminAPIToken != "" || s.storefrontAPIToken != "") {
			if authz := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authz), "bearer ") {
				provided := strings.TrimSpace(authz[len("bearer "):])
				isAdminToken := s.adminAPIToken != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(s.adminAPIToken)) == 1
				isStorefrontToken := s.storefrontAPIToken != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(s.storefrontAPIToken)) == 1
				if !isAdminToken && !isStorefrontToken {
					writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "invalid admin API token", "")
					return
				}
				if isStorefrontToken && !isAdminToken {
					if !allowStorefront {
						writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront API token is not permitted on this endpoint", "")
						return
					}
					ctx := context.WithValue(r.Context(), ctxKeyUser, domain.User{
						ID:     "system:storefront_token",
						Email:  "system:storefront_token",
						Role:   domain.RoleAdmin,
						Status: "active",
					})
					ctx = context.WithValue(ctx, ctxKeyTokenScope, tokenScopeStorefront)
					ctx, err := ledgerWriteContext(ctx, r)
					if err != nil {
						writeDomainError(w, "", err, "")
						return
					}
					next(w, r.WithContext(ctx))
					return
				}
				ctx := context.WithValue(r.Context(), ctxKeyUser, domain.User{
					ID:     "system:admin_token",
					Email:  "system:admin_token",
					Role:   domain.RoleAdmin,
					Status: "active",
				})
				ctx = context.WithValue(ctx, ctxKeyTokenScope, tokenScopeAdmin)
				ctx, err := ledgerWriteContext(ctx, r)
				if err != nil {
					writeDomainError(w, "", err, "")
					return
				}
				next(w, r.WithContext(ctx))
				return
			}
		}
		c, err := r.Cookie(auth.SessionCookieName)
		if err != nil || strings.TrimSpace(c.Value) == "" {
			writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
			return
		}
		user, sess, err := s.auth.AuthenticateSession(r.Context(), c.Value)
		if err != nil {
			writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "invalid or expired session", "")
			return
		}
		if adminOnly && user.Role != domain.RoleAdmin {
			writeProtocolError(w, "", http.StatusForbidden, "forbidden", "admin role required", "")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !auth.VerifyCSRFToken(strings.TrimSpace(r.Header.Get(auth.CSRFHeaderName)), sess.CSRFToken) {
				writeProtocolError(w, "", http.StatusForbidden, "csrf_invalid", "missing or invalid CSRF token", "")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser, user)
		ctx = context.WithValue(ctx, ctxKeySession, sess)
		ctx, err = ledgerWriteContext(ctx, r)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		next(w, r.WithContext(ctx))
	}
}

func isStorefrontCaller(ctx context.Context) bool {
	scope, _ := ctx.Value(ctxKeyTokenScope).(apiTokenScope)
	return scope == tokenScopeStorefront
}

// enforceStorefrontNonAdminUser blocks storefront tokens from inspecting or mutating admin accounts.
func (s *Server) enforceStorefrontNonAdminUser(w http.ResponseWriter, r *http.Request, userID string) bool {
	if !isStorefrontCaller(r.Context()) {
		return true
	}
	u, err := s.fullStore.GetUserByID(r.Context(), strings.TrimSpace(userID))
	if err != nil {
		writeDomainError(w, "", err, "")
		return false
	}
	if u.Role == domain.RoleAdmin {
		writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token cannot access admin users", "")
		return false
	}
	return true
}

// enforceStorefrontNonAdminKey blocks storefront tokens from mutating API keys owned by admin accounts.
func (s *Server) enforceStorefrontNonAdminKey(w http.ResponseWriter, r *http.Request, keyID string) bool {
	if !isStorefrontCaller(r.Context()) {
		return true
	}
	k, err := s.fullStore.GetAPIKeyByID(r.Context(), strings.TrimSpace(keyID))
	if err != nil {
		writeDomainError(w, "", err, "")
		return false
	}
	return s.enforceStorefrontNonAdminUser(w, r, k.UserID)
}

func sessionUser(ctx context.Context) domain.User {
	u, _ := ctx.Value(ctxKeyUser).(domain.User)
	return u
}

func sessionFromContext(ctx context.Context) domain.Session {
	sess, _ := ctx.Value(ctxKeySession).(domain.Session)
	return sess
}
