package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/subscription"
)

func (s *Server) registerHeadlessAdminRoutes() {
	s.mux.HandleFunc("GET /api/v1/admin/users/{id}/entitlements", s.requireStorefront(s.handleAdminUserEntitlements))
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/redeem", s.requireStorefront(s.handleAdminUserRedeem))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-codes/provision", s.requireStorefront(s.handleAdminProvisionRedeemCode))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-codes/inspect", s.requireStorefront(s.handleAdminInspectRedeemCode))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-codes/revoke", s.requireStorefront(s.handleAdminRevokeRedeemCode))
	s.mux.HandleFunc("POST /api/v1/admin/subscriptions/batch-provision", s.requireStorefront(s.handleAdminBatchProvisionSubscriptions))
}

func (s *Server) handleAdminUserRedeem(w http.ResponseWriter, r *http.Request) {
	userID := strings.TrimSpace(r.PathValue("id"))
	if !s.enforceStorefrontNonAdminUser(w, r, userID) {
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid redeem payload", "")
		return
	}
	if strings.TrimSpace(body.Code) == "" {
		if _, err := s.fullStore.GetUserByID(r.Context(), userID); err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_redeem_code", "invalid, expired, or already redeemed code", "")
		return
	}
	res, err := s.subscription.AdminRedeem(r.Context(), adminActor(r), userID, body.Code)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminProvisionRedeemCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code           string     `json:"code"`
		EmailPrefix    string     `json:"email_prefix"`
		EmailDomain    string     `json:"email_domain"`
		TierID         string     `json:"tier_id"`
		KeyName        string     `json:"key_name"`
		AllowedModels  []string   `json:"allowed_models"`
		AllowedIPs     []string   `json:"allowed_ips"`
		RPMLimit       *int       `json:"rpm_limit"`
		MaxConcurrency *int       `json:"max_concurrency"`
		BudgetMicro    *int64     `json:"budget_micro"`
		ExpiresAt      *time.Time `json:"expires_at"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 16<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid provision payload", "")
		return
	}
	if strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_redeem_code", "invalid, expired, or already redeemed code", "")
		return
	}
	res, err := s.subscription.ProvisionWithRedeemCode(r.Context(), adminActor(r), subscription.ProvisionRequest{
		Code:           body.Code,
		EmailPrefix:    body.EmailPrefix,
		EmailDomain:    body.EmailDomain,
		TierID:         body.TierID,
		UpdatedBy:      sessionUser(r.Context()).Email,
		KeyName:        body.KeyName,
		AllowedModels:  body.AllowedModels,
		AllowedIPs:     body.AllowedIPs,
		RPMLimit:       body.RPMLimit,
		MaxConcurrency: body.MaxConcurrency,
		BudgetMicro:    body.BudgetMicro,
		KeyExpiresAt:   body.ExpiresAt,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleAdminInspectRedeemCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid inspect payload", "")
		return
	}
	res, err := s.subscription.InspectRedeemCode(r.Context(), body.Code)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminRevokeRedeemCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid revoke payload", "")
		return
	}
	if strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_redeem_code", "invalid redeem code format", "")
		return
	}
	res, err := s.subscription.RevokeRedeemCode(r.Context(), adminActor(r), body.Code)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminBatchProvisionSubscriptions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PlanID          string     `json:"plan_id"`
		TierID          string     `json:"tier_id"`
		EmailPrefix     string     `json:"email_prefix"`
		EmailDomain     string     `json:"email_domain"`
		KeyName         string     `json:"key_name"`
		AllowedModels   []string   `json:"allowed_models"`
		AllowedIPs      []string   `json:"allowed_ips"`
		RPMLimit        *int       `json:"rpm_limit"`
		MaxConcurrency  *int       `json:"max_concurrency"`
		BudgetMicro     *int64     `json:"budget_micro"`
		ExpiresAt       *time.Time `json:"expires_at"`
		Count           int        `json:"count"`
		SourceRefPrefix string     `json:"source_ref_prefix"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 16<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid batch provision payload", "")
		return
	}
	res, err := s.subscription.BatchProvisionSubscriptions(r.Context(), adminActor(r), subscription.BatchProvisionRequest{
		PlanID:          body.PlanID,
		TierID:          body.TierID,
		UpdatedBy:       sessionUser(r.Context()).Email,
		EmailPrefix:     body.EmailPrefix,
		EmailDomain:     body.EmailDomain,
		KeyName:         body.KeyName,
		AllowedModels:   body.AllowedModels,
		AllowedIPs:      body.AllowedIPs,
		RPMLimit:        body.RPMLimit,
		MaxConcurrency:  body.MaxConcurrency,
		BudgetMicro:     body.BudgetMicro,
		KeyExpiresAt:    body.ExpiresAt,
		Count:           body.Count,
		SourceRefPrefix: body.SourceRefPrefix,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, res)
}
