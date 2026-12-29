package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerM6OpsRoutes() {
	s.mux.HandleFunc("GET /api/v1/portal/keys/{id}/secret", s.requirePortalModule("keys", s.handlePortalGetKeySecret))
	s.mux.HandleFunc("PUT /api/v1/portal/keys/{id}/status", s.requirePortalModule("keys", s.handlePortalUpdateKeyStatus))
	s.mux.HandleFunc("PUT /api/v1/admin/keys/{id}/status", s.requireStorefront(s.handleAdminUpdateKeyStatus))
	s.mux.HandleFunc("GET /api/v1/admin/redeem-codes", s.requireAdmin(s.handleAdminListRedeemCodes))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-codes/purge-invalid", s.requireAdmin(s.handleAdminPurgeInvalidRedeemCodes))
}

func decodeAPIKeyStatusRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key status payload", "")
		return "", false
	}
	status := strings.ToLower(strings.TrimSpace(body.Status))
	if status != domain.APIKeyStatusActive && status != domain.APIKeyStatusDisabled {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "status must be active or disabled", "")
		return "", false
	}
	return status, true
}

func (s *Server) handlePortalGetKeySecret(w http.ResponseWriter, r *http.Request) {
	keyID := strings.TrimSpace(r.PathValue("id"))
	secret, err := s.fullStore.GetOwnedAPIKeySecret(r.Context(), sessionUser(r.Context()).ID, keyID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{
		"id":     keyID,
		"secret": secret,
	})
}

func (s *Server) handlePortalUpdateKeyStatus(w http.ResponseWriter, r *http.Request) {
	status, ok := decodeAPIKeyStatusRequest(w, r)
	if !ok {
		return
	}
	key, err := s.fullStore.SetOwnedAPIKeyStatus(r.Context(), sessionUser(r.Context()).ID, r.PathValue("id"), status)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, domain.APIKeyStatusResult{ID: key.ID, Status: key.Status})
}

func (s *Server) handleAdminUpdateKeyStatus(w http.ResponseWriter, r *http.Request) {
	if !s.enforceStorefrontNonAdminKey(w, r, r.PathValue("id")) {
		return
	}
	status, ok := decodeAPIKeyStatusRequest(w, r)
	if !ok {
		return
	}
	key, err := s.fullStore.AdminSetAPIKeyStatus(r.Context(), adminActor(r), r.PathValue("id"), status)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, domain.APIKeyStatusResult{ID: key.ID, Status: key.Status})
}

func (s *Server) handleAdminListRedeemCodes(w http.ResponseWriter, r *http.Request) {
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
	status := strings.ToLower(strings.TrimSpace(q.Get("status")))
	switch status {
	case "", domain.RedeemCodeStatusUnused, domain.RedeemCodeStatusRedeemed, domain.RedeemCodeStatusRevoked:
	default:
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "status must be unused, redeemed, or revoked", "")
		return
	}
	items, total, err := s.fullStore.ListRedeemCodes(r.Context(), domain.RedeemCodeFilter{
		BatchID: strings.TrimSpace(q.Get("batch_id")),
		Status:  status,
		Limit:   limit,
		Offset:  offset,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, domain.RedeemCodePage{Items: items, Total: total})
}

func (s *Server) handleAdminPurgeInvalidRedeemCodes(w http.ResponseWriter, r *http.Request) {
	revoked, err := s.fullStore.PurgeInvalidRedeemCodes(r.Context(), adminActor(r), time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": revoked})
}
