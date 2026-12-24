package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

type publicAnnouncementView struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Level     string     `json:"level"`
	Pinned    bool       `json:"pinned"`
	StartsAt  *time.Time `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (s *Server) versionOrDefault() string {
	if v := strings.TrimSpace(s.version); v != "" {
		return v
	}
	return "dev"
}

func (s *Server) handlePublicConsoleConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := s.fullStore.ConsoleConfig(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	pmCfg, err := s.fullStore.PaymuxSettings(ctx, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"registration_enabled":    cfg.RegistrationEnabled,
		"portal_modules":          cfg.PortalModules,
		"faq_items":               cfg.FAQList(),
		"gateway_endpoints":       cfg.GatewayEndpointList(),
		"footer_links":            cfg.FooterLinksValue(),
		"online_checkout_enabled": pmCfg.Enabled,
		"redeem_purchase_url":     cfg.RedeemPurchaseURL,
	})
}

func (s *Server) handlePublicAnnouncements(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListAnnouncements(r.Context(), true, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	views := make([]publicAnnouncementView, 0, len(items))
	for _, a := range items {
		views = append(views, publicAnnouncementView{
			ID:        a.ID,
			Title:     a.Title,
			Body:      a.Body,
			Level:     a.Level,
			Pinned:    a.Pinned,
			StartsAt:  a.StartsAt,
			EndsAt:    a.EndsAt,
			CreatedAt: a.CreatedAt,
			UpdatedAt: a.UpdatedAt,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"data": views})
}

func (s *Server) handlePublicStatus(w http.ResponseWriter, r *http.Request) {
	status := "ok"
	pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.fullStore.PingContext(pingCtx); err != nil {
		status = "degraded"
	}
	models, err := s.fullStore.ListStorefrontModelAvailability(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	snapshot := s.publicStatusSnapshot(r)
	checkedAt := time.Now().UTC()
	if snapshot.CheckedAt > 0 {
		checkedAt = time.Unix(snapshot.CheckedAt, 0).UTC()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          status,
		"version":         s.versionOrDefault(),
		"checked_at":      checkedAt,
		"models":          models,
		"observed_status": snapshot.Summary,
	})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil || s.fullStore == nil {
		writeProtocolError(w, "", http.StatusServiceUnavailable, "auth_unavailable", "auth service unavailable", "")
		return
	}
	if !s.requireInitialSetupComplete(w, r, "") {
		return
	}
	ip := s.clientIP(r)
	if allowed, retryAfter := s.registerLimiter.Allow(ip); !allowed {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeProtocolError(w, "", http.StatusTooManyRequests, "rate_limit_exceeded", "too many registration attempts; please retry later", "")
		return
	}
	cfg, err := s.fullStore.ConsoleConfig(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if !cfg.RegistrationEnabled {
		writeProtocolError(w, "", http.StatusForbidden, "registration_disabled", "self-registration is disabled", "")
		return
	}
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeStrictJSONBody(w, r, &req, 8192); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid registration payload", "")
		return
	}
	user, rawToken, sess, err := s.auth.RegisterUser(r.Context(), req.Email, req.Password, ip, r.UserAgent())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeCreatedSession(w, r, user, rawToken, sess)
}

func writeCreatedSession(w http.ResponseWriter, r *http.Request, user domain.User, rawToken string, sess domain.Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    rawToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		Expires:  sess.ExpiresAt,
	})
	writeJSON(w, http.StatusCreated, map[string]any{
		"user":       user,
		"csrf_token": sess.CSRFToken,
		"expires_at": sess.ExpiresAt,
	})
}
