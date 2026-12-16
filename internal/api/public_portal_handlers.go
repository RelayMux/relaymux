package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

type publicModelView struct {
	ID                   string             `json:"id"`
	DisplayName          string             `json:"display_name"`
	Modality             domain.Modality    `json:"modality"`
	AccessMode           domain.AccessMode  `json:"access_mode"`
	BillingMode          domain.BillingMode `json:"billing_mode"`
	InputMicroPer1M      int64              `json:"input_micro_per_1m"`
	OutputMicroPer1M     int64              `json:"output_micro_per_1m"`
	CacheReadMicroPer1M  int64              `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M int64              `json:"cache_write_micro_per_1m"`
	FixedMicro           int64              `json:"fixed_micro"`
	RetailSpecJSON       string             `json:"retail_spec_json"`
}

type portalUsageView struct {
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
	out := make([]publicModelView, 0, len(models))
	for _, m := range models {
		if !m.VisibleInStorefront {
			continue
		}
		out = append(out, publicModelView{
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
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": cfg.BaseCurrency,
		"data":          out,
	})
}

func (s *Server) handlePublicPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := s.subscription.ListPublicPlans(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	cfg, _ := s.fullStore.CommerceSettings(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"currency": cfg.BaseCurrency,
		"data":     plans,
	})
}

func (s *Server) handlePortalOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := sessionUser(ctx)

	bal, err := s.ledger.BalanceSummary(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	cfg, _ := s.fullStore.CommerceSettings(ctx)
	activeSub, err := s.subscription.ActiveSummary(ctx, u.ID)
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

	var subPayload any
	if activeSub != nil {
		subPayload = map[string]any{
			"subscription": map[string]any{
				"id":            activeSub.Subscription.ID,
				"plan_id":       activeSub.Subscription.PlanID,
				"plan_revision": activeSub.Subscription.PlanRevision,
				"status":        activeSub.Subscription.Status,
				"starts_at":     activeSub.Subscription.StartsAt,
				"expires_at":    activeSub.Subscription.ExpiresAt,
				"wallet_opt_in": activeSub.Subscription.WalletOptIn,
			},
			"plan":      activeSub.Plan,
			"window_5h": activeSub.Window5h,
			"window_7d": activeSub.Window7d,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user": map[string]any{
			"id":           u.ID,
			"email":        u.Email,
			"role":         u.Role,
			"totp_enabled": u.TOTPEnabled,
		},
		"base_currency":         cfg.BaseCurrency,
		"balance_micro":         bal.BalanceMicro,
		"held_micro":            bal.HeldMicro,
		"debt_micro":            bal.DebtMicro,
		"today_spend_micro":     todaySpend,
		"seven_day_spend_micro": sevenDaySpend,
		"daily_usage":           daily,
		"active_subscription":   subPayload,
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

func (s *Server) handlePortalCreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name           string     `json:"name"`
		AllowedModels  []string   `json:"allowed_models"`
		RPMLimit       *int       `json:"rpm_limit"`
		MaxConcurrency *int       `json:"max_concurrency"`
		BudgetMicro    *int64     `json:"budget_micro"`
		ExpiresAt      *time.Time `json:"expires_at"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key payload", "")
		return
	}
	rec, secret, err := s.auth.CreateAPIKeyWithOptions(r.Context(), auth.CreateAPIKeyInput{
		UserID:         sessionUser(r.Context()).ID,
		Name:           body.Name,
		AllowedModels:  body.AllowedModels,
		RPMLimit:       body.RPMLimit,
		MaxConcurrency: body.MaxConcurrency,
		BudgetMicro:    body.BudgetMicro,
		ExpiresAt:      body.ExpiresAt,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"key": rec, "secret": secret})
}

func (s *Server) handlePortalUpdateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name           string     `json:"name"`
		AllowedModels  []string   `json:"allowed_models"`
		RPMLimit       *int       `json:"rpm_limit"`
		MaxConcurrency *int       `json:"max_concurrency"`
		BudgetMicro    *int64     `json:"budget_micro"`
		ExpiresAt      *time.Time `json:"expires_at"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid key update payload", "")
		return
	}
	updated, err := s.fullStore.UpdateAPIKey(r.Context(), domain.APIKey{
		ID:             r.PathValue("id"),
		UserID:         sessionUser(r.Context()).ID,
		Name:           body.Name,
		AllowedModels:  body.AllowedModels,
		RPMLimit:       body.RPMLimit,
		MaxConcurrency: body.MaxConcurrency,
		BudgetMicro:    body.BudgetMicro,
		ExpiresAt:      body.ExpiresAt,
	})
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

func (s *Server) handlePortalUsage(w http.ResponseWriter, r *http.Request) {
	days := 30
	if r.URL.Query().Has("days") {
		n, err := strconv.Atoi(r.URL.Query().Get("days"))
		if err != nil || n < 1 || n > 365 {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "days must be between 1 and 365", "")
			return
		}
		days = n
	}
	since := time.Now().UTC().AddDate(0, 0, -days)
	records, err := s.fullStore.ListUsageRecordsSince(r.Context(), sessionUser(r.Context()).ID, since, 200)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	views := make([]portalUsageView, 0, len(records))
	for _, rec := range records {
		views = append(views, portalUsageView{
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
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "data": views})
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
