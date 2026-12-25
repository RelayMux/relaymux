package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

// ErrModelChangedSincePreview is a retryable conflict with the reviewed model snapshot.
var ErrModelChangedSincePreview = fmt.Errorf("%w: model changed since publication preview", domain.ErrConflict)

type PublishPreviewResult struct {
	MatchKind         string                   `json:"match_kind"`
	TargetModelID     string                   `json:"target_model_id"`
	MatchedModel      *domain.Model            `json:"matched_model"`
	CompatibleModels  []PublishModelOption     `json:"compatible_models"`
	ExistingRoutes    []PublishRoutePreview    `json:"existing_routes"`
	BaseCurrency      domain.Currency          `json:"base_currency"`
	FXRatePPM         int64                    `json:"fx_rate_ppm"`
	MarginFloorBPS    int64                    `json:"margin_floor_bps"`
	ArtifactPolicy    domain.PublicationPolicy `json:"artifact_policy"`
	ModelFingerprint  string                   `json:"model_fingerprint"`
	RetailSpecs       []pricing.Options        `json:"retail_specs,omitempty"`
	RetailItems       []publishPriceItem       `json:"retail_items"`
	MinHoldMicro      int64                    `json:"min_hold_micro,string"`
	PricePlanRevision int64                    `json:"price_plan_revision"`
}

type PublishModelOption struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type PublishRoutePreview struct {
	ID             string                 `json:"id"`
	ProviderName   string                 `json:"provider_name"`
	Priority       int                    `json:"priority"`
	Weight         int                    `json:"weight"`
	Enabled        bool                   `json:"enabled"`
	DrainState     domain.RouteDrainState `json:"drain_state"`
	CostSpecJSON   string                 `json:"cost_spec_json"`
	CostCompatible bool                   `json:"cost_compatible"`
}

// String amounts let the browser render the complete int64 range exactly.
type publishPriceTier struct {
	Through string `json:"through"`
	Price   string `json:"price_micro"`
}

type publishPriceItem struct {
	pricing.Item
	Tiers []publishPriceTier `json:"tiers"`
}

func (s *Service) PublishPreview(ctx context.Context, deploymentID, overrideModelID string) (PublishPreviewResult, error) {
	out := PublishPreviewResult{
		MatchKind: "none", CompatibleModels: []PublishModelOption{},
		ExistingRoutes: []PublishRoutePreview{}, RetailItems: []publishPriceItem{},
	}
	if !s.enabled {
		return out, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, false)
	if err != nil {
		return out, err
	}
	artifact, err := s.store.GetComputeArtifact(ctx, dep.ArtifactID)
	if err != nil {
		return out, err
	}
	profile, err := s.publicationPolicy(ctx, dep, artifact)
	if err != nil {
		return out, err
	}
	out.ArtifactPolicy = profile
	cfg, err := s.store.CommerceSettings(ctx)
	if err != nil {
		return out, err
	}
	fx, err := s.store.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return out, err
	}
	out.BaseCurrency, out.MarginFloorBPS, out.FXRatePPM = cfg.BaseCurrency, cfg.MarginFloorBPS, fx.RatePPM

	catalog, err := s.store.ListModels(ctx, false)
	if err != nil {
		return out, err
	}
	for _, model := range catalog {
		if model.Modality == artifact.Modality && validateArtifactAccess(profile, model) == nil {
			out.CompatibleModels = append(out.CompatibleModels, PublishModelOption{ID: model.ID, DisplayName: model.DisplayName})
		}
	}

	boundID := ""
	if dep.PublishedModelID != nil {
		boundID = *dep.PublishedModelID
	}
	id := strings.TrimSpace(overrideModelID)
	if id == "" {
		id = boundID
		if id == "" {
			id = profile.ModelID
		}
	}
	out.TargetModelID = id
	if id == "" {
		return out, nil
	}
	model, err := exactPublishModel(catalog, id)
	if errors.Is(err, domain.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if model.Modality != artifact.Modality || validateArtifactAccess(profile, model) != nil || boundID != "" && id != boundID {
		out.MatchKind = "incompatible_exact"
		return out, nil
	}
	switch {
	case id == boundID:
		out.MatchKind = "deployment_bound"
	case id == profile.ModelID:
		out.MatchKind = "artifact_exact"
	}
	out.MatchedModel = &model
	prices, err := pricing.LoadPriceContext(ctx, s.store, model)
	if err != nil {
		return out, err
	}
	out.ModelFingerprint, err = modelFingerprint(model, prices)
	if err != nil {
		return out, err
	}
	out.BaseCurrency, out.MarginFloorBPS, out.FXRatePPM = prices.Cfg.BaseCurrency, prices.Cfg.MarginFloorBPS, prices.FX.RatePPM
	out.RetailSpecs = prices.Retail.Specs
	out.MinHoldMicro, out.PricePlanRevision = model.MinHoldMicro, prices.PlanRevision
	for _, item := range prices.Retail.Items {
		entry := publishPriceItem{Item: item, Tiers: make([]publishPriceTier, 0, len(item.Tiers))}
		for _, tier := range item.Tiers {
			entry.Tiers = append(entry.Tiers, publishPriceTier{
				Through: strconv.FormatInt(tier.Through, 10), Price: strconv.FormatInt(*tier.Price, 10),
			})
		}
		out.RetailItems = append(out.RetailItems, entry)
	}
	routes, err := s.store.ListRoutesForModel(ctx, id, false)
	if err != nil {
		return out, err
	}
	for _, row := range routes {
		route := row.Route
		out.ExistingRoutes = append(out.ExistingRoutes, PublishRoutePreview{
			ID: route.ID, ProviderName: row.Provider.Name, Priority: route.Priority, Weight: route.Weight,
			Enabled: route.Enabled, DrainState: route.DrainState, CostSpecJSON: route.CostSpecJSON,
			CostCompatible: compatiblePublishCost(route.CostSpecJSON, prices.Retail),
		})
	}
	return out, nil
}

// Publication reads the authoritative catalog. The request-path GetModel
// cache can lag edits made through another gateway sharing this database.
func (s *Service) readPublicationModel(ctx context.Context, id string) (domain.Model, error) {
	models, err := s.store.ListModels(ctx, false)
	if err != nil {
		return domain.Model{}, err
	}
	return exactPublishModel(models, id)
}

func exactPublishModel(models []domain.Model, id string) (domain.Model, error) {
	for _, model := range models {
		if model.ID == id {
			return model, nil
		}
	}
	return domain.Model{}, domain.ErrNotFound
}

func compatiblePublishCost(raw string, retail pricing.Book) bool {
	var contract pricing.Contract
	if json.Unmarshal([]byte(raw), &contract) != nil || !contract.Currency.Valid() ||
		contract.BundlePoints != 0 || contract.BundleMicro != 0 || contract.MonthlyMicro != 0 || contract.Book.Validate() != nil {
		return false
	}
	meters := make(map[pricing.Meter]bool)
	for _, item := range retail.Items {
		meters[item.Meter] = true
	}
	for _, item := range contract.Items {
		if !meters[item.Meter] {
			return false
		}
	}
	return true
}

func modelFingerprint(model domain.Model, prices pricing.PriceContext) (string, error) {
	fields := [...]any{
		model.ID, model.Modality, model.RetailRevision, model.BillingMode, model.FixedMicro,
		model.InputMicroPer1M, model.OutputMicroPer1M, model.CacheReadMicroPer1M, model.CacheWriteMicroPer1M,
		model.MinHoldMicro, model.RetailSpecJSON, model.AccessMode, model.VisibleInStorefront, model.Enabled,
		prices.Cfg.BaseCurrency, prices.PlanRevision,
	}
	raw, err := json.Marshal(fields)
	return sourceHash(raw), err
}
