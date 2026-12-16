package pricingsync

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	// Standard New API ratio 1.0 corresponds to $2.00 per 1M input tokens.
	DefaultUSDBaseUnitMicro int64 = 2_000_000
	DefaultDiscountPPM      int64 = 1_000_000
	MaxJumpFactor           int64 = 5
	MaxDivergencePct        int64 = 5
)

// SyncConfig defines explicit contract terms and drift metadata persisted in providers.pricing_sync_json.
type SyncConfig struct {
	Format         string          `json:"format,omitempty"`
	PricingURL     string          `json:"pricing_url,omitempty"`
	RatioConfigURL string          `json:"ratio_config_url,omitempty"`
	Currency       domain.Currency `json:"currency,omitempty"`
	Group          string          `json:"group,omitempty"`
	BaseUnitMicro  int64           `json:"base_unit_micro,omitempty"`
	DiscountPPM    int64           `json:"discount_ppm,omitempty"`
	FixedRatePPM   int64           `json:"fixed_rate_ppm,omitempty"`
	LockedRoutes   []string        `json:"locked_routes,omitempty"`
	LastPreviewAt  *time.Time      `json:"last_preview_at,omitempty"`
	LastAppliedAt  *time.Time      `json:"last_applied_at,omitempty"`
	LastDriftCount int             `json:"last_drift_count,omitempty"`
}

// ValidateContract checks that explicit procurement contract parameters are present before converting ratios.
func (c *SyncConfig) ValidateContract() error {
	if c.Format == "" {
		c.Format = "newapi"
	}
	if c.Format != "newapi" {
		return fmt.Errorf("%w: unsupported pricing sync format %q", domain.ErrInvalidConfig, c.Format)
	}
	if !c.Currency.Valid() {
		return fmt.Errorf("%w: explicit contract currency (USD or CNY) is required", domain.ErrInvalidConfig)
	}
	if c.BaseUnitMicro == 0 {
		if c.Currency == domain.USD {
			c.BaseUnitMicro = DefaultUSDBaseUnitMicro
		} else {
			return fmt.Errorf("%w: base_unit_micro is required for CNY contract conversion", domain.ErrInvalidConfig)
		}
	}
	if c.BaseUnitMicro <= 0 {
		return fmt.Errorf("%w: base_unit_micro must be positive", domain.ErrInvalidConfig)
	}
	if c.DiscountPPM == 0 {
		c.DiscountPPM = DefaultDiscountPPM
	}
	if c.DiscountPPM <= 0 || c.DiscountPPM > 10_000_000 {
		return fmt.Errorf("%w: discount_ppm out of range", domain.ErrInvalidConfig)
	}
	if c.FixedRatePPM != 0 && (c.FixedRatePPM < domain.FXMinPPM || c.FixedRatePPM > domain.FXMaxPPM) {
		return fmt.Errorf("%w: fixed_rate_ppm out of FX bounds", domain.ErrInvalidConfig)
	}
	if strings.TrimSpace(c.Group) == "" {
		c.Group = "default"
	}
	return nil
}

// UpstreamModelPrice is a clean-room normalized pricing entry parsed from public New API JSON.
type UpstreamModelPrice struct {
	ModelName          string
	QuotaType          int
	ModelRatio         *big.Rat
	ModelPrice         *big.Rat
	CompletionRatio    *big.Rat
	CacheReadRatio     *big.Rat
	CacheWriteRatio    *big.Rat
	UnsupportedReason  string
	MissingMultiplier  bool
	NonPositivePricing bool
	RatioDiverged      bool
}

// RatioConfig holds optional dual-multiplier reference maps from /api/ratio_config.
type RatioConfig struct {
	ModelRatio      map[string]*big.Rat
	CompletionRatio map[string]*big.Rat
}

// PricingSnapshot holds parsed /api/pricing data and group multipliers.
type PricingSnapshot struct {
	Models     map[string]UpstreamModelPrice
	GroupRatio map[string]*big.Rat
}

func parseStrictPositiveRat(raw json.RawMessage) (*big.Rat, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false, nil
	}
	// Reject string expressions so remote formulas are never evaluated.
	if trimmed[0] == '"' {
		return nil, true, errors.New("expression strings are not supported")
	}
	s := string(trimmed)
	if len(s) > 32 || strings.ContainsAny(s, "eE") {
		return nil, true, errors.New("unsupported numeric syntax")
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return nil, true, errors.New("invalid decimal number")
	}
	return r, true, nil
}

// ParseRatioConfig parses public /api/ratio_config JSON without executing expressions.
func ParseRatioConfig(raw []byte) (RatioConfig, error) {
	var envelope struct {
		ModelRatio      map[string]json.RawMessage `json:"model_ratio"`
		CompletionRatio map[string]json.RawMessage `json:"completion_ratio"`
		Data            *struct {
			ModelRatio      map[string]json.RawMessage `json:"model_ratio"`
			CompletionRatio map[string]json.RawMessage `json:"completion_ratio"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return RatioConfig{}, fmt.Errorf("decode ratio_config: %w", err)
	}
	mrRaw := envelope.ModelRatio
	crRaw := envelope.CompletionRatio
	if envelope.Data != nil {
		if len(mrRaw) == 0 {
			mrRaw = envelope.Data.ModelRatio
		}
		if len(crRaw) == 0 {
			crRaw = envelope.Data.CompletionRatio
		}
	}
	cfg := RatioConfig{
		ModelRatio:      make(map[string]*big.Rat, len(mrRaw)),
		CompletionRatio: make(map[string]*big.Rat, len(crRaw)),
	}
	for k, v := range mrRaw {
		r, present, err := parseStrictPositiveRat(v)
		if err == nil && present && r.Sign() > 0 {
			cfg.ModelRatio[k] = r
		}
	}
	for k, v := range crRaw {
		r, present, err := parseStrictPositiveRat(v)
		if err == nil && present && r.Sign() > 0 {
			cfg.CompletionRatio[k] = r
		}
	}
	return cfg, nil
}

// ParseNewAPIPricing parses public /api/pricing JSON and cross-checks optional /api/ratio_config.
func ParseNewAPIPricing(raw []byte, ratios *RatioConfig) (PricingSnapshot, error) {
	var envelope struct {
		Success    *bool                      `json:"success"`
		Data       []json.RawMessage          `json:"data"`
		GroupRatio map[string]json.RawMessage `json:"group_ratio"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return PricingSnapshot{}, fmt.Errorf("decode pricing feed: %w", err)
	}
	if envelope.Success != nil && !*envelope.Success {
		return PricingSnapshot{}, errors.New("upstream pricing feed returned success=false")
	}

	snap := PricingSnapshot{
		Models:     make(map[string]UpstreamModelPrice, len(envelope.Data)),
		GroupRatio: make(map[string]*big.Rat, len(envelope.GroupRatio)),
	}
	for k, v := range envelope.GroupRatio {
		r, present, err := parseStrictPositiveRat(v)
		if err == nil && present && r.Sign() > 0 {
			snap.GroupRatio[k] = r
		}
	}

	for _, entryRaw := range envelope.Data {
		var row struct {
			ModelName          string          `json:"model_name"`
			QuotaType          json.RawMessage `json:"quota_type"`
			ModelRatio         json.RawMessage `json:"model_ratio"`
			ModelPrice         json.RawMessage `json:"model_price"`
			CompletionRatio    json.RawMessage `json:"completion_ratio"`
			CacheRatio         json.RawMessage `json:"cache_ratio"`
			CacheCreationRatio json.RawMessage `json:"cache_creation_ratio"`
		}
		if err := json.Unmarshal(entryRaw, &row); err != nil {
			continue
		}
		name := strings.TrimSpace(row.ModelName)
		if name == "" {
			continue
		}
		item := UpstreamModelPrice{ModelName: name}

		qtRat, qtPresent, qtErr := parseStrictPositiveRat(row.QuotaType)
		if qtErr != nil || !qtPresent || !qtRat.IsInt() {
			item.UnsupportedReason = "invalid quota_type"
			snap.Models[name] = item
			continue
		}
		qt := int(qtRat.Num().Int64())
		item.QuotaType = qt
		if qt != 0 && qt != 1 {
			item.UnsupportedReason = fmt.Sprintf("unsupported quota_type %d", qt)
			snap.Models[name] = item
			continue
		}

		mr, mrPresent, mrErr := parseStrictPositiveRat(row.ModelRatio)
		mp, mpPresent, mpErr := parseStrictPositiveRat(row.ModelPrice)
		cr, crPresent, crErr := parseStrictPositiveRat(row.CompletionRatio)
		cacheR, _, cacheErr := parseStrictPositiveRat(row.CacheRatio)
		cacheW, _, cacheWErr := parseStrictPositiveRat(row.CacheCreationRatio)

		if mrErr != nil || mpErr != nil || crErr != nil || cacheErr != nil || cacheWErr != nil {
			item.UnsupportedReason = "non-numeric or expression pricing field"
			snap.Models[name] = item
			continue
		}

		if qt == 1 {
			if !mpPresent || mp.Sign() <= 0 {
				item.NonPositivePricing = true
			}
			item.ModelPrice = mp
			snap.Models[name] = item
			continue
		}

		// Token-billed entry (quota_type == 0).
		if !mrPresent || mr.Sign() <= 0 {
			item.NonPositivePricing = true
		}
		item.ModelRatio = mr
		if crPresent && cr.Sign() > 0 {
			item.CompletionRatio = cr
		} else if ratios != nil {
			if refCR, ok := ratios.CompletionRatio[name]; ok {
				item.CompletionRatio = refCR
			}
		}
		if item.CompletionRatio == nil || item.CompletionRatio.Sign() <= 0 {
			if crPresent && cr != nil && cr.Sign() <= 0 {
				item.NonPositivePricing = true
			} else {
				item.MissingMultiplier = true
			}
		}

		// Cross-check dual multipliers when /api/ratio_config also provides the model.
		if ratios != nil {
			if refMR, ok := ratios.ModelRatio[name]; ok && item.ModelRatio != nil && item.ModelRatio.Sign() > 0 {
				if ratsDivergeOverPct(item.ModelRatio, refMR, MaxDivergencePct) {
					item.RatioDiverged = true
				}
			}
			if refCR, ok := ratios.CompletionRatio[name]; ok && crPresent && cr != nil && cr.Sign() > 0 {
				if ratsDivergeOverPct(cr, refCR, MaxDivergencePct) {
					item.RatioDiverged = true
				}
			}
		}

		if cacheR != nil && cacheR.Sign() >= 0 {
			item.CacheReadRatio = cacheR
		}
		if cacheW != nil && cacheW.Sign() >= 0 {
			item.CacheWriteRatio = cacheW
		}
		snap.Models[name] = item
	}
	return snap, nil
}

// ratsDivergeOverPct returns true when |a - b| / max(a, b) > pct/100 using exact rational arithmetic.
func ratsDivergeOverPct(a, b *big.Rat, pct int64) bool {
	if a == nil || b == nil || a.Sign() <= 0 || b.Sign() <= 0 {
		return true
	}
	diff := new(big.Rat).Sub(a, b)
	diff.Abs(diff)
	hi := a
	if b.Cmp(a) > 0 {
		hi = b
	}
	lhs := new(big.Rat).Mul(diff, big.NewRat(100, 1))
	rhs := new(big.Rat).Mul(hi, big.NewRat(pct, 1))
	return lhs.Cmp(rhs) > 0
}

func ceilRatInt64(r *big.Rat) (int64, error) {
	if r == nil || r.Sign() < 0 {
		return 0, errors.New("negative rational value")
	}
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(r.Num(), r.Denom(), rem)
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, errors.New("converted price exceeds int64")
	}
	return q.Int64(), nil
}
