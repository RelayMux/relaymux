package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerCommerceRoutes() {
	s.mux.HandleFunc("POST /api/v1/admin/models/{id}/simulate", s.requireAdmin(s.handlePricePreview))
	s.mux.HandleFunc("GET /api/v1/admin/models/{id}/margin", s.requireAdmin(s.handlePricePreview))
	s.mux.HandleFunc("GET /api/v1/admin/analytics/margin", s.requireAdmin(s.handleAdminMarginAnalytics))
	s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/pricing-sync/preview", s.requireAdmin(s.handleAdminPricingSyncPreview))
	s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/pricing-sync/apply", s.requireAdmin(s.handleAdminPricingSyncApply))
	s.mux.HandleFunc("GET /api/v1/admin/plans", s.requireAdmin(s.handleAdminListPlans))
	s.mux.HandleFunc("POST /api/v1/admin/plans", s.requireAdmin(s.handleAdminCreatePlan))
	s.mux.HandleFunc("PUT /api/v1/admin/plans/{id}", s.requireAdmin(s.handleAdminUpdatePlan))
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/subscriptions", s.requireAdmin(s.handleAdminGrantSubscription))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-batches", s.requireAdmin(s.handleAdminCreateRedeemBatch))
	s.mux.HandleFunc("GET /api/v1/admin/redeem-batches", s.requireAdmin(s.handleAdminListRedeemBatches))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-batches/{id}/revoke", s.requireAdmin(s.handleAdminRevokeRedeemBatch))
	s.mux.HandleFunc("GET /api/v1/admin/settings", s.requireAdmin(s.handleCommerceSettings))
	s.mux.HandleFunc("PUT /api/v1/admin/settings", s.requireAdmin(s.handleCommerceSettings))
	s.mux.HandleFunc("GET /api/v1/admin/audit-logs", s.requireAdmin(s.handleAuditLogs))
	s.mux.HandleFunc("POST /api/v1/admin/fx/sync", s.requireAdmin(s.handleSyncFX))
	s.mux.HandleFunc("GET /api/v1/admin/brands", s.requireAdmin(s.handleAdminListBrands))
	s.mux.HandleFunc("PUT /api/v1/admin/brands", s.requireAdmin(s.handleAdminUpsertBrand))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/setup", s.requireAdmin(s.handleAdminTOTPSetup))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/enable", s.requireAdmin(s.handleAdminTOTPEnable))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/disable", s.requireAdmin(s.handleAdminTOTPDisable))

	// Public white-label storefront endpoints (no auth).
	s.mux.HandleFunc("GET /api/v1/public/models", s.handlePublicModels)
	s.mux.HandleFunc("GET /api/v1/public/plans", s.handlePublicPlans)

	// Portal customer workspace endpoints (user session + CSRF on mutations).
	s.mux.HandleFunc("GET /api/v1/portal/overview", s.requirePortal(s.handlePortalOverview))
	s.mux.HandleFunc("GET /api/v1/portal/keys", s.requirePortal(s.handlePortalListKeys))
	s.mux.HandleFunc("POST /api/v1/portal/keys", s.requirePortal(s.handlePortalCreateKey))
	s.mux.HandleFunc("PUT /api/v1/portal/keys/{id}", s.requirePortal(s.handlePortalUpdateKey))
	s.mux.HandleFunc("DELETE /api/v1/portal/keys/{id}", s.requirePortal(s.handlePortalDeleteKey))
	s.mux.HandleFunc("GET /api/v1/portal/usage", s.requirePortal(s.handlePortalUsage))
	s.mux.HandleFunc("PUT /api/v1/portal/subscription/wallet-opt-in", s.requirePortal(s.handlePortalWalletOptIn))
	s.mux.HandleFunc("POST /api/v1/portal/redeem", s.requirePortal(s.handlePortalRedeem))
	s.mux.HandleFunc("POST /api/v1/portal/orders", s.requirePortal(s.handlePortalCreateOrder))
	s.mux.HandleFunc("GET /api/v1/portal/orders", s.requirePortal(s.handlePortalListOrders))
	s.mux.HandleFunc("POST /api/v1/payments/paymux/webhook", s.handlePaymuxWebhook)
}

func (s *Server) RunCommerceWorkers(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); s.fx.Run(ctx) }()
	defer func() { <-done }()
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			retry, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := s.fullStore.RecoverUsage(retry)
			cancel()
			if err != nil && ctx.Err() == nil {
				s.logger.Error("pending usage recovery failed", "error", err)
			}
			timer.Reset(time.Minute)
		}
	}
}

func adminActor(r *http.Request) domain.Actor {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	return domain.Actor{UserID: sessionUser(r.Context()).ID, IP: ip}
}

func (s *Server) handleCommerceSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var update struct {
			Revision     *int64                     `json:"revision"`
			BaseCurrency domain.Currency            `json:"base_currency"`
			Floor        *int64                     `json:"margin_floor_bps"`
			Sync         *bool                      `json:"sync_fx"`
			Guardrails   *domain.GuardrailsSettings `json:"guardrails,omitempty"`
			Paymux       *struct {
				Enabled  bool    `json:"enabled"`
				Endpoint string  `json:"endpoint"`
				Secret   *string `json:"secret,omitempty"`
			} `json:"paymux,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&update) != nil || dec.Decode(new(any)) != io.EOF || update.Revision == nil || update.Floor == nil || update.Sync == nil {
			writeProtocolError(w, "", 400, "invalid_request", "provide revision, base_currency, margin_floor_bps and sync_fx", "")
			return
		}
		actor := adminActor(r)
		cfg, err := s.fullStore.SaveCommerceSettings(r.Context(), actor, domain.CommerceSettings{Revision: *update.Revision, BaseCurrency: update.BaseCurrency, MarginFloorBPS: *update.Floor, SyncFX: *update.Sync})
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if update.Guardrails != nil {
			if _, err := s.fullStore.SaveGuardrailsSettings(r.Context(), actor, *update.Guardrails); err != nil {
				writeDomainError(w, "", err, "")
				return
			}
		}
		if update.Paymux != nil {
			keep := update.Paymux.Secret == nil
			sec := ""
			if update.Paymux.Secret != nil {
				sec = *update.Paymux.Secret
			}
			if _, err := s.fullStore.SavePaymuxSettings(r.Context(), actor, domain.PaymuxSettings{
				Enabled:  update.Paymux.Enabled,
				Endpoint: update.Paymux.Endpoint,
				Secret:   sec,
			}, keep); err != nil {
				writeDomainError(w, "", err, "")
				return
			}
		}
		writeJSON(w, 200, cfg)
		return
	}
	cfg, err := s.fullStore.CommerceSettings(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	grCfg, err := s.fullStore.GuardrailsSettings(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	pmCfg, err := s.fullStore.PaymuxSettings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	q, err := s.fullStore.LatestFX(r.Context())
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	payload := map[string]any{
		"settings":   cfg,
		"guardrails": grCfg,
		"paymux":     pmCfg,
		"fx_status":  "missing",
	}
	if err == nil {
		payload["usd_cny"] = q
		payload["fx_status"] = "current"
		if q.Stale(time.Now()) {
			payload["fx_status"] = "stale"
		}
	}
	writeJSON(w, 200, payload)
}

func (s *Server) handleSyncFX(w http.ResponseWriter, r *http.Request) {
	q, err := s.fx.Sync(r.Context(), adminActor(r))
	if err != nil {
		s.logger.Error("manual FX sync failed", "error", err)
		writeProtocolError(w, "", http.StatusBadGateway, "fx_sync_failed", "unable to refresh USD/CNY quote", "")
		return
	}
	writeJSON(w, 200, q)
}

func (s *Server) handleAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if r.URL.Query().Has("limit") {
		n, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || n < 1 || n > 200 {
			writeProtocolError(w, "", 400, "invalid_request", "limit must be between 1 and 200", "")
			return
		}
		limit = n
	}
	items, err := s.fullStore.ListAuditLogs(r.Context(), limit)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, 200, map[string]any{"data": items})
}
