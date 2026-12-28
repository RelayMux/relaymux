package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

func (s *Server) handleAdminCreateProxy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Username string `json:"username"`
		Password string `json:"password"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid proxy payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.fullStore.CreateProxy(r.Context(), domain.EgressProxy{
		Name:     body.Name,
		Protocol: body.Protocol,
		Host:     body.Host,
		Port:     body.Port,
		Username: body.Username,
		Password: body.Password,
		Enabled:  enabled,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Name     string  `json:"name"`
		Protocol string  `json:"protocol"`
		Host     string  `json:"host"`
		Port     int     `json:"port"`
		Username string  `json:"username"`
		Password *string `json:"password"`
		Enabled  *bool   `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid proxy payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	keepPass := body.Password == nil
	passVal := ""
	if body.Password != nil {
		passVal = *body.Password
	}
	updated, err := s.fullStore.UpdateProxy(r.Context(), domain.EgressProxy{
		ID:       id,
		Name:     body.Name,
		Protocol: body.Protocol,
		Host:     body.Host,
		Port:     body.Port,
		Username: body.Username,
		Password: passVal,
		Enabled:  enabled,
	}, keepPass)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteProxy(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteProxy(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminCreateProvider(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name            string                 `json:"name"`
		ProtocolType    string                 `json:"protocol_type"`
		BaseURL         string                 `json:"base_url"`
		OutboundProfile domain.OutboundProfile `json:"outbound_profile"`
		AuthConfig      json.RawMessage        `json:"auth_config"`
		APIKey          string                 `json:"api_key"`
		ExtraHeaders    map[string]string      `json:"extra_headers"`
		EgressMode      string                 `json:"egress_mode"`
		ProxyID         *string                `json:"proxy_id"`
		TimeoutMs       int                    `json:"timeout_ms"`
		MaxConcurrency  int                    `json:"max_concurrency"`
		RPMLimit        int                    `json:"rpm_limit"`
		TPMLimit        int                    `json:"tpm_limit"`
		MaxQueueWaitMs  int                    `json:"max_queue_wait_ms"`
		MaxQueueDepth   int                    `json:"max_queue_depth"`
		PricingSyncJSON string                 `json:"pricing_sync_json"`
		Enabled         *bool                  `json:"enabled"`
		ComputeConnID   *string                `json:"compute_connection_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid provider payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.fullStore.CreateProvider(r.Context(), domain.Provider{
		ComputeConnectionID: body.ComputeConnID,
		Name:                body.Name,
		ProtocolType:        domain.ProtocolType(strings.TrimSpace(body.ProtocolType)),
		BaseURL:             body.BaseURL,
		APIKey:              body.APIKey,
		OutboundProfile:     body.OutboundProfile,
		AuthConfigJSON:      string(body.AuthConfig),
		ExtraHeaders:        body.ExtraHeaders,
		EgressMode:          domain.EgressMode(strings.TrimSpace(body.EgressMode)),
		ProxyID:             body.ProxyID,
		TimeoutMs:           body.TimeoutMs,
		MaxConcurrency:      body.MaxConcurrency,
		RPMLimit:            body.RPMLimit,
		TPMLimit:            body.TPMLimit,
		MaxQueueWaitMs:      body.MaxQueueWaitMs,
		MaxQueueDepth:       body.MaxQueueDepth,
		PricingSyncJSON:     body.PricingSyncJSON,
		Enabled:             enabled,
	})
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Name            string                  `json:"name"`
		ProtocolType    string                  `json:"protocol_type"`
		BaseURL         string                  `json:"base_url"`
		OutboundProfile *domain.OutboundProfile `json:"outbound_profile"`
		AuthConfig      json.RawMessage         `json:"auth_config"`
		APIKey          *string                 `json:"api_key"`
		ExtraHeaders    *map[string]string      `json:"extra_headers"`
		EgressMode      string                  `json:"egress_mode"`
		ProxyID         *string                 `json:"proxy_id"`
		TimeoutMs       int                     `json:"timeout_ms"`
		MaxConcurrency  int                     `json:"max_concurrency"`
		RPMLimit        *int                    `json:"rpm_limit"`
		TPMLimit        *int                    `json:"tpm_limit"`
		MaxQueueWaitMs  *int                    `json:"max_queue_wait_ms"`
		MaxQueueDepth   *int                    `json:"max_queue_depth"`
		PricingSyncJSON string                  `json:"pricing_sync_json"`
		Enabled         *bool                   `json:"enabled"`
		ComputeConnID   optionalNullableString  `json:"compute_connection_id"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid provider payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	keepKey := body.APIKey == nil
	keyVal := ""
	if body.APIKey != nil {
		keyVal = *body.APIKey
	}
	extraHeaders := body.ExtraHeaders
	var rpmLimit, tpmLimit, maxQueueWaitMs, maxQueueDepth int
	needExisting := extraHeaders == nil || body.OutboundProfile == nil ||
		body.RPMLimit == nil || body.TPMLimit == nil || body.MaxQueueWaitMs == nil || body.MaxQueueDepth == nil
	if needExisting {
		existing, err := s.fullStore.GetProvider(r.Context(), id, false)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if extraHeaders == nil {
			extraHeaders = &existing.ExtraHeaders
		}
		if body.OutboundProfile == nil {
			body.OutboundProfile = &existing.OutboundProfile
		}
		rpmLimit = existing.RPMLimit
		tpmLimit = existing.TPMLimit
		maxQueueWaitMs = existing.MaxQueueWaitMs
		maxQueueDepth = existing.MaxQueueDepth
	}
	if body.RPMLimit != nil {
		rpmLimit = *body.RPMLimit
	}
	if body.TPMLimit != nil {
		tpmLimit = *body.TPMLimit
	}
	if body.MaxQueueWaitMs != nil {
		maxQueueWaitMs = *body.MaxQueueWaitMs
	}
	if body.MaxQueueDepth != nil {
		maxQueueDepth = *body.MaxQueueDepth
	}
	var computeConnID *string
	if body.ComputeConnID.Set {
		if body.ComputeConnID.Value != nil {
			computeConnID = body.ComputeConnID.Value
		} else {
			empty := ""
			computeConnID = &empty
		}
	}
	updated, err := s.fullStore.UpdateProvider(r.Context(), domain.Provider{
		ID:                  id,
		ComputeConnectionID: computeConnID,
		Name:                body.Name,
		ProtocolType:        domain.ProtocolType(strings.TrimSpace(body.ProtocolType)),
		BaseURL:             body.BaseURL,
		APIKey:              keyVal,
		OutboundProfile:     *body.OutboundProfile,
		AuthConfigJSON:      string(body.AuthConfig),
		ExtraHeaders:        *extraHeaders,
		EgressMode:          domain.EgressMode(strings.TrimSpace(body.EgressMode)),
		ProxyID:             body.ProxyID,
		TimeoutMs:           body.TimeoutMs,
		MaxConcurrency:      body.MaxConcurrency,
		RPMLimit:            rpmLimit,
		TPMLimit:            tpmLimit,
		MaxQueueWaitMs:      maxQueueWaitMs,
		MaxQueueDepth:       maxQueueDepth,
		PricingSyncJSON:     body.PricingSyncJSON,
		Enabled:             enabled,
	}, keepKey)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteProvider(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteProvider(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminProbeProvider(w http.ResponseWriter, r *http.Request) {
	res, err := s.catalog.ProbeProvider(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminResetProviderCircuit(w http.ResponseWriter, r *http.Request) {
	if err := s.router.ResetProviderCircuit(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListModels(w http.ResponseWriter, r *http.Request) {
	items, err := s.adminModelsWithMargins(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (s *Server) handleAdminUpsertModel(w http.ResponseWriter, r *http.Request) {
	var req modelUpsertRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid model payload", "")
		return
	}
	mID := strings.TrimSpace(req.ID)
	if pathID := strings.TrimSpace(r.PathValue("id")); pathID != "" {
		mID = pathID
	}
	req.ID = mID
	var existing *domain.Model
	if cur, err := s.fullStore.GetModel(r.Context(), mID); err == nil {
		existing = &cur
	} else if !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	var existingRef *domain.ModelReferencePricing
	if curRef, err := s.fullStore.GetModelReferencePricing(r.Context(), mID); err == nil {
		existingRef = &curRef
	} else if !errors.Is(err, domain.ErrNotFound) {
		writeDomainError(w, "", err, "")
		return
	}
	m := req.toDomain(existing)
	refBinding := req.referenceBinding(existingRef)
	if refBinding != nil && refBinding.PricingMode == domain.ReferencePricingModeFollow {
		if m.BillingMode != "" && m.BillingMode != domain.BillingPerToken {
			writeDomainError(w, "", fmt.Errorf("%w: follow_reference is only supported for per_token billing_mode", domain.ErrInvalidConfig), "")
			return
		}
		if refBinding.ReferenceModel == "" || refBinding.MultiplierPPM <= 0 {
			writeDomainError(w, "", fmt.Errorf("%w: follow_reference requires reference_model and positive multiplier_ppm", domain.ErrInvalidConfig), "")
			return
		}
		ref, ok, err := pricing.ResolveReferenceForBinding(r.Context(), s.fullStore, *refBinding)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if !ok {
			writeDomainError(w, "", fmt.Errorf("%w: reference model %q not found", domain.ErrInvalidConfig, refBinding.ReferenceModel), "")
			return
		}
		cfg, err := s.fullStore.CommerceSettings(r.Context())
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		fx, err := s.fullStore.LatestFX(r.Context())
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			writeDomainError(w, "", err, "")
			return
		}
		now := time.Now().UTC()
		computed, err := pricing.ComputeFollowedRetailPrices(ref, refBinding.MultiplierPPM, cfg.BaseCurrency, fx, now)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		m.InputMicroPer1M = computed.InputMicroPer1M
		m.OutputMicroPer1M = computed.OutputMicroPer1M
		m.CacheReadMicroPer1M = computed.CacheReadMicroPer1M
		m.CacheWriteMicroPer1M = computed.CacheWriteMicroPer1M
		refBinding.ReferenceModel = ref.ReferenceModel
		refBinding.ResolvedSource = ref.SourceID
		refBinding.ResolvedVersionID = ref.VersionID
		refBinding.LastSyncedAt = now.Unix()
	}
	if err := s.validateRetail(r.Context(), m); err != nil {
		priceError(w, err)
		return
	}
	saved, savedRef, err := s.fullStore.UpsertModelWithReferencePricing(r.Context(), m, refBinding)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if !saved.VisibleInStorefront || !saved.Enabled {
		s.invalidatePublicStatusCache(r)
	}
	writeJSON(w, http.StatusOK, AdminModelResponse{Model: saved, ReferencePricing: &savedRef})
}

func (s *Server) handleAdminDeleteModel(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteModel(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	s.invalidatePublicStatusCache(r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminCreateRoute(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProviderID         string `json:"provider_id"`
		UpstreamModel      string `json:"upstream_model"`
		Priority           int    `json:"priority"`
		Weight             int    `json:"weight"`
		Zone               string `json:"zone"`
		CostSpecJSON       string `json:"cost_spec_json"`
		MonthlyContractID  string `json:"monthly_contract_id"`
		PluginID           string `json:"plugin_id"`
		PluginConfigJSON   string `json:"plugin_config_json"`
		AllowLossyFailover bool   `json:"allow_lossy_failover"`
		Enabled            *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid route payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	created, err := s.publishRoute(r, domain.ModelRoute{
		ModelID:            r.PathValue("id"),
		ProviderID:         body.ProviderID,
		UpstreamModel:      body.UpstreamModel,
		Priority:           body.Priority,
		Weight:             body.Weight,
		Zone:               body.Zone,
		CostSpecJSON:       body.CostSpecJSON,
		MonthlyContractID:  body.MonthlyContractID,
		PluginID:           body.PluginID,
		PluginConfigJSON:   body.PluginConfigJSON,
		AllowLossyFailover: body.AllowLossyFailover,
		Enabled:            enabled,
	}, false)
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateRoute(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CostRevision       int64  `json:"cost_revision"`
		UpstreamModel      string `json:"upstream_model"`
		Priority           int    `json:"priority"`
		Weight             int    `json:"weight"`
		Zone               string `json:"zone"`
		CostSpecJSON       string `json:"cost_spec_json"`
		MonthlyContractID  string `json:"monthly_contract_id"`
		PluginID           string `json:"plugin_id"`
		PluginConfigJSON   string `json:"plugin_config_json"`
		AllowLossyFailover bool   `json:"allow_lossy_failover"`
		Enabled            *bool  `json:"enabled"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid route payload", "")
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	updated, err := s.publishRoute(r, domain.ModelRoute{
		ID:                 r.PathValue("id"),
		CostRevision:       body.CostRevision,
		UpstreamModel:      body.UpstreamModel,
		Priority:           body.Priority,
		Weight:             body.Weight,
		Zone:               body.Zone,
		CostSpecJSON:       body.CostSpecJSON,
		MonthlyContractID:  body.MonthlyContractID,
		PluginID:           body.PluginID,
		PluginConfigJSON:   body.PluginConfigJSON,
		AllowLossyFailover: body.AllowLossyFailover,
		Enabled:            enabled,
	}, true)
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminSetRouteEnabled(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled      *bool `json:"enabled"`
		CostRevision int64 `json:"cost_revision"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || body.Enabled == nil || body.CostRevision < 1 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "enabled and a positive cost_revision are required", "")
		return
	}

	ctx := r.Context()
	route, err := s.fullStore.GetRoute(ctx, r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if route.CostRevision != body.CostRevision {
		writeDomainError(w, "", domain.ErrConflict, "")
		return
	}
	if *body.Enabled {
		model, err := s.fullStore.GetModel(ctx, route.ModelID)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		route.Enabled = true
		if err := pricing.ValidateRouteForPublish(ctx, s.fullStore, model, route); err != nil {
			priceError(w, err)
			return
		}
	}
	updated, err := s.fullStore.SetRouteEnabled(ctx, route.ID, body.CostRevision, *body.Enabled, adminActor(r))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminDeleteRoute(w http.ResponseWriter, r *http.Request) {
	if err := s.fullStore.DeleteRoute(r.Context(), r.PathValue("id")); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
