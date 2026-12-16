package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleAdminListTiers(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListAccessTiers(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateTier(w http.ResponseWriter, r *http.Request) {
	var t domain.AccessTier
	if err := decodeJSONBody(r, &t); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid access tier payload", "")
		return
	}
	created, err := s.fullStore.CreateAccessTier(r.Context(), t)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateTier(w http.ResponseWriter, r *http.Request) {
	var t domain.AccessTier
	if err := decodeJSONBody(r, &t); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid access tier payload", "")
		return
	}
	t.ID = r.PathValue("id")
	updated, err := s.fullStore.UpdateAccessTier(r.Context(), t)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListUsers(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		Role         string `json:"role"`
		BalanceMicro int64  `json:"balance_micro"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid user payload", "")
		return
	}
	role := domain.UserRole(strings.TrimSpace(body.Role))
	if role == "" {
		role = domain.RoleUser
	}
	u, err := s.auth.CreateUser(r.Context(), body.Email, body.Password, role, body.BalanceMicro)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleAdminSetUserTier(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TierID                 string `json:"tier_id"`
		RPMLimitOverride       *int   `json:"rpm_limit_override"`
		MaxConcurrencyOverride *int   `json:"max_concurrency_override"`
		MaxAsyncTasksOverride  *int   `json:"max_async_tasks_override"`
		BypassRateLimits       bool   `json:"bypass_rate_limits"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid user tier payload", "")
		return
	}
	actor := sessionUser(r.Context())
	ov, err := s.fullStore.UpsertUserTierOverride(r.Context(), domain.UserTierOverride{
		UserID:                 r.PathValue("id"),
		TierID:                 body.TierID,
		RPMLimitOverride:       body.RPMLimitOverride,
		MaxConcurrencyOverride: body.MaxConcurrencyOverride,
		MaxAsyncTasksOverride:  body.MaxAsyncTasksOverride,
		BypassRateLimits:       body.BypassRateLimits,
		UpdatedBy:              actor.Email,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleAdminAdjustBalance(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeltaMicro     int64  `json:"delta_micro"`
		EventType      string `json:"event_type"`
		Note           string `json:"note"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid balance adjustment payload", "")
		return
	}
	res, err := s.ledger.AdminAdjust(r.Context(), adminActor(r), r.PathValue("id"), body.DeltaMicro, body.EventType, body.Note, body.IdempotencyKey)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminListKeys(w http.ResponseWriter, r *http.Request) {
	userID := strings.TrimSpace(r.URL.Query().Get("user_id"))
	items, err := s.fullStore.ListAPIKeys(r.Context(), userID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID         string     `json:"user_id"`
		Name           string     `json:"name"`
		AllowedModels  []string   `json:"allowed_models"`
		RPMLimit       *int       `json:"rpm_limit"`
		MaxConcurrency *int       `json:"max_concurrency"`
		BudgetMicro    *int64     `json:"budget_micro"`
		ExpiresAt      *time.Time `json:"expires_at"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid api key payload", "")
		return
	}
	rec, rawSecret, err := s.auth.CreateAPIKeyWithOptions(r.Context(), auth.CreateAPIKeyInput{
		UserID:         body.UserID,
		Name:           body.Name,
		AllowedModels:  body.AllowedModels,
		RPMLimit:       body.RPMLimit,
		MaxConcurrency: body.MaxConcurrency,
		BudgetMicro:    body.BudgetMicro,
		ExpiresAt:      body.ExpiresAt,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":    rec,
		"secret": rawSecret,
	})
}

func (s *Server) handleAdminRevokeKey(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.RevokeAPIKey(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
