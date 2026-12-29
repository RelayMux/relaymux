package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

type portalModelView struct {
	ID                   string                  `json:"id"`
	DisplayName          string                  `json:"display_name"`
	Modality             domain.Modality         `json:"modality"`
	AccessMode           domain.AccessMode       `json:"access_mode"`
	BillingMode          domain.BillingMode      `json:"billing_mode"`
	InputMicroPer1M      int64                   `json:"input_micro_per_1m"`
	OutputMicroPer1M     int64                   `json:"output_micro_per_1m"`
	CacheReadMicroPer1M  int64                   `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M int64                   `json:"cache_write_micro_per_1m"`
	FixedMicro           int64                   `json:"fixed_micro"`
	RetailSpecJSON       string                  `json:"retail_spec_json"`
	Available            bool                    `json:"available"`
	SitePricing          *catalogPricing         `json:"site_pricing,omitempty"`
	OfficialReference    *officialPriceReference `json:"official_reference,omitempty"`
	ExclusivePricing     *catalogPricing         `json:"exclusive_pricing,omitempty"`
}

func (s *Server) requirePortalModule(module string, next http.HandlerFunc) http.HandlerFunc {
	return s.requirePortal(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := s.fullStore.ConsoleConfig(r.Context())
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if !portalModuleEnabled(cfg.PortalModules, module) {
			writeProtocolError(w, "", http.StatusForbidden, "module_disabled", "workspace module is disabled", "")
			return
		}
		next(w, r)
	})
}

func portalModuleEnabled(m domain.PortalModulesConfig, module string) bool {
	switch module {
	case "overview":
		return m.Overview
	case "models":
		return m.Models
	case "keys":
		return m.Keys
	case "usage":
		return m.Usage
	case "tasks":
		return m.Tasks
	case "billing":
		return m.Billing
	case "plans":
		return m.Plans
	case "playground":
		return m.Playground
	default:
		return false
	}
}

func (s *Server) portalPlansEnabled(ctx context.Context) (bool, error) {
	if s.fullStore == nil {
		return false, nil
	}
	cfg, err := s.fullStore.ConsoleConfig(ctx)
	return portalModuleEnabled(cfg.PortalModules, "plans"), err
}

func (s *Server) handlePortalModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)
	models, err := s.fullStore.ListModels(ctx, true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	limits, err := s.fullStore.ResolveEffectiveUserLimits(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	tier, err := s.fullStore.GetAccessTier(ctx, limits.TierID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	official, err := s.catalogOfficialPrices(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]portalModelView, 0, len(models))
	for _, m := range models {
		available := auth.MatchModelScope(limits.AllowedModels, m.ID, m.AccessMode == domain.AccessWhitelistOnly)
		if !m.VisibleInStorefront && !(m.AccessMode == domain.AccessWhitelistOnly && available) {
			continue
		}
		m, err = s.publicRetail(r.Context(), m, cfg.BaseCurrency)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		retail := catalogRetailItems(m)
		var exclusive *catalogPricing
		if available {
			exclusive, err = s.catalogExclusivePrice(ctx, u, m, cfg.BaseCurrency, retail)
			if err != nil {
				writeDomainError(w, "", err, "")
				return
			}
		}
		out = append(out, portalModelView{
			SitePricing:          catalogPriceView(retail, cfg.BaseCurrency),
			OfficialReference:    official(m, retail),
			ExclusivePricing:     exclusive,
			ID:                   m.ID,
			DisplayName:          m.DisplayName,
			Modality:             m.Modality,
			AccessMode:           m.AccessMode,
			BillingMode:          m.BillingMode,
			InputMicroPer1M:      m.InputMicroPer1M,
			OutputMicroPer1M:     m.OutputMicroPer1M,
			CacheReadMicroPer1M:  m.CacheReadMicroPer1M,
			CacheWriteMicroPer1M: m.CacheWriteMicroPer1M,
			FixedMicro:           m.FixedMicro,
			RetailSpecJSON:       m.RetailSpecJSON,
			Available:            available,
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": cfg.BaseCurrency,
		"tier_name":     tier.Name,
		"data":          out,
	})
}

func (s *Server) handlePortalUsage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, since, until, fromRaw, toRaw, errMsg := parseUsageDateRange(r, 30)
	if errMsg != "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", errMsg, "")
		return
	}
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
	records, summary, total, err := s.fullStore.ListPortalUsage(r.Context(), sessionUser(r.Context()).ID, domain.PortalUsageFilter{
		Since:    since,
		Until:    until,
		ModelID:  strings.TrimSpace(q.Get("model")),
		APIKeyID: strings.TrimSpace(q.Get("api_key_id")),
		Status:   strings.TrimSpace(q.Get("status")),
		Limit:    limit,
		Offset:   offset,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	views := make([]portalUsageView, 0, len(records))
	for _, rec := range records {
		views = append(views, portalUsageFromRecord(rec))
	}
	resp := map[string]any{
		"days":    days,
		"total":   total,
		"limit":   limit,
		"offset":  offset,
		"summary": summary,
		"data":    views,
	}
	if fromRaw != "" {
		resp["from"] = fromRaw
	}
	if toRaw != "" {
		resp["to"] = toRaw
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

func portalUsageFromRecord(rec domain.UsageRecord) portalUsageView {
	return portalUsageView{
		Currency: rec.AccountingCurrency, ChargeExact: rec.ChargeExact,
		RequestID:         rec.RequestID,
		APIKeyID:          rec.APIKeyID,
		ModelID:           rec.ModelID,
		Protocol:          rec.Protocol,
		Endpoint:          rec.Endpoint,
		IsStream:          rec.IsStream,
		InputTokens:       rec.InputTokens,
		OutputTokens:      rec.OutputTokens,
		CachedInputTokens: rec.CachedInputTokens,
		CacheWriteTokens:  rec.CacheWriteTokens,
		ReasoningTokens:   rec.ReasoningTokens,
		ChargeMicro:       rec.ChargeMicro,
		FundingSource:     rec.FundingSource,
		WalletDebitMicro:  rec.WalletDebitMicro,
		DebtMicro:         rec.DebtMicro,
		AllowanceMicro:    rec.AllowanceMicro,
		TTFTMs:            rec.TTFTMs,
		DurationMs:        rec.DurationMs,
		StatusCode:        rec.StatusCode,
		ErrorCode:         rec.ErrorCode,
		CreatedAt:         rec.CreatedAt,
	}
}

func (s *Server) handlePortalListSubscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := sessionUser(ctx).ID
	if r.URL.Query().Get("summary") == "active" {
		activeList, err := s.subscription.ActiveSummaries(ctx, userID)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		commerce, err := s.fullStore.CommerceSettings(ctx)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		summaries := make([]map[string]any, 0, len(activeList))
		for _, active := range activeList {
			summaries = append(summaries, map[string]any{
				"subscription": map[string]any{"expires_at": active.Subscription.ExpiresAt},
				"plan": map[string]any{
					"id":         active.Plan.ID,
					"name":       active.Plan.Name,
					"quota_unit": active.Plan.NormalizedQuotaUnit(),
				},
				"window_total": active.WindowTotal,
				"window_5h":    active.Window5h,
				"window_7d":    active.Window7d,
			})
		}
		var primary map[string]any
		if len(summaries) > 0 {
			primary = summaries[0]
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"active_subscription":  primary,
			"active_subscriptions": summaries,
			"base_currency":        commerce.BaseCurrency,
		})
		return
	}
	items, err := s.fullStore.ListUserSubscriptions(ctx, userID, time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) allowAuthAction(w http.ResponseWriter, r *http.Request) bool {
	if s.authActionLimiter == nil {
		return true
	}
	allowed, retryAfter := s.authActionLimiter.Allow(s.clientIP(r))
	if allowed {
		return true
	}
	writeAuthRateLimit(w, retryAfter)
	return false
}

func (s *Server) portalActor(r *http.Request) domain.Actor {
	return domain.Actor{UserID: sessionUser(r.Context()).ID, IP: requestClientIP(r)}
}

func (s *Server) handlePortalChangePassword(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 8192); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid password payload", "")
		return
	}
	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		writeProtocolError(w, "", http.StatusUnauthorized, "unauthorized", "session required", "")
		return
	}
	revoked, err := s.auth.ChangePassword(r.Context(), sessionUser(r.Context()).ID,
		body.CurrentPassword, body.NewPassword, auth.HashSecret(cookie.Value))
	if err != nil {
		if errors.Is(err, domain.ErrUnauthorized) {
			writeProtocolError(w, "", http.StatusUnauthorized, "invalid_credentials", "current password is incorrect", "")
			return
		}
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked_sessions": revoked})
}

func (s *Server) handlePortalTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	brandCfg := s.resolveBrandForRequest(r)
	secret, uri, err := s.auth.SetupTOTP(r.Context(), s.portalActor(r), sessionUser(r.Context()), brandCfg.BrandName)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"secret": secret, "otpauth_uri": uri})
}

func (s *Server) handlePortalTOTPEnable(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	code, ok := decodeTOTPCode(w, r)
	if !ok {
		return
	}
	actor := s.portalActor(r)
	if err := s.auth.EnableTOTP(r.Context(), actor, actor.UserID, code); err != nil {
		s.writeTOTPActionError(w, r, actor, "portal_enable", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": true})
}

func (s *Server) handlePortalTOTPDisable(w http.ResponseWriter, r *http.Request) {
	if !s.allowAuthAction(w, r) {
		return
	}
	code, ok := decodeTOTPCode(w, r)
	if !ok {
		return
	}
	actor := s.portalActor(r)
	if err := s.auth.DisableTOTP(r.Context(), actor, actor.UserID, code); err != nil {
		s.writeTOTPActionError(w, r, actor, "portal_disable", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totp_enabled": false})
}

func decodeTOTPCode(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Code string `json:"code"`
	}
	if err := decodeStrictJSONBody(w, r, &body, 4096); err != nil || strings.TrimSpace(body.Code) == "" {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "6-digit code is required", "")
		return "", false
	}
	return body.Code, true
}

func (s *Server) registerM5Routes() {
	s.mux.HandleFunc("GET /api/v1/public/console-config", s.handlePublicConsoleConfig)
	s.mux.HandleFunc("GET /api/v1/public/announcements", s.handlePublicAnnouncements)
	s.mux.HandleFunc("GET /api/v1/public/status", s.handlePublicStatus)
	s.mux.HandleFunc("GET /api/v1/public/status/v1", s.handleStatusTimeline)
	s.mux.HandleFunc("POST /api/v1/auth/register", s.handleRegister)

	s.mux.HandleFunc("GET /api/v1/portal/models", s.requirePortalModule("models", s.handlePortalModels))
	s.mux.HandleFunc("GET /api/v1/portal/tasks", s.requirePortalModule("tasks", s.handlePortalListTasks))
	s.mux.HandleFunc("GET /api/v1/portal/tasks/{id}", s.requirePortalModule("tasks", s.handlePortalGetTask))
	s.mux.HandleFunc("POST /api/v1/portal/tasks/{id}/cancel", s.requirePortalModule("tasks", s.handlePortalCancelTask))
	s.mux.HandleFunc("GET /api/v1/portal/subscriptions", s.requirePortalModule("billing", s.handlePortalListSubscriptions))
	s.mux.HandleFunc("PUT /api/v1/portal/auth/password", s.requirePortal(s.handlePortalChangePassword))
	s.mux.HandleFunc("POST /api/v1/portal/auth/totp/setup", s.requirePortal(s.handlePortalTOTPSetup))
	s.mux.HandleFunc("POST /api/v1/portal/auth/totp/enable", s.requirePortal(s.handlePortalTOTPEnable))
	s.mux.HandleFunc("POST /api/v1/portal/auth/totp/disable", s.requirePortal(s.handlePortalTOTPDisable))
	s.registerM6OpsRoutes()
}
