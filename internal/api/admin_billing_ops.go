package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleAdminListSubscriptions(w http.ResponseWriter, r *http.Request) {
	limit, err := parseQueryInt(r, "limit", 50)
	if err != nil || limit < 1 || limit > 200 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
		return
	}
	offset, err := parseQueryInt(r, "offset", 0)
	if err != nil || offset < 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "offset must be zero or greater", "")
		return
	}
	q := r.URL.Query()
	filter := domain.AdminSubscriptionFilter{
		UserID: strings.TrimSpace(q.Get("user_id")),
		Status: strings.TrimSpace(q.Get("status")),
		PlanID: strings.TrimSpace(q.Get("plan_id")),
		Limit:  limit,
		Offset: offset,
	}
	items, total, err := s.fullStore.ListAdminSubscriptions(r.Context(), filter)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": items, "total": total, "limit": limit, "offset": offset,
	})
}

func (s *Server) handleAdminExtendSubscription(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ExtendDays *int `json:"extend_days"`
		Days       *int `json:"days"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid subscription extend payload", "")
		return
	}
	days := 0
	if body.ExtendDays != nil {
		days = *body.ExtendDays
	} else if body.Days != nil {
		days = *body.Days
	} else {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "extend_days is required", "")
		return
	}
	sub, err := s.fullStore.ExtendUserSubscription(r.Context(), adminActor(r), r.PathValue("id"), days)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleAdminRevokeSubscription(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Reason string `json:"reason"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid subscription revoke payload", "")
		return
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid subscription revoke payload", "")
		return
	}
	sub, err := s.fullStore.RevokeUserSubscription(r.Context(), adminActor(r), r.PathValue("id"), body.Reason)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, sub)
}

func (s *Server) handleAdminResetSubscriptionQuota(w http.ResponseWriter, r *http.Request) {
	affected, err := s.fullStore.ResetSubscriptionQuota(r.Context(), adminActor(r), r.PathValue("id"), time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rows_affected": affected})
}

func (s *Server) handleAdminListOrders(w http.ResponseWriter, r *http.Request) {
	limit, err := parseQueryInt(r, "limit", 50)
	if err != nil || limit < 1 || limit > 200 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
		return
	}
	offset, err := parseQueryInt(r, "offset", 0)
	if err != nil || offset < 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "offset must be zero or greater", "")
		return
	}
	q := r.URL.Query()
	filter := domain.AdminOrderFilter{
		UserID: strings.TrimSpace(q.Get("user_id")),
		Status: strings.TrimSpace(q.Get("status")),
		Kind:   strings.TrimSpace(q.Get("kind")),
		Limit:  limit,
		Offset: offset,
	}
	items, total, err := s.fullStore.ListAdminOrders(r.Context(), filter)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": items, "total": total, "limit": limit, "offset": offset,
	})
}

func (s *Server) handleAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit, err := parseQueryInt(r, "limit", 50)
	if err != nil || limit < 1 || limit > 200 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "limit must be between 1 and 200", "")
		return
	}
	offset, err := parseQueryInt(r, "offset", 0)
	if err != nil || offset < 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "offset must be zero or greater", "")
		return
	}
	q := r.URL.Query()
	actor := strings.TrimSpace(q.Get("actor"))
	if actor == "" {
		actor = strings.TrimSpace(q.Get("actor_user_id"))
	}
	filter := domain.AuditLogFilter{
		Action:      strings.TrimSpace(q.Get("action")),
		ActorUserID: actor,
		Limit:       limit,
		Offset:      offset,
	}
	items, total, err := s.fullStore.ListAuditLogsFiltered(r.Context(), filter)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total": total, "limit": limit, "offset": offset, "data": items,
	})
}
