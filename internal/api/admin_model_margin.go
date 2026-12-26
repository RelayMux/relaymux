package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

type ModelMarginSummary struct {
	Status               string          `json:"status"`
	RouteCount           int             `json:"route_count"`
	EnabledRouteCount    int             `json:"enabled_route_count"`
	PrimaryRouteID       string          `json:"primary_route_id,omitempty"`
	PrimaryProviderID    string          `json:"primary_provider_id,omitempty"`
	PrimaryProviderName  string          `json:"primary_provider_name,omitempty"`
	PrimaryUpstreamModel string          `json:"primary_upstream_model,omitempty"`
	PrimaryPriority      *int            `json:"primary_priority,omitempty"`
	PrimaryCostSpecJSON  *string         `json:"primary_cost_spec_json,omitempty"`
	PrimaryCostCurrency  domain.Currency `json:"primary_cost_currency,omitempty"`
	PrimaryCostSummary   string          `json:"primary_cost_summary,omitempty"`
	MinMarginBPS         *int64          `json:"min_margin_bps,omitempty"`
	MaxMarginBPS         *int64          `json:"max_margin_bps,omitempty"`
	HasLossyOverride     bool            `json:"has_lossy_override"`
}

type AdminModelResponse struct {
	domain.Model
	MarginSummary    *ModelMarginSummary           `json:"margin_summary,omitempty"`
	ReferencePricing *domain.ModelReferencePricing `json:"reference_pricing,omitempty"`
}

func (s *Server) adminModelsWithMargins(ctx context.Context) ([]AdminModelResponse, error) {
	models, err := s.fullStore.ListModels(ctx, false)
	if err != nil {
		return nil, err
	}
	out := make([]AdminModelResponse, 0, len(models))
	if len(models) == 0 {
		return out, nil
	}
	routes, err := s.fullStore.ListAllRoutes(ctx)
	if err != nil {
		return nil, err
	}
	providers, err := s.fullStore.ListProviders(ctx, false)
	if err != nil {
		return nil, err
	}
	providerNames := make(map[string]string, len(providers))
	for _, provider := range providers {
		providerNames[provider.ID] = provider.Name
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return nil, err
	}
	fx, err := s.fullStore.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}
	refList, err := s.fullStore.ListModelReferencePricing(ctx)
	if err != nil {
		return nil, err
	}
	refByModel := make(map[string]domain.ModelReferencePricing, len(refList))
	for _, ref := range refList {
		refByModel[ref.ModelID] = ref
	}

	// ListAllRoutes orders each model's routes by priority, then by ID.
	byModel := make(map[string][]domain.ModelRoute, len(models))
	for _, route := range routes {
		byModel[route.ModelID] = append(byModel[route.ModelID], route)
	}
	for _, model := range models {
		summary := summarizeModelMargin(model, byModel[model.ID], cfg, fx)
		summary.PrimaryProviderName = providerNames[summary.PrimaryProviderID]
		item := AdminModelResponse{Model: model, MarginSummary: &summary}
		if ref, ok := refByModel[model.ID]; ok {
			refCopy := ref
			item.ReferencePricing = &refCopy
		}
		out = append(out, item)
	}
	return out, nil
}

func summarizeModelMargin(model domain.Model, routes []domain.ModelRoute, cfg domain.CommerceSettings, fx domain.FXQuote) ModelMarginSummary {
	summary := ModelMarginSummary{RouteCount: len(routes)}
	retail, retailErr := pricing.Retail(model)
	var unknown, lossy, low bool
	for _, route := range routes {
		if !route.Enabled || (route.DrainState != "" && route.DrainState != domain.RouteDrainActive) {
			continue
		}
		summary.EnabledRouteCount++
		summary.HasLossyOverride = summary.HasLossyOverride || route.AllowLossyFailover
		purchase, err := pricing.Procurement(route.CostSpecJSON, cfg.BaseCurrency, fx)
		if summary.EnabledRouteCount == 1 {
			summary.PrimaryRouteID = route.ID
			summary.PrimaryProviderID = route.ProviderID
			summary.PrimaryUpstreamModel = route.UpstreamModel
			summary.PrimaryPriority = &route.Priority
			summary.PrimaryCostSpecJSON = &route.CostSpecJSON
			if err == nil {
				summary.PrimaryCostCurrency = purchase.Currency
				summary.PrimaryCostSummary = primaryRouteCost(model.Modality, purchase)
			}
		}
		if err != nil || retailErr != nil {
			unknown = true
			continue
		}
		guard := purchase.Guard(retail, 0)
		if errors.Is(guard, domain.ErrMarginInversion) {
			lossy = true
		} else if guard != nil {
			unknown = true
		} else if floorErr := purchase.Guard(retail, cfg.MarginFloorBPS); floorErr != nil {
			if errors.Is(floorErr, domain.ErrMarginInversion) {
				low = true
			} else {
				unknown = true
			}
		}
		if purchase.MonthlyMicro > 0 {
			// An allocated monthly margin requires volume, which the catalog has no way to infer.
			if _, err := purchase.MonthlyFeeBase(); err != nil {
				unknown = true
			}
			continue
		}
		results, err := representativeMargins(model.Modality, retail, purchase)
		if err != nil {
			unknown = true
			continue
		}
		for _, result := range results {
			lossy = lossy || result.ProfitMicro < 0
			if result.Retail.Total > 0 {
				bps := marginBasisPoints(result.ProfitMicro, result.Retail.Total)
				if summary.MinMarginBPS == nil || bps < *summary.MinMarginBPS {
					summary.MinMarginBPS = &bps
				}
				if summary.MaxMarginBPS == nil || bps > *summary.MaxMarginBPS {
					summary.MaxMarginBPS = &bps
				}
				low = low || bps < cfg.MarginFloorBPS
			}
		}
	}
	switch {
	case summary.EnabledRouteCount == 0:
		summary.Status = "no_routes"
	case lossy:
		summary.Status = "lossy"
	case unknown:
		summary.Status = "cost_unknown"
	case low:
		summary.Status = "low_margin"
	default:
		summary.Status = "healthy"
	}
	return summary
}

func marginBasisPoints(profit, retail int64) int64 {
	scaled := new(big.Int).Mul(big.NewInt(profit), big.NewInt(10_000))
	scaled.Div(scaled, big.NewInt(retail))
	if !scaled.IsInt64() {
		return math.MinInt64
	}
	return scaled.Int64()
}

func representativeMargins(modality domain.Modality, retail pricing.Book, p pricing.Purchase) ([]pricing.Simulation, error) {
	specs, err := pricing.GuardSpecs(retail, p.Book)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		specs = []pricing.Options{nil}
	}
	out := make([]pricing.Simulation, 0, len(specs))
	for _, opts := range specs {
		rSel, err := retail.Select(opts)
		if err != nil {
			return nil, err
		}
		cSel, err := p.Book.Select(opts)
		if err != nil {
			return nil, err
		}
		sub := p
		sub.Book = cSel
		var result pricing.Simulation
		if bound, unitRetail, cross, bErr := sub.CrossMeterBound(rSel); cross {
			if bErr != nil {
				return nil, bErr
			}
			result, err = sub.Compare(unitRetail, bound, 0)
		} else {
			result, err = sub.Compare(rSel, representativeUsage(modality, rSel, cSel), 0)
		}
		if errors.Is(err, domain.ErrMarginInversion) {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		out = append(out, result)
	}
	return out, nil
}

func representativeUsage(modality domain.Modality, books ...pricing.Book) pricing.Quantities {
	usage := pricing.TokenUsage(10_000, 2_000, 0, 0, 0)
	if modality == domain.ModalityEmbedding {
		usage[pricing.Output] = 0
	}
	for _, book := range books {
		for _, item := range book.Items {
			if _, ok := usage[item.Meter]; !ok {
				usage[item.Meter] = item.Basis
			}
		}
	}
	return usage
}

func primaryRouteCost(modality domain.Modality, p pricing.Purchase) string {
	if p.MonthlyMicro > 0 {
		return purchaseAmount(p.Currency, p.MonthlyMicro) + " / month"
	}
	if p.BundlePoints != 0 {
		return sampleRouteCost(modality, p)
	}
	if summary, ok := specRangeCost(p); ok {
		return summary
	}
	if len(p.Specs) > 0 {
		return sampleRouteCost(modality, p)
	}
	var parts []string
	for _, item := range p.Items {
		if modality == domain.ModalityEmbedding && item.Meter == pricing.Output {
			continue
		}
		if len(item.Tiers) > 1 || len(item.When) > 0 || item.Step > 0 || item.Min > 0 || item.Max > 0 || item.Incremental {
			return sampleRouteCost(modality, p)
		}
		parts = append(parts, purchaseAmount(p.Currency, *item.Tiers[0].Price)+" / "+purchaseUnit(item))
	}
	return strings.Join(parts, " · ")
}

func specRangeCost(p pricing.Purchase) (string, bool) {
	if len(p.Items) == 0 {
		return "", false
	}
	hasCond := len(p.Specs) > 0
	if !hasCond {
		for _, item := range p.Items {
			if len(item.When) > 0 {
				hasCond = true
				break
			}
		}
	}
	if !hasCond {
		return "", false
	}
	first := p.Items[0]
	var minP, maxP int64
	for idx, item := range p.Items {
		if item.Meter != first.Meter || item.Basis != first.Basis || len(item.Tiers) != 1 ||
			item.Step > 0 || item.Min > 0 || item.Max > 0 || item.Incremental {
			return "", false
		}
		price := *item.Tiers[0].Price
		if idx == 0 || price < minP {
			minP = price
		}
		if idx == 0 || price > maxP {
			maxP = price
		}
	}
	unit := purchaseUnit(first)
	if minP == maxP {
		return purchaseAmount(p.Currency, minP) + " / " + unit, true
	}
	return purchaseAmount(p.Currency, minP) + "–" + purchaseAmount(p.Currency, maxP) + " / " + unit, true
}

func sampleRouteCost(modality domain.Modality, p pricing.Purchase) string {
	var opts pricing.Options
	if len(p.Specs) > 0 {
		opts = p.Specs[0]
	}
	quote, err := p.CostWithOptions(representativeUsage(modality, p.Book), opts, p.Currency)
	if err != nil {
		return ""
	}
	return purchaseAmount(p.Currency, quote.Total) + " / sample"
}

func purchaseUnit(item pricing.Item) string {
	switch item.Basis {
	case 1:
		if item.Meter == pricing.Calls || item.Meter == pricing.Images {
			return strings.TrimSuffix(string(item.Meter), "s")
		}
		return string(item.Meter)
	case 1000:
		switch item.Meter {
		case pricing.AudioMS, pricing.OutputMS:
			return "s"
		case pricing.Characters:
			return "1K characters"
		}
	case domain.TokensPer1M:
		switch item.Meter {
		case pricing.Input:
			return "1M in"
		case pricing.Output:
			return "1M out"
		case pricing.Cached:
			return "1M cache read"
		case pricing.Written:
			return "1M cache write"
		}
	}
	return fmt.Sprintf("%d %s", item.Basis, item.Meter)
}

func purchaseAmount(currency domain.Currency, micro int64) string {
	symbol := "¥"
	if currency == domain.USD {
		symbol = "$"
	}
	if micro > 0 && micro < 100_000 {
		return fmt.Sprintf("%s0.%04d", symbol, (micro+50)/100)
	}
	cents := micro/10_000 + (micro%10_000+5000)/10_000
	return fmt.Sprintf("%s%d.%02d", symbol, cents/100, cents%100)
}
