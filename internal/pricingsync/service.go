package pricingsync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

const maxPricingFeedBytes = 8 << 20 // 8 MiB

// RouteDiff describes the evaluated pricing drift for one provider route.
type RouteDiff struct {
	RouteID           string `json:"route_id"`
	ModelID           string `json:"model_id"`
	UpstreamModel     string `json:"upstream_model"`
	CostRevision      int64  `json:"cost_revision"`
	Status            string `json:"status"`
	Reason            string `json:"reason,omitempty"`
	CurrentCostSpec   string `json:"current_cost_spec"`
	ProposedCostSpec  string `json:"proposed_cost_spec,omitempty"`
	CurrentInput      int64  `json:"current_input_micro,omitempty"`
	ProposedInput     int64  `json:"proposed_input_micro,omitempty"`
	CurrentOutput     int64  `json:"current_output_micro,omitempty"`
	ProposedOutput    int64  `json:"proposed_output_micro,omitempty"`
	CurrentCallMicro  int64  `json:"current_call_micro,omitempty"`
	ProposedCallMicro int64  `json:"proposed_call_micro,omitempty"`
}

// PreviewResult is returned by POST /api/v1/admin/providers/{id}/pricing-sync/preview.
type PreviewResult struct {
	ProviderID   string      `json:"provider_id"`
	ProviderName string      `json:"provider_name"`
	PricingURL   string      `json:"pricing_url"`
	Config       SyncConfig  `json:"config"`
	FetchedAt    time.Time   `json:"fetched_at"`
	ReadyCount   int         `json:"ready_count"`
	BlockedCount int         `json:"blocked_count"`
	Routes       []RouteDiff `json:"routes"`
}

// Service performs egress-guarded upstream pricing fetch, parsing, and diff guards (L2).
type Service struct {
	store  *store.Store
	egress *egress.Pool
}

// NewService constructs a pricing sync service backed by Store and isolated Egress pool.
func NewService(st *store.Store, pool *egress.Pool) *Service {
	return &Service{store: st, egress: pool}
}

// Preview fetches upstream pricing via the provider's egress configuration and computes safe route diffs.
func (s *Service) Preview(ctx context.Context, providerID string, override *SyncConfig) (PreviewResult, error) {
	prov, err := s.store.GetProvider(ctx, providerID, true)
	if err != nil {
		return PreviewResult{}, err
	}
	cfg := mergeSyncConfig(prov.PricingSyncJSON, override)
	if err := cfg.ValidateContract(); err != nil {
		return PreviewResult{}, err
	}

	pricingURL := strings.TrimSpace(cfg.PricingURL)
	if pricingURL == "" {
		derived, err := deriveOriginPath(prov.BaseURL, "/api/pricing")
		if err != nil {
			return PreviewResult{}, err
		}
		pricingURL = derived
	}
	cfg.PricingURL = pricingURL

	var proxyRec *domain.EgressProxy
	if prov.ProxyID != nil && strings.TrimSpace(*prov.ProxyID) != "" {
		rec, err := s.store.GetProxy(ctx, *prov.ProxyID, true)
		if err != nil {
			return PreviewResult{}, fmt.Errorf("%w: provider proxy unavailable: %v", domain.ErrEgressBlocked, err)
		}
		proxyRec = &rec
	}
	reqOpts := egress.RequestOptions{
		Mode:         prov.EgressMode,
		ProxyRecord:  proxyRec,
		ExtraSecrets: []string{prov.APIKey},
	}

	pricingBody, err := s.fetchFeed(ctx, pricingURL, prov.ExtraHeaders, reqOpts)
	if err != nil {
		return PreviewResult{}, err
	}

	var ratios *RatioConfig
	if rcURL := strings.TrimSpace(cfg.RatioConfigURL); rcURL != "" {
		rcBody, err := s.fetchFeed(ctx, rcURL, prov.ExtraHeaders, reqOpts)
		if err != nil {
			return PreviewResult{}, err
		}
		parsed, err := ParseRatioConfig(rcBody)
		if err != nil {
			return PreviewResult{}, fmt.Errorf("%w: %v", domain.ErrInvalidConfig, err)
		}
		ratios = &parsed
	}

	snap, err := ParseNewAPIPricing(pricingBody, ratios)
	if err != nil {
		return PreviewResult{}, fmt.Errorf("%w: %v", domain.ErrInvalidConfig, err)
	}

	groupFactor := big.NewRat(1, 1)
	if len(snap.GroupRatio) > 0 {
		gf, ok := snap.GroupRatio[cfg.Group]
		if !ok || gf == nil || gf.Sign() <= 0 {
			return PreviewResult{}, fmt.Errorf("%w: contract group %q missing from upstream group_ratio", domain.ErrInvalidConfig, cfg.Group)
		}
		groupFactor = gf
	}

	routes, err := s.store.ListRoutesForProvider(ctx, prov.ID)
	if err != nil {
		return PreviewResult{}, err
	}

	locked := make(map[string]bool, len(cfg.LockedRoutes))
	for _, id := range cfg.LockedRoutes {
		locked[strings.TrimSpace(id)] = true
	}

	now := time.Now().UTC()
	diffs := make([]RouteDiff, 0, len(routes))
	readyCount := 0
	blockedCount := 0
	for _, r := range routes {
		d := evaluateRouteDiff(r, cfg, snap, groupFactor, locked[r.ID])
		switch d.Status {
		case "ready":
			readyCount++
		case "blocked_jump", "blocked_divergence", "missing_multiplier", "unsupported_rule", "rejected_non_positive":
			blockedCount++
		}
		diffs = append(diffs, d)
	}

	cfg.LastPreviewAt = &now
	cfg.LastDriftCount = readyCount + blockedCount
	if rawCfg, err := json.Marshal(cfg); err == nil {
		_ = s.store.UpdateProviderPricingSync(ctx, prov.ID, string(rawCfg))
	}

	return PreviewResult{
		ProviderID:   prov.ID,
		ProviderName: prov.Name,
		PricingURL:   pricingURL,
		Config:       cfg,
		FetchedAt:    now,
		ReadyCount:   readyCount,
		BlockedCount: blockedCount,
		Routes:       diffs,
	}, nil
}

func (s *Service) fetchFeed(ctx context.Context, rawURL string, extraHeaders map[string]string, opts egress.RequestOptions) ([]byte, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid pricing url", domain.ErrInvalidConfig)
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range extraHeaders {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.egress.Do(req, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: pricing feed returned HTTP %d", domain.ErrUpstreamUnavailable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPricingFeedBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read pricing feed: %v", domain.ErrUpstreamUnavailable, err)
	}
	if len(body) > maxPricingFeedBytes {
		return nil, fmt.Errorf("%w: pricing feed exceeds size limit", domain.ErrInvalidConfig)
	}
	return body, nil
}

func deriveOriginPath(baseURL, suffix string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("%w: invalid provider base_url", domain.ErrInvalidConfig)
	}
	return u.Scheme + "://" + u.Host + suffix, nil
}

func mergeSyncConfig(existingJSON string, override *SyncConfig) SyncConfig {
	var cfg SyncConfig
	if strings.TrimSpace(existingJSON) != "" && existingJSON != "{}" {
		_ = json.Unmarshal([]byte(existingJSON), &cfg)
	}
	if override == nil {
		return cfg
	}
	if override.Format != "" {
		cfg.Format = override.Format
	}
	if override.PricingURL != "" {
		cfg.PricingURL = override.PricingURL
	}
	if override.RatioConfigURL != "" {
		cfg.RatioConfigURL = override.RatioConfigURL
	}
	if override.Currency != "" {
		cfg.Currency = override.Currency
	}
	if override.Group != "" {
		cfg.Group = override.Group
	}
	if override.BaseUnitMicro != 0 {
		cfg.BaseUnitMicro = override.BaseUnitMicro
	}
	if override.DiscountPPM != 0 {
		cfg.DiscountPPM = override.DiscountPPM
	}
	if override.FixedRatePPM != 0 {
		cfg.FixedRatePPM = override.FixedRatePPM
	}
	if override.LockedRoutes != nil {
		cfg.LockedRoutes = override.LockedRoutes
	}
	return cfg
}

type routeCostSummary struct {
	valid       bool
	monthly     bool
	inputMicro  int64
	outputMicro int64
	callMicro   int64
}

func inspectRouteCost(raw string) routeCostSummary {
	if strings.TrimSpace(raw) == "" || raw == "{}" {
		return routeCostSummary{}
	}
	var spec struct {
		Version      int   `json:"v"`
		MonthlyMicro int64 `json:"monthly_fee_micro"`
		Items        []struct {
			Meter string `json:"meter"`
			Tiers []struct {
				Price *int64 `json:"price_micro"`
			} `json:"tiers"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(raw), &spec); err != nil || spec.Version != 1 {
		return routeCostSummary{}
	}
	if spec.MonthlyMicro > 0 {
		return routeCostSummary{valid: true, monthly: true}
	}
	out := routeCostSummary{valid: len(spec.Items) > 0}
	for _, it := range spec.Items {
		if len(it.Tiers) == 0 || it.Tiers[0].Price == nil {
			continue
		}
		switch it.Meter {
		case "input_tokens":
			out.inputMicro = *it.Tiers[0].Price
		case "output_tokens":
			out.outputMicro = *it.Tiers[0].Price
		case "calls":
			out.callMicro = *it.Tiers[0].Price
		}
	}
	return out
}

func evaluateRouteDiff(r domain.ModelRoute, cfg SyncConfig, snap PricingSnapshot, groupFactor *big.Rat, isLocked bool) RouteDiff {
	cur := inspectRouteCost(r.CostSpecJSON)
	diff := RouteDiff{
		RouteID:          r.ID,
		ModelID:          r.ModelID,
		UpstreamModel:    r.UpstreamModel,
		CostRevision:     r.CostRevision,
		CurrentCostSpec:  r.CostSpecJSON,
		CurrentInput:     cur.inputMicro,
		CurrentOutput:    cur.outputMicro,
		CurrentCallMicro: cur.callMicro,
	}
	if isLocked {
		diff.Status = "skipped_locked"
		diff.Reason = "route is locked in pricing_sync_json"
		return diff
	}
	if cur.monthly {
		diff.Status = "skipped_monthly"
		diff.Reason = "monthly contract routes are not overwritten by metered sync"
		return diff
	}
	up, ok := snap.Models[r.UpstreamModel]
	if !ok {
		diff.Status = "not_found"
		diff.Reason = "upstream model not present in pricing feed"
		return diff
	}
	if up.UnsupportedReason != "" {
		diff.Status = "unsupported_rule"
		diff.Reason = up.UnsupportedReason
		return diff
	}
	if up.NonPositivePricing {
		diff.Status = "rejected_non_positive"
		diff.Reason = "imported upstream price or ratio must be strictly positive"
		return diff
	}
	if up.MissingMultiplier {
		diff.Status = "missing_multiplier"
		diff.Reason = "missing completion_ratio multiplier for token-billed model"
		return diff
	}
	if up.RatioDiverged {
		diff.Status = "blocked_divergence"
		diff.Reason = "dual-multiplier check exceeded 5% divergence between pricing feed and ratio_config"
		return diff
	}

	discount := big.NewRat(cfg.DiscountPPM, DefaultDiscountPPM)
	if up.QuotaType == 1 {
		callExact := new(big.Rat).Mul(up.ModelPrice, groupFactor)
		callExact.Mul(callExact, big.NewRat(domain.MicroScale, 1))
		callExact.Mul(callExact, discount)
		callMicro, err := ceilRatInt64(callExact)
		if err != nil || callMicro <= 0 {
			diff.Status = "rejected_non_positive"
			diff.Reason = "converted per-call cost is invalid"
			return diff
		}
		diff.ProposedCallMicro = callMicro
		if cur.callMicro > 0 && exceedsJump(cur.callMicro, callMicro) {
			diff.Status = "blocked_jump"
			diff.Reason = "per-call cost changed by >= 5x"
			return diff
		}
		proposed, err := buildPerCallCostSpec(cfg, callMicro)
		if err != nil {
			diff.Status = "unsupported_rule"
			diff.Reason = err.Error()
			return diff
		}
		diff.ProposedCostSpec = proposed
		if cur.valid && cur.callMicro == callMicro && normalizeJSON(r.CostSpecJSON) == normalizeJSON(proposed) {
			diff.Status = "unchanged"
		} else {
			diff.Status = "ready"
		}
		return diff
	}

	// Token-billed route conversion (quota_type == 0).
	inputExact := new(big.Rat).Mul(up.ModelRatio, groupFactor)
	inputExact.Mul(inputExact, big.NewRat(cfg.BaseUnitMicro, 1))
	inputExact.Mul(inputExact, discount)
	inputMicro, err := ceilRatInt64(inputExact)
	if err != nil || inputMicro <= 0 {
		diff.Status = "rejected_non_positive"
		diff.Reason = "converted input cost is invalid"
		return diff
	}
	outputExact := new(big.Rat).Mul(inputExact, up.CompletionRatio)
	outputMicro, err := ceilRatInt64(outputExact)
	if err != nil || outputMicro <= 0 {
		diff.Status = "rejected_non_positive"
		diff.Reason = "converted output cost is invalid"
		return diff
	}
	var cacheReadMicro, cacheWriteMicro int64
	if up.CacheReadRatio != nil && up.CacheReadRatio.Sign() > 0 {
		if v, err := ceilRatInt64(new(big.Rat).Mul(inputExact, up.CacheReadRatio)); err == nil {
			cacheReadMicro = v
		}
	}
	if up.CacheWriteRatio != nil && up.CacheWriteRatio.Sign() > 0 {
		if v, err := ceilRatInt64(new(big.Rat).Mul(inputExact, up.CacheWriteRatio)); err == nil {
			cacheWriteMicro = v
		}
	}
	diff.ProposedInput = inputMicro
	diff.ProposedOutput = outputMicro

	if cur.inputMicro > 0 && exceedsJump(cur.inputMicro, inputMicro) {
		diff.Status = "blocked_jump"
		diff.Reason = "input token cost changed by >= 5x"
		return diff
	}
	if cur.outputMicro > 0 && exceedsJump(cur.outputMicro, outputMicro) {
		diff.Status = "blocked_jump"
		diff.Reason = "output token cost changed by >= 5x"
		return diff
	}
	if cur.inputMicro > 0 && cur.outputMicro > 0 {
		oldRatio := big.NewRat(cur.outputMicro, cur.inputMicro)
		newRatio := big.NewRat(outputMicro, inputMicro)
		if ratsDivergeOverPct(oldRatio, newRatio, MaxDivergencePct) {
			diff.Status = "blocked_divergence"
			diff.Reason = "output/input multiplier diverged by > 5% from current route"
			return diff
		}
	}

	proposed, err := buildTokenCostSpec(cfg, inputMicro, outputMicro, cacheReadMicro, cacheWriteMicro)
	if err != nil {
		diff.Status = "unsupported_rule"
		diff.Reason = err.Error()
		return diff
	}
	diff.ProposedCostSpec = proposed
	if cur.valid && normalizeJSON(r.CostSpecJSON) == normalizeJSON(proposed) {
		diff.Status = "unchanged"
	} else {
		diff.Status = "ready"
	}
	return diff
}

func exceedsJump(oldVal, newVal int64) bool {
	if oldVal <= 0 || newVal <= 0 {
		return false
	}
	o := big.NewInt(oldVal)
	n := big.NewInt(newVal)
	five := big.NewInt(MaxJumpFactor)
	if new(big.Int).Mul(o, five).Cmp(n) <= 0 {
		return true
	}
	if new(big.Int).Mul(n, five).Cmp(o) <= 0 {
		return true
	}
	return false
}

type costSpecOut struct {
	Version      int             `json:"v"`
	Currency     domain.Currency `json:"currency"`
	FixedRatePPM int64           `json:"fixed_rate_ppm,omitempty"`
	Items        []costItemOut   `json:"items"`
}

type costItemOut struct {
	Meter string        `json:"meter"`
	Basis int64         `json:"basis"`
	Tiers []costTierOut `json:"tiers"`
}

type costTierOut struct {
	Price int64 `json:"price_micro"`
}

func buildPerCallCostSpec(cfg SyncConfig, callMicro int64) (string, error) {
	spec := costSpecOut{
		Version:      1,
		Currency:     cfg.Currency,
		FixedRatePPM: cfg.FixedRatePPM,
		Items: []costItemOut{
			{Meter: "calls", Basis: 1, Tiers: []costTierOut{{Price: callMicro}}},
		},
	}
	raw, err := json.Marshal(spec)
	return string(raw), err
}

func buildTokenCostSpec(cfg SyncConfig, in, out, cacheRead, cacheWrite int64) (string, error) {
	spec := costSpecOut{
		Version:      1,
		Currency:     cfg.Currency,
		FixedRatePPM: cfg.FixedRatePPM,
		Items: []costItemOut{
			{Meter: "input_tokens", Basis: domain.TokensPer1M, Tiers: []costTierOut{{Price: in}}},
			{Meter: "output_tokens", Basis: domain.TokensPer1M, Tiers: []costTierOut{{Price: out}}},
			{Meter: "cache_read_tokens", Basis: domain.TokensPer1M, Tiers: []costTierOut{{Price: cacheRead}}},
			{Meter: "cache_write_tokens", Basis: domain.TokensPer1M, Tiers: []costTierOut{{Price: cacheWrite}}},
		},
	}
	raw, err := json.Marshal(spec)
	return string(raw), err
}

func normalizeJSON(raw string) string {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return strings.TrimSpace(raw)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(raw)
	}
	return string(out)
}
