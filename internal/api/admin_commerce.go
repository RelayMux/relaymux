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
	fxDone := make(chan struct{})
	go func() { defer close(fxDone); s.fx.Run(ctx) }()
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
		<-fxDone
		<-mmDone
		<-bkpDone
	}()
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

type s3SettingsUpdate struct {
	Enabled         bool    `json:"enabled"`
	Endpoint        string  `json:"endpoint"`
	Region          string  `json:"region"`
	Bucket          string  `json:"bucket"`
	Prefix          string  `json:"prefix"`
	AccessKeyID     string  `json:"access_key_id"`
	SecretAccessKey *string `json:"secret_access_key,omitempty"`
	ForcePathStyle  bool    `json:"force_path_style"`
	SignedURLTTLSec int     `json:"signed_url_ttl_sec,omitempty"`
	RetentionDays   int     `json:"retention_days,omitempty"`
	MaxStageBytes   int64   `json:"max_stage_bytes,omitempty"`
	ScheduleHours   int     `json:"schedule_hours,omitempty"`
}

func (u s3SettingsUpdate) toDomain() (domain.S3Config, bool) {
	keep := u.SecretAccessKey == nil
	sec := ""
	if u.SecretAccessKey != nil {
		sec = *u.SecretAccessKey
	}
	return domain.S3Config{
		Enabled:         u.Enabled,
		Endpoint:        u.Endpoint,
		Region:          u.Region,
		Bucket:          u.Bucket,
		Prefix:          u.Prefix,
		AccessKeyID:     u.AccessKeyID,
		SecretAccessKey: sec,
		ForcePathStyle:  u.ForcePathStyle,
		SignedURLTTLSec: u.SignedURLTTLSec,
		RetentionDays:   u.RetentionDays,
		MaxStageBytes:   u.MaxStageBytes,
		ScheduleHours:   u.ScheduleHours,
	}, keep
}

func (s *Server) handleCommerceSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var update struct {
			Revision     *int64          `json:"revision"`
			BaseCurrency domain.Currency `json:"base_currency"`
			Floor        *int64          `json:"margin_floor_bps"`
			Sync         *bool           `json:"sync_fx"`
			Guardrails   *struct {
				Mode              string   `json:"mode"`
				FailurePolicy     string   `json:"failure_policy"`
				ExternalURL       string   `json:"external_url,omitempty"`
				ExternalModel     string   `json:"external_model,omitempty"`
				ExternalAPIKey    *string  `json:"external_api_key,omitempty"`
				ExternalTimeoutMs int      `json:"external_timeout_ms,omitempty"`
				ExemptTiers       []string `json:"exempt_tiers,omitempty"`
				ExemptModels      []string `json:"exempt_models,omitempty"`
			} `json:"guardrails,omitempty"`
			Paymux *struct {
				Enabled  bool    `json:"enabled"`
				Endpoint string  `json:"endpoint"`
				Secret   *string `json:"secret,omitempty"`
			} `json:"paymux,omitempty"`
			MediaS3  *s3SettingsUpdate `json:"media_s3,omitempty"`
			BackupS3 *s3SettingsUpdate `json:"backup_s3,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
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
			keepKey := update.Guardrails.ExternalAPIKey == nil
			extKey := ""
			if update.Guardrails.ExternalAPIKey != nil {
				extKey = *update.Guardrails.ExternalAPIKey
			}
			if _, err := s.fullStore.SaveGuardrailsSettingsWithSecret(r.Context(), actor, domain.GuardrailsSettings{
				Mode:              update.Guardrails.Mode,
				FailurePolicy:     update.Guardrails.FailurePolicy,
				ExternalURL:       update.Guardrails.ExternalURL,
				ExternalModel:     update.Guardrails.ExternalModel,
				ExternalAPIKey:    extKey,
				ExternalTimeoutMs: update.Guardrails.ExternalTimeoutMs,
				ExemptTiers:       update.Guardrails.ExemptTiers,
				ExemptModels:      update.Guardrails.ExemptModels,
			}, keepKey); err != nil {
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
		if update.MediaS3 != nil {
			s3Cfg, keep := update.MediaS3.toDomain()
			if _, err := s.fullStore.SaveMediaS3Settings(r.Context(), actor, s3Cfg, keep); err != nil {
				writeDomainError(w, "", err, "")
				return
			}
		}
		if update.BackupS3 != nil {
			s3Cfg, keep := update.BackupS3.toDomain()
			if _, err := s.fullStore.SaveBackupS3Settings(r.Context(), actor, s3Cfg, keep); err != nil {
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
	mediaS3, err := s.fullStore.MediaS3Settings(r.Context(), false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	backupS3, err := s.fullStore.BackupS3Settings(r.Context(), false)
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
		"media_s3":   mediaS3,
		"backup_s3":  backupS3,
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
