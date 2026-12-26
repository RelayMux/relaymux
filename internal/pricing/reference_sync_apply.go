package pricing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricingsync"
	"github.com/RelayMux/relaymux/internal/store"
)

// FollowedRetailPrices holds exact micro-unit per-1M token retail prices
// derived from a reference model and multiplier in the ledger's base currency.
type FollowedRetailPrices struct {
	InputMicroPer1M      int64
	OutputMicroPer1M     int64
	CacheReadMicroPer1M  int64
	CacheWriteMicroPer1M int64
}

// ReconcileMarginAlert records a route whose margin floor was breached after
// recalculating a follow_reference model's retail price.
type ReconcileMarginAlert struct {
	ModelID string `json:"model_id"`
	RouteID string `json:"route_id"`
	Reason  string `json:"reason"`
}

// ReconcileResult summarizes the outcome of ReconcileFollowedModels.
type ReconcileResult struct {
	UpdatedModels int                    `json:"updated_models"`
	SkippedFixed  int                    `json:"skipped_fixed"`
	Unchanged     int                    `json:"unchanged"`
	MissingRef    int                    `json:"missing_ref"`
	MarginAlerts  []ReconcileMarginAlert `json:"margin_alerts,omitempty"`
}

// ComputeFollowedRetailPrices computes exact int64 micro-unit per-1M token
// retail prices from ref * multiplierPPM / 1e6, converting across USD/CNY with
// math/big.Rat when needed and rounding up once per meter.
func ComputeFollowedRetailPrices(
	ref domain.UnifiedReferenceModel,
	multiplierPPM int64,
	baseCurrency domain.Currency,
	fx domain.FXQuote,
	at time.Time,
) (FollowedRetailPrices, error) {
	if multiplierPPM <= 0 {
		return FollowedRetailPrices{}, fmt.Errorf("%w: multiplier_ppm must be positive", domain.ErrInvalidConfig)
	}
	if !baseCurrency.Valid() {
		return FollowedRetailPrices{}, fmt.Errorf("%w: invalid base currency %q", domain.ErrInvalidConfig, baseCurrency)
	}
	srcCurrency := ref.Currency
	if srcCurrency == "" {
		srcCurrency = domain.USD
	}
	if !srcCurrency.Valid() {
		return FollowedRetailPrices{}, fmt.Errorf("%w: invalid reference currency %q", domain.ErrInvalidConfig, srcCurrency)
	}
	if srcCurrency != baseCurrency {
		if fx.RatePPM < domain.FXMinPPM || fx.RatePPM > domain.FXMaxPPM {
			return FollowedRetailPrices{}, fmt.Errorf("%w: valid USD/CNY FX quote required for %s ledger", domain.ErrInvalidConfig, baseCurrency)
		}
		if !at.IsZero() && !fx.QuotedAt.IsZero() && fx.Stale(at) {
			return FollowedRetailPrices{}, fmt.Errorf("%w: USD/CNY FX quote is stale for %s ledger", domain.ErrInvalidConfig, baseCurrency)
		}
	}

	var out FollowedRetailPrices
	var err error
	if out.InputMicroPer1M, err = scaleReferenceRate(ref.InputMicroPer1M, multiplierPPM, srcCurrency, baseCurrency, fx.RatePPM); err != nil {
		return FollowedRetailPrices{}, err
	}
	if out.OutputMicroPer1M, err = scaleReferenceRate(ref.OutputMicroPer1M, multiplierPPM, srcCurrency, baseCurrency, fx.RatePPM); err != nil {
		return FollowedRetailPrices{}, err
	}
	if out.CacheReadMicroPer1M, err = scaleReferenceRate(ref.CacheReadMicroPer1M, multiplierPPM, srcCurrency, baseCurrency, fx.RatePPM); err != nil {
		return FollowedRetailPrices{}, err
	}
	if out.CacheWriteMicroPer1M, err = scaleReferenceRate(ref.CacheWriteMicroPer1M, multiplierPPM, srcCurrency, baseCurrency, fx.RatePPM); err != nil {
		return FollowedRetailPrices{}, err
	}
	return out, nil
}

func scaleReferenceRate(micro, multiplierPPM int64, src, base domain.Currency, ratePPM int64) (int64, error) {
	if micro < 0 {
		return 0, fmt.Errorf("%w: reference price cannot be negative", domain.ErrInvalidConfig)
	}
	if micro == 0 {
		return 0, nil
	}
	r := new(big.Rat).SetInt64(micro)
	r.Mul(r, big.NewRat(multiplierPPM, domain.DefaultMultiplierPPM))
	if src != base {
		if src == domain.USD && base == domain.CNY {
			r.Mul(r, big.NewRat(ratePPM, domain.FXScale))
		} else {
			r.Mul(r, big.NewRat(domain.FXScale, ratePPM))
		}
	}
	rem := new(big.Int)
	q, _ := new(big.Int).QuoRem(r.Num(), r.Denom(), rem)
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: scaled reference price exceeds int64", domain.ErrInvalidConfig)
	}
	return q.Int64(), nil
}

type referenceSourceCatalogs struct {
	unified      []domain.UnifiedReferenceModel
	officialOnly []domain.UnifiedReferenceModel
	litellmOnly  []domain.UnifiedReferenceModel
	fallbackOnly []domain.UnifiedReferenceModel
}

func loadReferenceSourceCatalogs(ctx context.Context, st *store.Store) (referenceSourceCatalogs, error) {
	fallback := pricingsync.BuiltinFallbackSnapshot()
	offVer, offRows, err := loadActiveReferenceRows(ctx, st, domain.PriceSourceOpenAIStandard)
	if err != nil {
		return referenceSourceCatalogs{}, err
	}
	liteVer, liteRows, err := loadActiveReferenceRows(ctx, st, domain.PriceSourceLiteLLM)
	if err != nil {
		return referenceSourceCatalogs{}, err
	}
	cats := referenceSourceCatalogs{
		unified:      pricingsync.MergeUnifiedCatalog(offVer, offRows, liteVer, liteRows, fallback),
		fallbackOnly: fallback,
	}
	if offVer != "" {
		cats.officialOnly = pricingsync.MergeUnifiedCatalog(offVer, offRows, "", nil, nil)
	} else {
		cats.officialOnly = fallback
	}
	if liteVer != "" {
		cats.litellmOnly = pricingsync.MergeUnifiedCatalog("", nil, liteVer, liteRows, nil)
	} else {
		cats.litellmOnly = fallback
	}
	return cats, nil
}

func loadActiveReferenceRows(ctx context.Context, st *store.Store, sourceID string) (string, []domain.ReferencePrice, error) {
	state, err := st.ReferenceSource(ctx, sourceID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", nil, nil
		}
		return "", nil, err
	}
	if state.ActiveVersionID == "" {
		return "", nil, nil
	}
	ver, rows, err := st.ReferenceVersion(ctx, state.ActiveVersionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", nil, nil
		}
		return "", nil, err
	}
	return ver.ID, rows, nil
}

func (c referenceSourceCatalogs) resolve(binding domain.ModelReferencePricing) (domain.UnifiedReferenceModel, bool) {
	modelName := strings.TrimSpace(binding.ReferenceModel)
	if modelName == "" {
		return domain.UnifiedReferenceModel{}, false
	}
	src := strings.TrimSpace(binding.ReferenceSource)
	var list []domain.UnifiedReferenceModel
	switch src {
	case "", "auto":
		list = c.unified
	case domain.PriceSourceOpenAIStandard:
		list = c.officialOnly
	case domain.PriceSourceLiteLLM:
		list = c.litellmOnly
	case domain.PriceSourceBuiltinFallback:
		list = c.fallbackOnly
	default:
		list = c.unified
	}
	lower := strings.ToLower(modelName)
	for _, m := range list {
		if strings.ToLower(strings.TrimSpace(m.ReferenceModel)) == lower {
			return m, true
		}
	}
	return pricingsync.MatchReferenceModel(modelName, list)
}

// ReferenceResolver caches active unified and per-source reference catalogs
// loaded once from Store so callers can resolve many bindings without N+1 reads.
type ReferenceResolver struct {
	cats referenceSourceCatalogs
}

// LoadReferenceResolver loads active official, LiteLLM, and builtin fallback
// snapshots once and returns an in-memory resolver for repeated lookups.
func LoadReferenceResolver(ctx context.Context, st *store.Store) (*ReferenceResolver, error) {
	cats, err := loadReferenceSourceCatalogs(ctx, st)
	if err != nil {
		return nil, err
	}
	return &ReferenceResolver{cats: cats}, nil
}

// Unified returns the merged priority catalog (official > litellm > fallback).
func (r *ReferenceResolver) Unified() []domain.UnifiedReferenceModel {
	if r == nil {
		return nil
	}
	return r.cats.unified
}

// Resolve resolves a model reference pricing binding in memory.
func (r *ReferenceResolver) Resolve(binding domain.ModelReferencePricing) (domain.UnifiedReferenceModel, bool) {
	if r == nil {
		return domain.UnifiedReferenceModel{}, false
	}
	return r.cats.resolve(binding)
}

// ResolveReferenceForBinding resolves the UnifiedReferenceModel matching a
// binding, honoring an explicit reference_source or merging by priority when empty.
func ResolveReferenceForBinding(
	ctx context.Context,
	st *store.Store,
	binding domain.ModelReferencePricing,
) (domain.UnifiedReferenceModel, bool, error) {
	resolver, err := LoadReferenceResolver(ctx, st)
	if err != nil {
		return domain.UnifiedReferenceModel{}, false, err
	}
	ref, ok := resolver.Resolve(binding)
	return ref, ok, nil
}

// ReconcileFollowedModels recalculates retail micro-unit prices for all models
// bound in follow_reference mode, strictly leaving fixed models untouched.
// Any margin floor breach on enabled routes is returned and logged as a warning
// without weakening the data-plane router MarginEvaluator.
func ReconcileFollowedModels(
	ctx context.Context,
	st *store.Store,
	actor domain.Actor,
	sourceID string,
	versionID string,
	logger *slog.Logger,
) (ReconcileResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	var res ReconcileResult
	bindings, err := st.ListModelReferencePricing(ctx)
	if err != nil {
		return res, err
	}
	followed := make([]domain.ModelReferencePricing, 0, len(bindings))
	for _, b := range bindings {
		if b.PricingMode != domain.ReferencePricingModeFollow {
			res.SkippedFixed++
			continue
		}
		followed = append(followed, b)
	}
	if len(followed) == 0 {
		return res, nil
	}

	cats, err := loadReferenceSourceCatalogs(ctx, st)
	if err != nil {
		return res, err
	}
	cfg, err := st.CommerceSettings(ctx)
	if err != nil {
		return res, err
	}
	fx, err := st.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return res, err
	}

	now := time.Now().UTC()
	updates := make([]store.FollowedModelPriceUpdate, 0, len(followed))
	for _, b := range followed {
		m, err := st.GetModel(ctx, b.ModelID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			return res, err
		}
		ref, ok := cats.resolve(b)
		if !ok {
			res.MissingRef++
			logger.Warn("followed model reference missing",
				"model_id", m.ID,
				"reference_model", b.ReferenceModel,
				"reference_source", b.ReferenceSource,
				"trigger_source", sourceID,
				"trigger_version", versionID,
			)
			continue
		}
		prices, err := ComputeFollowedRetailPrices(ref, b.MultiplierPPM, cfg.BaseCurrency, fx, now)
		if err != nil {
			return res, fmt.Errorf("recalculate model %s: %w", m.ID, err)
		}
		if m.InputMicroPer1M == prices.InputMicroPer1M &&
			m.OutputMicroPer1M == prices.OutputMicroPer1M &&
			m.CacheReadMicroPer1M == prices.CacheReadMicroPer1M &&
			m.CacheWriteMicroPer1M == prices.CacheWriteMicroPer1M {
			res.Unchanged++
			continue
		}

		candidate := m
		candidate.InputMicroPer1M = prices.InputMicroPer1M
		candidate.OutputMicroPer1M = prices.OutputMicroPer1M
		candidate.CacheReadMicroPer1M = prices.CacheReadMicroPer1M
		candidate.CacheWriteMicroPer1M = prices.CacheWriteMicroPer1M
		alerts := checkModelRouteMargins(ctx, st, candidate, logger)
		res.MarginAlerts = append(res.MarginAlerts, alerts...)

		updates = append(updates, store.FollowedModelPriceUpdate{
			ModelID:              m.ID,
			RetailRevision:       m.RetailRevision,
			InputMicroPer1M:      prices.InputMicroPer1M,
			OutputMicroPer1M:     prices.OutputMicroPer1M,
			CacheReadMicroPer1M:  prices.CacheReadMicroPer1M,
			CacheWriteMicroPer1M: prices.CacheWriteMicroPer1M,
			ResolvedSource:       ref.SourceID,
			ResolvedVersionID:    ref.VersionID,
		})
	}

	if len(updates) == 0 {
		return res, nil
	}
	updated, err := st.ApplyFollowedModelPrices(ctx, actor, updates)
	if err != nil {
		return res, err
	}
	res.UpdatedModels = updated
	return res, nil
}

func checkModelRouteMargins(ctx context.Context, st *store.Store, model domain.Model, logger *slog.Logger) []ReconcileMarginAlert {
	if !model.Enabled {
		return nil
	}
	p, err := loadLegacyPriceContext(ctx, st, model)
	if err != nil {
		logger.Warn("margin check unavailable during reference reconcile", "model_id", model.ID, "error", err)
		return []ReconcileMarginAlert{{ModelID: model.ID, Reason: err.Error()}}
	}
	routes, err := st.ListRoutesForModel(ctx, model.ID, false)
	if err != nil {
		logger.Warn("route listing failed during reference reconcile", "model_id", model.ID, "error", err)
		return nil
	}
	var alerts []ReconcileMarginAlert
	for _, row := range routes {
		if !row.Route.Enabled {
			continue
		}
		if err := p.ValidateRoute(row.Route, true); err != nil {
			logger.Warn("followed model price violates route margin floor",
				"model_id", model.ID,
				"route_id", row.Route.ID,
				"error", err,
			)
			alerts = append(alerts, ReconcileMarginAlert{
				ModelID: model.ID,
				RouteID: row.Route.ID,
				Reason:  err.Error(),
			})
		}
	}
	return alerts
}
