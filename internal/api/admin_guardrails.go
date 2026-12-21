package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleAdminListGuardrailRules(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListGuardrailRules(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreateGuardrailRule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Pattern  string `json:"pattern"`
		Category string `json:"category"`
		Scope    string `json:"scope"`
		Action   string `json:"action"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid guardrail rule payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.fullStore.CreateGuardrailRule(r.Context(), adminActor(r), domain.GuardrailRule{
		Name:     body.Name,
		Kind:     body.Kind,
		Pattern:  body.Pattern,
		Category: body.Category,
		Scope:    body.Scope,
		Action:   body.Action,
		Enabled:  enabled,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	s.guardrailEngine.InvalidateRules(r.Context())
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateGuardrailRule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		Pattern  string `json:"pattern"`
		Category string `json:"category"`
		Scope    string `json:"scope"`
		Action   string `json:"action"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid guardrail rule payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	updated, err := s.fullStore.UpdateGuardrailRule(r.Context(), adminActor(r), domain.GuardrailRule{
		ID:       strings.TrimSpace(r.PathValue("id")),
		Name:     body.Name,
		Kind:     body.Kind,
		Pattern:  body.Pattern,
		Category: body.Category,
		Scope:    body.Scope,
		Action:   body.Action,
		Enabled:  enabled,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	s.guardrailEngine.InvalidateRules(r.Context())
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteGuardrailRule(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteGuardrailRule(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	s.guardrailEngine.InvalidateRules(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminBatchCreateGuardrailRules(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Keywords string `json:"keywords"`
		Category string `json:"category"`
		Scope    string `json:"scope"`
		Action   string `json:"action"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid keyword import payload", "")
		return
	}
	created, err := s.fullStore.BatchCreateGuardrailRules(r.Context(), adminActor(r), body.Keywords, domain.GuardrailRule{
		Scope: body.Scope, Action: body.Action, Category: body.Category, Enabled: true,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if len(created) > 0 {
		s.guardrailEngine.InvalidateRules(r.Context())
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": created, "created_count": len(created)})
}

func (s *Server) handleAdminGuardrailStats(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.fullStore.GuardrailsSettingsWithSecret(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, s.guardrailEngine.StatsForConfig(cfg))
}

func (s *Server) handleAdminTestGuardrails(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Stage      string   `json:"stage"`
		Text       string   `json:"text"`
		Images     []string `json:"images"`
		EndpointID string   `json:"endpoint_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil || (body.Stage != "pre" && body.Stage != "post") ||
		(strings.TrimSpace(body.Text) == "" && len(body.Images) == 0) || len(body.Images) > 16 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "provide pre or post stage and text or up to 16 images", "")
		return
	}
	cfg, err := s.fullStore.GuardrailsSettingsWithSecret(r.Context(), true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	result, err := s.guardrailEngine.TestModeration(r.Context(), cfg, body.Stage, body.Text, body.Images, strings.TrimSpace(body.EndpointID))
	if err != nil {
		if errors.Is(err, domain.ErrInvalidConfig) {
			writeDomainError(w, "", err, "")
			return
		}
		writeProtocolError(w, "", http.StatusBadGateway, "moderation_failed", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, result)
}
