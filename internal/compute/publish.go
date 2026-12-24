package compute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

// PublishRequest describes the explicit operator publication parameters into the unified catalog.
type PublishRequest struct {
	ReplaceDeploymentID string             `json:"replace_deployment_id"`
	ModelID             string             `json:"model_id"`
	DisplayName         string             `json:"display_name"`
	AccessMode          domain.AccessMode  `json:"access_mode"`
	BillingMode         domain.BillingMode `json:"billing_mode"`
	FixedMicro          int64              `json:"fixed_micro"`
	MinHoldMicro        int64              `json:"min_hold_micro"`
	RetailSpecJSON      string             `json:"retail_spec_json"`
	CapabilitiesJSON    string             `json:"capabilities_json"`
	VisibleInStorefront bool               `json:"visible_in_storefront"`
	UpstreamModel       string             `json:"upstream_model"`
	CostSpecJSON        string             `json:"cost_spec_json"`
	AllowLossyFailover  bool               `json:"allow_lossy_failover"`
	Priority            int                `json:"priority"`
	Weight              int                `json:"weight"`
	Zone                string             `json:"zone"`
	PluginConfigJSON    string             `json:"plugin_config_json"`
}

// PublishResult returns the published deployment and bound unified catalog records.
type PublishResult struct {
	Deployment domain.ComputeDeployment `json:"deployment"`
	Provider   domain.Provider          `json:"provider"`
	Model      domain.Model             `json:"model"`
	Route      domain.ModelRoute        `json:"route"`
}

// Publish explicitly exposes a healthy managed deployment into the unified providers/models/model_routes catalog.
// It reuses L3 pricing/margin validation, never auto-sells on deploy, never overwrites human-maintained model config,
// and leaves nothing exposed if validation or enablement fails.
func (s *Service) Publish(ctx context.Context, actor domain.Actor, deploymentID string, req PublishRequest) (PublishResult, error) {
	if !s.enabled {
		return PublishResult{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return PublishResult{}, err
	}
	if dep.HealthStatus != "healthy" || (dep.LifecycleState != domain.ComputeStateHealthy && dep.LifecycleState != domain.ComputeStatePublished) {
		return PublishResult{}, fmt.Errorf("%w: run CPU health verification before publishing", domain.ErrDeploymentNotHealthy)
	}
	if strings.TrimSpace(dep.BaseURL) == "" {
		return PublishResult{}, fmt.Errorf("%w: deployment base_url is empty", domain.ErrInvalidConfig)
	}
	conn, err := s.store.GetComputeConnection(ctx, dep.ConnectionID, false)
	if err != nil {
		return PublishResult{}, err
	}
	artifact, err := s.store.GetComputeArtifact(ctx, dep.ArtifactID)
	if err != nil {
		return PublishResult{}, err
	}

	profile, err := s.publicationPolicy(ctx, dep, artifact)
	if err != nil {
		return PublishResult{}, err
	}
	if req.UpstreamModel == "" {
		req.UpstreamModel = profile.ModelID
	}
	if profile.AccessMode == domain.AccessWhitelistOnly && req.AccessMode == "" {
		req.AccessMode = domain.AccessWhitelistOnly
	}
	modelID := strings.TrimSpace(req.ModelID)
	if modelID == "" {
		return PublishResult{}, fmt.Errorf("%w: model_id is required", domain.ErrInvalidConfig)
	}
	upstreamModel := strings.TrimSpace(req.UpstreamModel)
	if upstreamModel == "" {
		upstreamModel = modelID
	}
	if strings.HasPrefix(artifact.ID, "build-") && portableCatalog.Models[profile.ModelID].Pipeline && upstreamModel != profile.ModelID {
		return PublishResult{}, domain.ErrInvalidConfig
	}
	costSpec := strings.TrimSpace(req.CostSpecJSON)
	if costSpec == "" || costSpec == "{}" {
		return PublishResult{}, fmt.Errorf("%w: conservative cost_spec_json is required for publication", domain.ErrInvalidConfig)
	}

	// Preserve human-maintained model configuration if the model already exists in the catalog.
	existingModel, getErr := s.store.GetModel(ctx, modelID)
	modelExists := getErr == nil
	if getErr != nil && !errors.Is(getErr, domain.ErrNotFound) {
		return PublishResult{}, getErr
	}

	var targetModel domain.Model
	if modelExists {
		if existingModel.Modality != artifact.Modality {
			return PublishResult{}, fmt.Errorf("%w: existing model %q has modality %q, artifact requires %q", domain.ErrInvalidConfig, modelID, existingModel.Modality, artifact.Modality)
		}
		targetModel = existingModel
	} else {
		displayName := strings.TrimSpace(req.DisplayName)
		if displayName == "" {
			displayName = modelID
		}
		accessMode := req.AccessMode
		if accessMode == "" {
			accessMode = domain.AccessPublic
		}
		billingMode := req.BillingMode
		if billingMode == "" {
			billingMode = domain.BillingPerCall
		}
		retailSpec := strings.TrimSpace(req.RetailSpecJSON)
		if retailSpec == "" {
			retailSpec = "{}"
		}
		capsJSON := strings.TrimSpace(req.CapabilitiesJSON)
		if capsJSON == "" && profile.Endpoint == "/v1/audio/music/transcriptions" {
			capsJSON = domain.DefaultSheetSage2CapabilitiesJSON()
		}
		capsJSON, err = domain.NormalizeCapabilitiesJSON(capsJSON)
		if err != nil {
			return PublishResult{}, err
		}
		targetModel = domain.Model{
			ID:                  modelID,
			DisplayName:         displayName,
			Modality:            artifact.Modality,
			AccessMode:          accessMode,
			RoutingStrategy:     domain.RoutingFailover,
			BillingMode:         billingMode,
			FixedMicro:          req.FixedMicro,
			MinHoldMicro:        req.MinHoldMicro,
			RetailSpecJSON:      retailSpec,
			CapabilitiesJSON:    capsJSON,
			VisibleInStorefront: req.VisibleInStorefront,
			Enabled:             true,
		}
	}

	if err := validateArtifactAccess(profile, targetModel); err != nil {
		return PublishResult{}, err
	}
	pluginConfig := strings.TrimSpace(req.PluginConfigJSON)
	if pluginConfig == "" {
		pluginConfig = "{}"
	}
	if profile.Endpoint != "" && artifact.Modality == domain.ModalityImage {
		// Bind the specific operation even when several workers use the same image adapter.
		var config map[string]json.RawMessage
		if json.Unmarshal([]byte(pluginConfig), &config) != nil || config == nil {
			return PublishResult{}, fmt.Errorf("%w: plugin_config_json must be an object", domain.ErrInvalidConfig)
		}
		if artifact.ProtocolPluginID == "workflow-image" {
			b, err := s.store.WorkloadBuild(ctx, artifact)
			if err != nil {
				return PublishResult{}, err
			}
			if upstreamModel != profile.ModelID {
				return PublishResult{}, domain.ErrInvalidConfig
			}
			config = map[string]json.RawMessage{}
			config["inputs"], _ = json.Marshal(b.Blueprint.Workflow["fields"])
			config["contract"], _ = json.Marshal(b.Blueprint.Workflow)
		}
		if artifact.ProtocolPluginID == "managed-image" && strings.HasPrefix(artifact.ID, "build-") && upstreamModel != profile.ModelID {
			return PublishResult{}, domain.ErrInvalidConfig
		}
		config["endpoint"], _ = json.Marshal(profile.Endpoint)
		raw, err := json.Marshal(config)
		if err != nil {
			return PublishResult{}, err
		}
		pluginConfig = string(raw)
	}
	priority := req.Priority
	if priority <= 0 {
		priority = 10
	}
	weight := req.Weight
	if weight <= 0 {
		weight = 100
	}

	candidateRoute := domain.ModelRoute{
		ModelID:            targetModel.ID,
		ProviderID:         "pending",
		UpstreamModel:      upstreamModel,
		Priority:           priority,
		Weight:             weight,
		Zone:               strings.TrimSpace(req.Zone),
		CostSpecJSON:       costSpec,
		PluginID:           artifact.ProtocolPluginID,
		PluginConfigJSON:   pluginConfig,
		AllowLossyFailover: req.AllowLossyFailover,
		DrainState:         domain.RouteDrainActive,
		Enabled:            true,
	}

	// Validate price, billing sanity, and margin floor BEFORE mutating any catalog table.
	if err := pricing.ValidateRouteForPublish(ctx, s.store, targetModel, candidateRoute); err != nil {
		return PublishResult{}, err
	}

	if pending, found, err := s.store.FindUnconfirmedDeploymentJob(ctx, dep.ID); err != nil || found {
		return PublishResult{}, errors.Join(err, fmt.Errorf("%w: %s", domain.ErrReconcileRequired, pending.ID))
	}
	prov, err := s.upsertManagedProvider(ctx, dep, conn, profile)
	if err != nil {
		return PublishResult{}, err
	}

	// Create model only when it did not previously exist; never overwrite human-maintained models.
	createdModel := false
	if !modelExists {
		targetModel, err = s.store.UpsertModel(ctx, targetModel)
		if err != nil {
			return PublishResult{}, err
		}
		createdModel = true
	}

	candidateRoute.ProviderID = prov.ID
	if dep.PublishedRouteID != nil {
		prev, err := s.store.GetRoute(ctx, *dep.PublishedRouteID)
		if err != nil {
			return PublishResult{}, err
		}
		if prev.ModelID != targetModel.ID || prev.ProviderID != prov.ID || prev.UpstreamModel != candidateRoute.UpstreamModel || prev.PluginID != candidateRoute.PluginID || prev.PluginConfigJSON != candidateRoute.PluginConfigJSON {
			return PublishResult{}, domain.ErrConflict
		}
		candidateRoute.ID = prev.ID
		candidateRoute.CostRevision = prev.CostRevision
	}
	savedRoute, err := s.store.PublishRevision(ctx, candidateRoute, actor, store.RevisionBinding{
		Deployment: dep, ReplaceID: req.ReplaceDeploymentID, RetailRevision: targetModel.RetailRevision,
	})
	if err != nil {
		if createdModel {
			err = errors.Join(err, s.store.DeleteUnusedModel(ctx, targetModel))
		}
		if dep.PublishedProviderID == nil {
			err = errors.Join(err, s.store.DeleteProvider(ctx, prov.ID))
		}
		return PublishResult{}, err
	}
	updatedDep, err := s.store.GetComputeDeployment(ctx, dep.ID, false)
	if err != nil {
		return PublishResult{}, err
	}
	return PublishResult{
		Deployment: updatedDep,
		Provider:   prov,
		Model:      targetModel,
		Route:      savedRoute,
	}, nil
}

func validateArtifactAccess(spec domain.PublicationPolicy, m domain.Model) error {
	if spec.AccessMode == domain.AccessWhitelistOnly && (m.AccessMode != domain.AccessWhitelistOnly || m.VisibleInStorefront) {
		return fmt.Errorf("%w: artifact requires a hidden whitelist-only model", domain.ErrInvalidConfig)
	}
	if spec.CommercialUseAllowed != nil && !*spec.CommercialUseAllowed {
		if m.BillingMode != domain.BillingItems || m.FixedMicro != 0 || m.MinHoldMicro != 0 {
			return fmt.Errorf("%w: internal evaluation requires an explicit zero retail price", domain.ErrInvalidConfig)
		}
		book, err := pricing.Retail(m)
		if err != nil {
			return err
		}
		for _, item := range book.Items {
			for _, tier := range item.Tiers {
				if tier.Price == nil || *tier.Price != 0 {
					return fmt.Errorf("%w: commercial publication is disabled", domain.ErrInvalidConfig)
				}
			}
		}
	}
	return nil
}

// Withdraw disables the published route (blocking new admissions) while keeping provider credentials intact for in-flight tasks.
func (s *Service) Withdraw(ctx context.Context, actor domain.Actor, deploymentID string) (domain.ComputeDeployment, error) {
	if !s.enabled {
		return domain.ComputeDeployment{}, domain.ErrComputeDisabled
	}
	dep, err := s.store.GetComputeDeployment(ctx, deploymentID, true)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	if dep.PublishedRouteID != nil && strings.TrimSpace(*dep.PublishedRouteID) != "" {
		if _, err := s.store.BeginRouteDrain(ctx, actor, *dep.PublishedRouteID); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return domain.ComputeDeployment{}, err
		}
	}
	if dep.HealthStatus == "healthy" {
		dep.LifecycleState = domain.ComputeStateHealthy
	} else {
		dep.LifecycleState = domain.ComputeStateDeployed
	}
	return s.store.UpdateComputeDeployment(ctx, actor, "compute.deployment.withdraw", dep)
}

func (s *Service) upsertManagedProvider(ctx context.Context, dep domain.ComputeDeployment, conn domain.ComputeConnection, profile domain.PublicationPolicy) (domain.Provider, error) {
	timeoutMs := 60000
	if profile.Endpoint == "/v1/chat/completions" {
		timeoutMs = max(timeoutMs, profile.TimeoutSec*1000)
	}
	provName := managedProviderName(conn, dep)
	if dep.PublishedProviderID != nil && strings.TrimSpace(*dep.PublishedProviderID) != "" {
		prev, err := s.store.GetProvider(ctx, *dep.PublishedProviderID, true)
		if err != nil {
			return domain.Provider{}, err
		}
		if !prev.Enabled || prev.APIKey != dep.InferenceSecret || prev.BaseURL != dep.BaseURL {
			return domain.Provider{}, domain.ErrConflict
		}
		prev.APIKey = ""
		return prev, nil
	}
	return s.store.CreateProvider(ctx, domain.Provider{
		Name:                provName,
		ProtocolType:        domain.ProtocolOpenAIChat,
		BaseURL:             dep.BaseURL,
		APIKey:              dep.InferenceSecret,
		EgressMode:          conn.EgressMode,
		ProxyID:             conn.ProxyID,
		ComputeConnectionID: &conn.ID,
		TimeoutMs:           timeoutMs,
		MaxConcurrency:      10,
		Enabled:             true,
	})
}

// Revalidate every bound policy on generic Admin model edits as well as publication.
// A withdrawn revision may be reactivated, so its restrictions still apply.
func (s *Service) ValidateModel(ctx context.Context, m domain.Model) error {
	ids, err := s.store.BoundArtifactIDs(ctx, m.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		a, err := s.store.GetComputeArtifact(ctx, id)
		if err != nil {
			return err
		}
		b, err := s.store.WorkloadBuild(ctx, a)
		policy := b.Blueprint.Policy
		if errors.Is(err, domain.ErrNotFound) && !strings.HasPrefix(a.ID, "build-") {
			policy, err = legacyPolicy(a)
		}
		if err != nil {
			return err
		}
		if m.Modality != a.Modality {
			return domain.ErrInvalidConfig
		}
		if err = validateArtifactAccess(policy, m); err != nil {
			return err
		}
	}
	return nil
}
