package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

type publicModelView struct {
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
	Capabilities         map[string]any          `json:"capabilities,omitempty"`
	SitePricing          *catalogPricing         `json:"site_pricing,omitempty"`
	OfficialReference    *officialPriceReference `json:"official_reference,omitempty"`
}

type portalUsageView struct {
	Currency          domain.Currency     `json:"currency,omitempty"`
	ChargeExact       string              `json:"charge_micro_exact"`
	RequestID         string              `json:"request_id"`
	APIKeyID          string              `json:"api_key_id"`
	ModelID           string              `json:"model_id"`
	Protocol          domain.ProtocolType `json:"protocol"`
	Endpoint          string              `json:"endpoint"`
	IsStream          bool                `json:"is_stream"`
	InputTokens       int64               `json:"input_tokens"`
	OutputTokens      int64               `json:"output_tokens"`
	CachedInputTokens int64               `json:"cached_input_tokens"`
	CacheWriteTokens  int64               `json:"cache_write_tokens"`
	ReasoningTokens   int64               `json:"reasoning_tokens"`
	ChargeMicro       int64               `json:"charge_micro"`
	FundingSource     string              `json:"funding_source"`
	WalletDebitMicro  int64               `json:"wallet_debit_micro"`
	DebtMicro         int64               `json:"debt_micro"`
	AllowanceMicro    int64               `json:"allowance_micro"`
	TTFTMs            int                 `json:"ttft_ms"`
	DurationMs        int                 `json:"duration_ms"`
	StatusCode        int                 `json:"status_code"`
	ErrorCode         string              `json:"error_code"`
	CreatedAt         time.Time           `json:"created_at"`
}

type portalDailyUsage struct {
	Date            string `json:"date"`
	LLMMicro        int64  `json:"llm_micro"`
	MultimodalMicro int64  `json:"multimodal_micro"`
}

func (s *Server) handlePublicModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.fullStore.ListModels(r.Context(), true)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	cfg, _ := s.fullStore.CommerceSettings(r.Context())
	official, err := s.catalogOfficialPrices(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	out := make([]publicModelView, 0, len(models))
	for _, m := range models {
		if !m.VisibleInStorefront {
			continue
		}
		m, err = s.publicRetail(r.Context(), m, cfg.BaseCurrency)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		retail := catalogRetailItems(m)
		out = append(out, publicModelView{
			SitePricing:          catalogPriceView(retail, cfg.BaseCurrency),
			OfficialReference:    official(m, retail),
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
			Capabilities:         domain.PublicModelCapabilities(m.CapabilitiesJSON),
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": cfg.BaseCurrency,
		"data":          out,
	})
}

func (s *Server) handlePublicPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.storefrontPlans(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, plans)
}

func (s *Server) handlePortalOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)

	bal, err := s.ledger.BalanceSummary(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	epoch, err := s.fullStore.LedgerCurrency(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	activeSubs, err := s.subscription.ActiveSummaries(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	scheduledSubs, err := s.subscription.ScheduledSummaries(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	now := time.Now().UTC()
	since7d := now.AddDate(0, 0, -6).Truncate(24 * time.Hour)
	records, err := s.fullStore.ListUsageRecordsSince(ctx, u.ID, since7d, 200)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	models, _ := s.fullStore.ListModels(ctx, false)
	modalityByModel := make(map[string]domain.Modality, len(models))
	for _, m := range models {
		modalityByModel[m.ID] = m.Modality
	}

	dailyIdx := make(map[string]int, 7)
	daily := make([]portalDailyUsage, 0, 7)
	for i := 0; i < 7; i++ {
		d := since7d.AddDate(0, 0, i).Format(time.DateOnly)
		dailyIdx[d] = len(daily)
		daily = append(daily, portalDailyUsage{Date: d})
	}

	todayKey := now.Format(time.DateOnly)
	var todaySpend, sevenDaySpend int64
	for _, rec := range records {
		if rec.LedgerGeneration != epoch.Generation {
			continue
		}
		spend := rec.ChargeMicro
		sevenDaySpend += spend
		dayKey := rec.CreatedAt.UTC().Format(time.DateOnly)
		if dayKey == todayKey {
			todaySpend += spend
		}
		if idx, ok := dailyIdx[dayKey]; ok {
			if modalityByModel[rec.ModelID] == domain.ModalityLLM || modalityByModel[rec.ModelID] == "" {
				daily[idx].LLMMicro += spend
			} else {
				daily[idx].MultimodalMicro += spend
			}
		}
	}

	activePayloads := make([]entitlementSummaryView, 0, len(activeSubs))
	for _, item := range activeSubs {
		activePayloads = append(activePayloads, toEntitlementSummaryView(item))
	}
	scheduledPayloads := make([]scheduledEntitlementView, 0, len(scheduledSubs))
	for _, item := range scheduledSubs {
		scheduledPayloads = append(scheduledPayloads, toScheduledEntitlementView(item))
	}
	var subPayload any
	if len(activePayloads) > 0 {
		subPayload = activePayloads[0]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":           u.ID,
			"email":        u.Email,
			"role":         u.Role,
			"totp_enabled": u.TOTPEnabled,
		},
		"base_currency":           epoch.Currency,
		"generation":              fmt.Sprint(epoch.Generation),
		"balance_micro_exact":     fmt.Sprint(bal.BalanceMicro),
		"balance_micro":           bal.BalanceMicro,
		"held_micro":              bal.HeldMicro,
		"debt_micro":              bal.DebtMicro,
		"today_spend_micro":       todaySpend,
		"seven_day_spend_micro":   sevenDaySpend,
		"daily_usage":             daily,
		"active_subscription":     subPayload,
		"active_subscriptions":    activePayloads,
		"scheduled_subscriptions": scheduledPayloads,
	})
}

func (s *Server) handlePortalListKeys(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListAPIKeys(r.Context(), sessionUser(r.Context()).ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

type apiKeyFields struct {
	Name           string     `json:"name"`
	AllowedModels  []string   `json:"allowed_models"`
	AllowedIPs     *[]string  `json:"allowed_ips"`
	RPMLimit       *int       `json:"rpm_limit"`
	MaxConcurrency *int       `json:"max_concurrency"`
	BudgetMicro    *int64     `json:"budget_micro"`
	ExpiresAt      *time.Time `json:"expires_at"`
}

func (f apiKeyFields) key(id, userID string) domain.APIKey {
	key := domain.APIKey{
		ID: id, UserID: userID, Name: f.Name, AllowedModels: f.AllowedModels,
		RPMLimit: f.RPMLimit, MaxConcurrency: f.MaxConcurrency, BudgetMicro: f.BudgetMicro, ExpiresAt: f.ExpiresAt,
	}
	if f.AllowedIPs != nil {
		key.AllowedIPs = *f.AllowedIPs
	}
	return key
}

func (s *Server) createKey(ctx context.Context, userID string, fields apiKeyFields) (domain.APIKey, string, error) {
	k := fields.key("", userID)
	return s.auth.CreateAPIKeyWithOptions(ctx, auth.CreateAPIKeyInput{
		UserID: k.UserID, Name: k.Name, AllowedModels: k.AllowedModels, AllowedIPs: k.AllowedIPs,
		RPMLimit: k.RPMLimit, MaxConcurrency: k.MaxConcurrency, BudgetMicro: k.BudgetMicro, ExpiresAt: k.ExpiresAt,
	})
}

func (s *Server) handlePortalCreateKey(w http.ResponseWriter, r *http.Request) {
	var body apiKeyFields
	if err := decodeStrictJSONBody(w, r, &body, 16<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key payload", "")
		return
	}
	rec, secret, err := s.createKey(r.Context(), sessionUser(r.Context()).ID, body)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"key": rec, "secret": secret})
}

func (s *Server) handlePortalUpdateKey(w http.ResponseWriter, r *http.Request) {
	var body apiKeyFields
	if err := decodeStrictJSONBody(w, r, &body, 16<<10); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key update payload", "")
		return
	}
	updated, err := s.fullStore.UpdateAPIKey(r.Context(), body.key(r.PathValue("id"), sessionUser(r.Context()).ID))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePortalDeleteKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.fullStore.GetAPIKeyByID(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if key.UserID != sessionUser(r.Context()).ID {
		writeDomainError(w, "", domain.ErrNotFound, "")
		return
	}
	if err := s.fullStore.RevokeAPIKey(r.Context(), key.ID); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListBrands(w http.ResponseWriter, r *http.Request) {
	items, err := s.fullStore.ListBrands(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminUpsertBrand(w http.ResponseWriter, r *http.Request) {
	var b domain.BrandConfig
	if err := decodeJSONBody(r, &b); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid brand payload", "")
		return
	}
	if strings.TrimSpace(b.Host) == "" {
		b.Host = domain.DefaultBrandHost
	}
	saved, err := s.fullStore.UpsertBrand(r.Context(), b)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
