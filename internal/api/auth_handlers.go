package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

type ctxKey int

const (
	ctxKeyUser ctxKey = iota
	ctxKeySession
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeProtocolError(w, "", http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable", "")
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
	user, rawToken, sess, err := s.auth.LoginWithTOTP(r.Context(), req.Email, req.Password, req.TOTPCode, clientRemoteIP(r), r.UserAgent())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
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

func (s *Server) handleAdminTOTPSetup(w http.ResponseWriter, r *http.Request) {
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
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSONBody(r, &body); err != nil || strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "6-digit code is required", "")
		return
	}
	if err := s.auth.EnableTOTP(r.Context(), adminActor(r), sessionUser(r.Context()).ID, body.Code); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": true})
}

func (s *Server) handleAdminTOTPDisable(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeJSONBody(r, &body); err != nil || strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "6-digit code is required", "")
		return
	}
	if err := s.auth.DisableTOTP(r.Context(), adminActor(r), sessionUser(r.Context()).ID, body.Code); err != nil {
		writeDomainError(w, "", err, "")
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
	return s.requireSession(next, true)
}

func (s *Server) requirePortal(next http.HandlerFunc) http.HandlerFunc {
	return s.requireSession(next, false)
}

func (s *Server) requireSession(next http.HandlerFunc, adminOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || s.fullStore == nil {
			writeProtocolError(w, "", http.StatusServiceUnavailable, "session_unavailable", "session service unavailable", "")
			return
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
			if strings.TrimSpace(r.Header.Get(auth.CSRFHeaderName)) != sess.CSRFToken {
				writeProtocolError(w, "", http.StatusForbidden, "csrf_invalid", "missing or invalid CSRF token", "")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser, user)
		ctx = context.WithValue(ctx, ctxKeySession, sess)
		next(w, r.WithContext(ctx))
	}
}

func sessionUser(ctx context.Context) domain.User {
	u, _ := ctx.Value(ctxKeyUser).(domain.User)
	return u
}

func sessionFromContext(ctx context.Context) domain.Session {
	sess, _ := ctx.Value(ctxKeySession).(domain.Session)
	return sess
}
