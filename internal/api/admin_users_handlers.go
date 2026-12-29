package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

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
	var body struct {
		Slug           *string   `json:"slug"`
		Name           *string   `json:"name"`
		AllowedModels  *[]string `json:"allowed_models"`
		RPMLimit       *int      `json:"rpm_limit"`
		MaxConcurrency *int      `json:"max_concurrency"`
		MaxAsyncTasks  *int      `json:"max_async_tasks"`
		IsDefault      *bool     `json:"is_default"`
		SortOrder      *int      `json:"sort_order"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid access tier payload", "")
		return
	}
	t, err := s.fullStore.GetAccessTier(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if body.Slug != nil {
		t.Slug = *body.Slug
	}
	if body.Name != nil {
		t.Name = *body.Name
	}
	if body.AllowedModels != nil {
		t.AllowedModels = *body.AllowedModels
	}
	if body.RPMLimit != nil {
		t.RPMLimit = *body.RPMLimit
	}
	if body.MaxConcurrency != nil {
		t.MaxConcurrency = *body.MaxConcurrency
	}
	if body.MaxAsyncTasks != nil {
		t.MaxAsyncTasks = *body.MaxAsyncTasks
	}
	if body.IsDefault != nil {
		t.IsDefault = *body.IsDefault
	}
	if body.SortOrder != nil {
		t.SortOrder = *body.SortOrder
	}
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
		Email                string `json:"email"`
		Password             string `json:"password"`
		AutoGeneratePassword bool   `json:"auto_generate_password"`
		Role                 string `json:"role"`
		BalanceMicro         int64  `json:"balance_micro"`
		TierID               string `json:"tier_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid user payload", "")
		return
	}
	role := domain.UserRole(strings.TrimSpace(body.Role))
	if role == "" {
		role = domain.RoleUser
	}
	if isStorefrontCaller(r.Context()) {
		if role != domain.RoleUser {
			writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token can only create standard users", "")
			return
		}
		if body.BalanceMicro != 0 {
			writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token cannot set initial balance", "")
			return
		}
	}
	u, err := s.auth.CreateUserWithOptions(r.Context(), auth.CreateUserInput{
		Email:                body.Email,
		Password:             body.Password,
		AutoGeneratePassword: body.AutoGeneratePassword,
		Role:                 role,
		InitialBalanceMicro:  body.BalanceMicro,
		TierID:               strings.TrimSpace(body.TierID),
		UpdatedBy:            sessionUser(r.Context()).Email,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleAdminSetUserTier(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TierID                 string      `json:"tier_id"`
		RPMLimitOverride       optionalInt `json:"rpm_limit_override"`
		MaxConcurrencyOverride optionalInt `json:"max_concurrency_override"`
		MaxAsyncTasksOverride  optionalInt `json:"max_async_tasks_override"`
		BypassRateLimits       *bool       `json:"bypass_rate_limits"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid user tier payload", "")
		return
	}
	userID := r.PathValue("id")
	if !s.enforceStorefrontNonAdminUser(w, r, userID) {
		return
	}
	if isStorefrontCaller(r.Context()) && body.BypassRateLimits != nil && *body.BypassRateLimits {
		writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token cannot enable rate-limit bypass", "")
		return
	}
	actor := sessionUser(r.Context())
	ov := domain.UserTierOverride{
		UserID:    userID,
		TierID:    body.TierID,
		UpdatedBy: actor.Email,
	}
	existing, hasExisting, err := s.fullStore.GetUserTierOverride(r.Context(), userID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if hasExisting {
		ov.RPMLimitOverride = existing.RPMLimitOverride
		ov.MaxConcurrencyOverride = existing.MaxConcurrencyOverride
		ov.MaxAsyncTasksOverride = existing.MaxAsyncTasksOverride
		ov.BypassRateLimits = existing.BypassRateLimits
	}
	if body.RPMLimitOverride.Set {
		ov.RPMLimitOverride = body.RPMLimitOverride.Val
	}
	if body.MaxConcurrencyOverride.Set {
		ov.MaxConcurrencyOverride = body.MaxConcurrencyOverride.Val
	}
	if body.MaxAsyncTasksOverride.Set {
		ov.MaxAsyncTasksOverride = body.MaxAsyncTasksOverride.Val
	}
	if body.BypassRateLimits != nil {
		ov.BypassRateLimits = *body.BypassRateLimits
	}
	updated, err := s.fullStore.UpsertUserTierOverride(r.Context(), ov)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

type optionalInt struct {
	Set bool
	Val *int
}

func (o *optionalInt) UnmarshalJSON(data []byte) error {
	o.Set = true
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		o.Val = nil
		return nil
	}
	var v int
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	o.Val = &v
	return nil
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
	if isStorefrontCaller(r.Context()) {
		if userID == "" {
			writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token requires user_id filter", "")
			return
		}
		if !s.enforceStorefrontNonAdminUser(w, r, userID) {
			return
		}
	}
	items, err := s.fullStore.ListAPIKeys(r.Context(), userID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID string `json:"user_id"`
		apiKeyFields
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid api key payload", "")
		return
	}
	if !s.enforceStorefrontNonAdminUser(w, r, body.UserID) {
		return
	}
	rec, rawSecret, err := s.createKey(r.Context(), body.UserID, body.apiKeyFields)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":    rec,
		"secret": rawSecret,
	})
}

func (s *Server) handleAdminUpdateKey(w http.ResponseWriter, r *http.Request) {
	if !s.enforceStorefrontNonAdminKey(w, r, r.PathValue("id")) {
		return
	}
	var body apiKeyFields
	if err := decodeStrictJSONBody(w, r, &body, 16<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key update payload", "")
		return
	}
	updated, err := s.fullStore.AdminUpdateAPIKey(r.Context(), adminActor(r), body.key(r.PathValue("id"), ""))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminRevokeKey(w http.ResponseWriter, r *http.Request) {
	if !s.enforceStorefrontNonAdminKey(w, r, r.PathValue("id")) {
		return
	}
	if err := s.fullStore.RevokeAPIKey(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
