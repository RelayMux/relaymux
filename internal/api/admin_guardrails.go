package api

import (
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
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteGuardrailRule(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteGuardrailRule(r.Context(), adminActor(r), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
