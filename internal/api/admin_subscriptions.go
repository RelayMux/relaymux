package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Server) handleAdminListPlans(w http.ResponseWriter, r *http.Request) {
	items, err := s.subscription.ListPlans(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminCreatePlan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID                string           `json:"id"`
		Name              string           `json:"name"`
		PriceMicro        int64            `json:"price_micro"`
		DurationDays      int64            `json:"duration_days"`
		QuotaUnit         string           `json:"quota_unit"`
		QuotaTotal        *int64           `json:"quota_total"`
		Quota5hMicro      *int64           `json:"quota_5h_micro"`
		Quota7dMicro      *int64           `json:"quota_7d_micro"`
		StackingMode      string           `json:"stacking_mode"`
		ModelScope        []string         `json:"model_scope"`
		ModelWeights      map[string]int64 `json:"model_weights"`
		OutputTokenWeight int64            `json:"output_token_weight"`
		Enabled           *bool            `json:"enabled"`
		SortOrder         int              `json:"sort_order"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid subscription plan payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.subscription.CreatePlan(r.Context(), adminActor(r), domain.SubscriptionPlan{
		ID:                body.ID,
		Name:              body.Name,
		PriceMicro:        body.PriceMicro,
		DurationDays:      body.DurationDays,
		QuotaUnit:         body.QuotaUnit,
		QuotaTotal:        body.QuotaTotal,
		Quota5hMicro:      body.Quota5hMicro,
		Quota7dMicro:      body.Quota7dMicro,
		StackingMode:      body.StackingMode,
		ModelScope:        body.ModelScope,
		ModelWeights:      body.ModelWeights,
		OutputTokenWeight: body.OutputTokenWeight,
		Enabled:           enabled,
		SortOrder:         body.SortOrder,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdatePlan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision          int64            `json:"revision"`
		Name              string           `json:"name"`
		PriceMicro        int64            `json:"price_micro"`
		DurationDays      int64            `json:"duration_days"`
		QuotaUnit         string           `json:"quota_unit"`
		QuotaTotal        *int64           `json:"quota_total"`
		Quota5hMicro      *int64           `json:"quota_5h_micro"`
		Quota7dMicro      *int64           `json:"quota_7d_micro"`
		StackingMode      string           `json:"stacking_mode"`
		ModelScope        []string         `json:"model_scope"`
		ModelWeights      map[string]int64 `json:"model_weights"`
		OutputTokenWeight int64            `json:"output_token_weight"`
		Enabled           *bool            `json:"enabled"`
		SortOrder         *int             `json:"sort_order"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid subscription plan update payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	sortOrder := 0
	if body.SortOrder != nil {
		sortOrder = *body.SortOrder
	} else {
		existing, err := s.fullStore.GetLatestPlan(r.Context(), r.PathValue("id"))
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		sortOrder = existing.SortOrder
	}
	updated, err := s.subscription.UpdatePlan(r.Context(), adminActor(r), domain.SubscriptionPlan{
		ID:                r.PathValue("id"),
		Revision:          body.Revision,
		Name:              body.Name,
		PriceMicro:        body.PriceMicro,
		DurationDays:      body.DurationDays,
		QuotaUnit:         body.QuotaUnit,
		QuotaTotal:        body.QuotaTotal,
		Quota5hMicro:      body.Quota5hMicro,
		Quota7dMicro:      body.Quota7dMicro,
		StackingMode:      body.StackingMode,
		ModelScope:        body.ModelScope,
		ModelWeights:      body.ModelWeights,
		OutputTokenWeight: body.OutputTokenWeight,
		Enabled:           enabled,
		SortOrder:         sortOrder,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminGrantSubscription(w http.ResponseWriter, r *http.Request) {
	if !s.enforceStorefrontNonAdminUser(w, r, r.PathValue("id")) {
		return
	}
	var body struct {
		PlanID    string `json:"plan_id"`
		Queue     bool   `json:"queue"`
		SourceRef string `json:"source_ref"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(body.PlanID) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "plan_id is required", "")
		return
	}
	sub, replayed, err := s.subscription.AdminGrantSubscriptionWithOptions(r.Context(), adminActor(r), r.PathValue("id"), body.PlanID, store.AdminGrantSubscriptionOptions{
		Queue:     body.Queue,
		SourceRef: body.SourceRef,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, sub)
}

func (s *Server) handleAdminCreateRedeemBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind          string     `json:"kind"`
		AmountMicro   *int64     `json:"amount_micro"`
		PlanID        *string    `json:"plan_id"`
		CodeCount     int        `json:"code_count"`
		CodeExpiresAt *time.Time `json:"code_expires_at"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid redeem batch payload", "")
		return
	}
	created, err := s.subscription.CreateRedeemBatch(r.Context(), adminActor(r), domain.RedeemBatch{
		Kind:          strings.TrimSpace(body.Kind),
		AmountMicro:   body.AmountMicro,
		PlanID:        body.PlanID,
		CodeCount:     body.CodeCount,
		CodeExpiresAt: body.CodeExpiresAt,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminListRedeemBatches(w http.ResponseWriter, r *http.Request) {
	items, err := s.subscription.ListRedeemBatches(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminRevokeRedeemBatch(w http.ResponseWriter, r *http.Request) {
	revoked, err := s.subscription.RevokeRedeemBatch(r.Context(), adminActor(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"batch_id": r.PathValue("id"), "revoked_count": revoked})
}

func (s *Server) handlePortalWalletOptIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WalletOptIn *bool `json:"wallet_opt_in"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.WalletOptIn == nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "wallet_opt_in boolean is required", "")
		return
	}
	sub, err := s.subscription.SetWalletOptIn(r.Context(), sessionUser(r.Context()).ID, *body.WalletOptIn)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":            sub.ID,
		"plan_id":       sub.PlanID,
		"plan_revision": sub.PlanRevision,
		"status":        sub.Status,
		"starts_at":     sub.StartsAt,
		"expires_at":    sub.ExpiresAt,
		"wallet_opt_in": sub.WalletOptIn,
	})
}

func (s *Server) handlePortalRedeem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_redeem_code", "invalid, expired, or already redeemed code", "")
		return
	}
	res, err := s.subscription.Redeem(r.Context(), sessionUser(r.Context()).ID, body.Code)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}
