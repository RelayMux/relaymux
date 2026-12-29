package api

import (
	"context"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) registerCommerceRoutes() {
	s.mux.HandleFunc("POST /api/v1/admin/models/{id}/simulate", s.requireAdmin(s.handlePricePreview))
	s.mux.HandleFunc("POST /api/v1/admin/models/{id}/reference-simulation", s.requireAdmin(s.handleReferenceSimulation))
	s.mux.HandleFunc("GET /api/v1/admin/models/{id}/reference-plans", s.requireAdmin(s.handleReferencePlan))
	s.mux.HandleFunc("POST /api/v1/admin/models/{id}/reference-plans", s.requireAdmin(s.handleReferencePlan))
	s.mux.HandleFunc("GET /api/v1/admin/providers/{id}/reference-contract", s.requireAdmin(s.handleReferenceContractDraft))
	s.mux.HandleFunc("PUT /api/v1/admin/providers/{id}/reference-contract", s.requireAdmin(s.handleReferenceContractDraft))
	s.mux.HandleFunc("GET /api/v1/admin/models/{id}/margin", s.requireAdmin(s.handlePricePreview))
	s.mux.HandleFunc("GET /api/v1/admin/analytics/margin", s.requireAdmin(s.handleAdminMarginAnalytics))
	s.mux.HandleFunc("GET /api/v1/admin/analytics/payments", s.requireAdmin(s.handlePaymentCurrencyReport))
	s.mux.HandleFunc("GET /api/v1/admin/analytics/models", s.requireAdmin(s.handleAdminModelTelemetry))
	s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/pricing-sync/preview", s.requireAdmin(s.handleAdminPricingSyncPreview))
	s.mux.HandleFunc("POST /api/v1/admin/providers/{id}/pricing-sync/apply", s.requireAdmin(s.handleAdminPricingSyncApply))
	s.mux.HandleFunc("GET /api/v1/admin/plans", s.requireStorefront(s.handleAdminListPlans))
	s.mux.HandleFunc("POST /api/v1/admin/plans", s.requireAdmin(s.handleAdminCreatePlan))
	s.mux.HandleFunc("PUT /api/v1/admin/plans/{id}", s.requireAdmin(s.handleAdminUpdatePlan))
	s.mux.HandleFunc("POST /api/v1/admin/users/{id}/subscriptions", s.requireStorefront(s.handleAdminGrantSubscription))
	s.registerHeadlessAdminRoutes()
	s.mux.HandleFunc("POST /api/v1/admin/redeem-batches", s.requireAdmin(s.handleAdminCreateRedeemBatch))
	s.mux.HandleFunc("GET /api/v1/admin/redeem-batches", s.requireAdmin(s.handleAdminListRedeemBatches))
	s.mux.HandleFunc("POST /api/v1/admin/redeem-batches/{id}/revoke", s.requireAdmin(s.handleAdminRevokeRedeemBatch))
	s.mux.HandleFunc("GET /api/v1/admin/settings", s.requireAdmin(s.handleAdminSettings))
	s.mux.HandleFunc("PUT /api/v1/admin/settings", s.requireAdmin(s.handleAdminSettings))
	s.mux.HandleFunc("GET /api/v1/admin/audit-logs", s.requireAdmin(s.handleAuditLogs))
	s.mux.HandleFunc("POST /api/v1/admin/status/maintenance", s.requireAdmin(s.handleScheduleStatusMaintenance))
	s.mux.HandleFunc("GET /api/v1/admin/status/incidents", s.requireAdmin(s.handleAdminListStatusIncidents))
	s.mux.HandleFunc("POST /api/v1/admin/status/incidents/{id}/resolve", s.requireAdmin(s.handleAdminResolveStatusIncident))
	s.mux.HandleFunc("POST /api/v1/admin/fx/sync", s.requireAdmin(s.handleSyncFX))
	s.registerPriceReferenceRoutes()
	s.mux.HandleFunc("GET /api/v1/admin/brands", s.requireAdmin(s.handleAdminListBrands))
	s.mux.HandleFunc("PUT /api/v1/admin/brands", s.requireAdmin(s.handleAdminUpsertBrand))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/setup", s.requireAdmin(s.handleAdminTOTPSetup))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/enable", s.requireAdmin(s.handleAdminTOTPEnable))
	s.mux.HandleFunc("POST /api/v1/admin/auth/totp/disable", s.requireAdmin(s.handleAdminTOTPDisable))

	// Data-plane virtual-key entitlement summary.
	s.mux.HandleFunc("GET /v1/entitlements", s.handleDataEntitlements)

	// Public white-label storefront endpoints (no auth).
	s.mux.HandleFunc("GET /api/v1/public/models", s.handlePublicModels)
	s.mux.HandleFunc("GET /api/v1/public/models/metrics", s.handlePublicModelMetrics)
	s.mux.HandleFunc("GET /api/v1/public/plans", s.handlePublicPlans)
	s.mux.HandleFunc("GET /api/v1/public/display-currency", s.handleDisplayCurrency)

	// Portal customer workspace endpoints (user session + CSRF + module flags).
	s.mux.HandleFunc("GET /api/v1/portal/conversion-receipts", s.requirePortalModule("overview", s.handleConversionReceipts))
	s.mux.HandleFunc("GET /api/v1/portal/overview", s.requirePortalModule("overview", s.handlePortalOverview))
	s.mux.HandleFunc("GET /api/v1/portal/analytics/models", s.requirePortalModule("overview", s.handlePortalModelAnalytics))
	s.mux.HandleFunc("GET /api/v1/portal/keys", s.requirePortalModule("keys", s.handlePortalListKeys))
	s.mux.HandleFunc("POST /api/v1/portal/keys", s.requirePortalModule("keys", s.handlePortalCreateKey))
	s.mux.HandleFunc("PUT /api/v1/portal/keys/{id}", s.requirePortalModule("keys", s.handlePortalUpdateKey))
	s.mux.HandleFunc("DELETE /api/v1/portal/keys/{id}", s.requirePortalModule("keys", s.handlePortalDeleteKey))
	s.mux.HandleFunc("GET /api/v1/portal/usage", s.requirePortalModule("usage", s.handlePortalUsage))
	s.mux.HandleFunc("GET /api/v1/portal/usage/trend", s.requirePortalModule("usage", s.handlePortalUsageTrend))
	s.mux.HandleFunc("PUT /api/v1/portal/subscription/wallet-opt-in", s.requirePortalModule("billing", s.handlePortalWalletOptIn))
	s.mux.HandleFunc("POST /api/v1/portal/redeem", s.requirePortalModule("billing", s.handlePortalRedeem))
	s.mux.HandleFunc("GET /api/v1/portal/orders/channels", s.requirePortalModule("billing", s.handleCheckoutChannels))
	s.mux.HandleFunc("POST /api/v1/portal/orders/quote", s.requirePortalModule("billing", s.handlePortalCreateOrder))
	s.mux.HandleFunc("POST /api/v1/portal/orders", s.requirePortalModule("billing", s.handlePortalCreateOrder))
	s.mux.HandleFunc("GET /api/v1/portal/orders", s.requirePortalModule("billing", s.handlePortalListOrders))
	s.mux.HandleFunc("POST /api/v1/payments/paymux/webhook", s.handlePaymuxWebhook)
}

func (s *Server) RunCommerceWorkers(ctx context.Context) {
	grDone := make(chan struct{})
	go func() {
		defer close(grDone)
		if s.guardrailEngine != nil {
			s.guardrailEngine.Run(ctx)
		}
	}()
	fxDone := make(chan struct{})
	go func() { defer close(fxDone); s.fx.Run(ctx) }()
	referenceDone := make(chan struct{})
	go func() {
		defer close(referenceDone)
		s.pricingsync.RunReferences(ctx, s.logger, s.logReferenceIncrease, s.onReferenceActivated)
	}()
	statusDone := make(chan struct{})
	go func() { defer close(statusDone); s.runStatusMonitor(ctx) }()
	mmDone := make(chan struct{})
	go func() {
		defer close(mmDone)
		if s.multimodal != nil {
			s.multimodal.Run(ctx)
		}
	}()
	bkpDone := make(chan struct{})
	go func() {
		defer close(bkpDone)
		if s.backup != nil {
			s.backup.RunScheduler(ctx)
		}
	}()
	defer func() {
		flushCtx, cancelFlush := context.WithTimeout(context.Background(), 3*time.Second)
		if err := s.fullStore.FlushKeyLastUsed(flushCtx); err != nil {
			s.logger.Warn("final key last-used flush failed", "error", err)
		}
		cancelFlush()
		if s.compute != nil {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.compute.Shutdown(shutdownCtx); err != nil {
				s.logger.Warn("compute background shutdown timed out", "error", err)
			}
		}
		<-fxDone
		<-referenceDone
		<-statusDone
		<-mmDone
		<-bkpDone
		<-grDone
	}()
	timer := time.NewTimer(0)
	defer timer.Stop()
	flushTicker := time.NewTicker(30 * time.Second)
	defer flushTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-flushTicker.C:
			flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := s.fullStore.FlushKeyLastUsed(flushCtx); err != nil && ctx.Err() == nil {
				s.logger.Warn("key last-used flush failed", "error", err)
			}
			cancel()
		case <-timer.C:
			mode, modeErr := s.fullStore.LedgerMaintenance(ctx)
			if modeErr != nil {
				s.logger.Warn("ledger maintenance state unavailable", "error", modeErr)
			}
			if mode.Mode == "normal" {
				s.activateDueReferenceBatches(ctx, time.Now().UTC())
				expCtx, stopExp := context.WithTimeout(ctx, 5*time.Second)
				if _, err := s.fullStore.ExpireSubscriptions(expCtx, time.Now().UTC()); err != nil && ctx.Err() == nil {
					s.logger.Warn("background subscription expiry failed", "error", err)
				}
				stopExp()
			}
			if mode.Mode == "normal" && s.paymentInbox != nil {
				drain, stop := context.WithTimeout(ctx, 10*time.Second)
				_, err := s.paymentInbox.Drain(drain, s.fullStore)
				stop()
				if err != nil && ctx.Err() == nil {
					s.logger.Error("payment inbox settlement retry needed")
				}
			}
			if mode.Mode != "normal" && mode.Mode != "draining" {
				timer.Reset(time.Minute)
				continue
			}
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
	return domain.Actor{UserID: sessionUser(r.Context()).ID, IP: requestClientIP(r)}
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
