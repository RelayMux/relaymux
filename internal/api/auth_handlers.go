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
	}
	if err := decodeJSONBody(r, &req); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid login payload", "")
		return
	}
	user, rawToken, sess, err := s.auth.Login(r.Context(), req.Email, req.Password, r.RemoteAddr, r.UserAgent())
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
