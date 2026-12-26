package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/pricingsync"
)

type referenceCatalogRow struct {
	ModelID                   string                        `json:"model_id,omitempty"`
	DisplayName               string                        `json:"display_name,omitempty"`
	Modality                  string                        `json:"modality,omitempty"`
	Enabled                   *bool                         `json:"enabled,omitempty"`
	ReferenceModel            string                        `json:"reference_model,omitempty"`
	Vendor                    string                        `json:"vendor,omitempty"`
	SourceID                  string                        `json:"source_id,omitempty"`
	SourceLabel               string                        `json:"source_label,omitempty"`
	VersionID                 string                        `json:"version_id,omitempty"`
	Currency                  domain.Currency               `json:"currency"`
	InputMicroPer1M           int64                         `json:"input_micro_per_1m"`
	OutputMicroPer1M          int64                         `json:"output_micro_per_1m"`
	CacheReadMicroPer1M       int64                         `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M      int64                         `json:"cache_write_micro_per_1m"`
	StorefrontInputMicro      *int64                        `json:"storefront_input_micro_per_1m,omitempty"`
	StorefrontOutputMicro     *int64                        `json:"storefront_output_micro_per_1m,omitempty"`
	StorefrontCacheReadMicro  *int64                        `json:"storefront_cache_read_micro_per_1m,omitempty"`
	StorefrontCacheWriteMicro *int64                        `json:"storefront_cache_write_micro_per_1m,omitempty"`
	PricingMode               string                        `json:"pricing_mode,omitempty"`
	MultiplierPPM             int64                         `json:"multiplier_ppm,omitempty"`
	Status                    string                        `json:"status"`
	LastSyncedAt              int64                         `json:"last_synced_at,omitempty"`
	ReferencePricing          *domain.ModelReferencePricing `json:"reference_pricing,omitempty"`
}

type referenceSyncSourceResult struct {
	SourceID           string                         `json:"source_id"`
	Changed            bool                           `json:"changed"`
	Applied            bool                           `json:"applied"`
	Tripped            bool                           `json:"tripped"`
	VersionID          string                         `json:"version_id,omitempty"`
	RecalculatedModels int                            `json:"recalculated_models,omitempty"`
	BreakerReason      string                         `json:"breaker_reason,omitempty"`
	BreakerAlerts      []domain.ReferenceBreakerAlert `json:"breaker_alerts,omitempty"`
	Error              string                         `json:"error,omitempty"`
}

func (s *Server) onReferenceActivated(ctx context.Context, sourceID, versionID string) {
	res, err := pricing.ReconcileFollowedModels(ctx, s.fullStore, domain.Actor{UserID: "system"}, sourceID, versionID, s.logger)
	if err != nil {
		s.logger.Error("reconcile followed models failed after reference activation",
			"source", sourceID,
			"version", versionID,
			"error", err,
		)
		return
	}
	if res.UpdatedModels > 0 || len(res.MarginAlerts) > 0 {
		s.logger.Info("reconciled followed models after reference activation",
			"source", sourceID,
			"version", versionID,
			"updated_models", res.UpdatedModels,
			"skipped_fixed", res.SkippedFixed,
			"unchanged", res.Unchanged,
			"margin_alerts", len(res.MarginAlerts),
		)
	}
}

func (s *Server) handleReferenceCatalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	scope := strings.ToLower(strings.TrimSpace(query.Get("scope")))
	switch scope {
	case "", "active", "site":
		scope = "active"
	case "all":
	default:
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}

	sources, err := s.loadAdminReferenceSources(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	trippedSources := make(map[string]bool, len(sources))
	autoSyncEnabled := len(sources) > 0
	fallbackActive := true
	for _, src := range sources {
		if !src.State.Enabled {
			autoSyncEnabled = false
		}
		if src.State.ActiveVersionID != "" {
			fallbackActive = false
		}
		if src.State.BreakerStatus == domain.BreakerStatusTripped {
			trippedSources[src.ID] = true
		}
	}

	resolver, err := pricing.LoadReferenceResolver(ctx, s.fullStore)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	catalog := resolver.Unified()
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	fx, fxErr := s.fullStore.LatestFX(ctx)
	if fxErr != nil && !errors.Is(fxErr, domain.ErrNotFound) {
		writeDomainError(w, "", fxErr, "")
		return
	}

	q := strings.ToLower(strings.TrimSpace(query.Get("q")))
	vendor := strings.ToLower(strings.TrimSpace(query.Get("vendor")))
	sourceFilter := strings.ToLower(strings.TrimSpace(query.Get("source")))
	offset, _ := strconv.Atoi(query.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	rawLimit := strings.TrimSpace(query.Get("limit"))
	limit := 0
	if rawLimit != "" {
		limit, _ = strconv.Atoi(rawLimit)
		if limit < 0 {
			limit = 0
		}
		if limit > 500 {
			limit = 500
		}
	}

	var rows []referenceCatalogRow
	total := 0
	if scope == "active" {
		rows, total, err = s.buildSiteReferenceCatalogRows(ctx, resolver, trippedSources, q, vendor, sourceFilter, offset, limit)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
	} else {
		filtered := catalog
		if sourceFilter != "" {
			filtered = make([]domain.UnifiedReferenceModel, 0, len(catalog))
			for _, m := range catalog {
				if strings.EqualFold(m.SourceID, sourceFilter) || strings.EqualFold(m.SourceLabel, sourceFilter) {
					filtered = append(filtered, m)
				}
			}
		}
		pageLimit := limit
		if pageLimit == 0 {
			pageLimit = 50
		}
		page, n := pricingsync.SearchReferenceCatalog(filtered, q, vendor, offset, pageLimit)
		total = n
		rows = make([]referenceCatalogRow, 0, len(page))
		for _, m := range page {
			status := m.SourceLabel
			if status == "" {
				status = "fallback"
			}
			if trippedSources[m.SourceID] {
				status = "breaker_tripped"
			}
			cur := m.Currency
			if cur == "" {
				cur = domain.USD
			}
			rows = append(rows, referenceCatalogRow{
				ReferenceModel:       m.ReferenceModel,
				Vendor:               m.Vendor,
				SourceID:             m.SourceID,
				SourceLabel:          m.SourceLabel,
				VersionID:            m.VersionID,
				Currency:             cur,
				InputMicroPer1M:      m.InputMicroPer1M,
				OutputMicroPer1M:     m.OutputMicroPer1M,
				CacheReadMicroPer1M:  m.CacheReadMicroPer1M,
				CacheWriteMicroPer1M: m.CacheWriteMicroPer1M,
				Status:               status,
			})
		}
	}

	payload := map[string]any{
		"scope":             scope,
		"rows":              rows,
		"total":             total,
		"offset":            offset,
		"sources":           sources,
		"auto_sync_enabled": autoSyncEnabled,
		"fallback_active":   fallbackActive,
		"base_currency":     cfg.BaseCurrency,
	}
	if limit > 0 {
		payload["limit"] = limit
	}
	if fxErr == nil && fx.RatePPM > 0 {
		payload["fx_rate_ppm"] = fx.RatePPM
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) buildSiteReferenceCatalogRows(
	ctx context.Context,
	resolver *pricing.ReferenceResolver,
	trippedSources map[string]bool,
	q, vendor, sourceFilter string,
	offset, limit int,
) ([]referenceCatalogRow, int, error) {
	catalog := resolver.Unified()
	models, err := s.fullStore.ListModels(ctx, false)
	if err != nil {
		return nil, 0, err
	}
	bindingsList, err := s.fullStore.ListModelReferencePricing(ctx)
	if err != nil {
		return nil, 0, err
	}
	bindings := make(map[string]domain.ModelReferencePricing, len(bindingsList))
	for _, b := range bindingsList {
		bindings[b.ModelID] = b
	}

	matchedRows := make([]referenceCatalogRow, 0, len(models))
	for _, m := range models {
		b, hasBinding := bindings[m.ID]
		if !hasBinding {
			b = domain.ModelReferencePricing{
				ModelID:       m.ID,
				PricingMode:   domain.ReferencePricingModeFixed,
				MultiplierPPM: domain.DefaultMultiplierPPM,
			}
		}
		var (
			ref domain.UnifiedReferenceModel
			ok  bool
		)
		if b.ReferenceModel != "" {
			ref, ok = resolver.Resolve(b)
		} else {
			ref, ok = pricingsync.MatchReferenceModel(m.ID, catalog)
		}

		if vendor != "" && !strings.EqualFold(ref.Vendor, vendor) {
			continue
		}
		if sourceFilter != "" && !strings.EqualFold(ref.SourceID, sourceFilter) && !strings.EqualFold(ref.SourceLabel, sourceFilter) {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(m.ID), q) &&
			!strings.Contains(strings.ToLower(m.DisplayName), q) &&
			!strings.Contains(strings.ToLower(ref.ReferenceModel), q) &&
			!strings.Contains(strings.ToLower(ref.Vendor), q) {
			continue
		}

		status := "fixed"
		if b.PricingMode == domain.ReferencePricingModeFollow {
			switch {
			case !ok:
				status = "unmatched"
			case trippedSources[ref.SourceID]:
				status = "breaker_tripped"
			default:
				status = "following"
			}
		} else if !ok {
			status = "unmatched"
		}

		enabled := m.Enabled
		inMicro := m.InputMicroPer1M
		outMicro := m.OutputMicroPer1M
		crMicro := m.CacheReadMicroPer1M
		cwMicro := m.CacheWriteMicroPer1M
		cur := ref.Currency
		if cur == "" {
			cur = domain.USD
		}
		bindingCopy := b
		row := referenceCatalogRow{
			ModelID:                   m.ID,
			DisplayName:               m.DisplayName,
			Modality:                  string(m.Modality),
			Enabled:                   &enabled,
			ReferenceModel:            ref.ReferenceModel,
			Vendor:                    ref.Vendor,
			SourceID:                  ref.SourceID,
			SourceLabel:               ref.SourceLabel,
			VersionID:                 ref.VersionID,
			Currency:                  cur,
			InputMicroPer1M:           ref.InputMicroPer1M,
			OutputMicroPer1M:          ref.OutputMicroPer1M,
			CacheReadMicroPer1M:       ref.CacheReadMicroPer1M,
			CacheWriteMicroPer1M:      ref.CacheWriteMicroPer1M,
			StorefrontInputMicro:      &inMicro,
			StorefrontOutputMicro:     &outMicro,
			StorefrontCacheReadMicro:  &crMicro,
			StorefrontCacheWriteMicro: &cwMicro,
			PricingMode:               b.PricingMode,
			MultiplierPPM:             b.MultiplierPPM,
			Status:                    status,
			LastSyncedAt:              b.LastSyncedAt,
			ReferencePricing:          &bindingCopy,
		}
		matchedRows = append(matchedRows, row)
	}

	total := len(matchedRows)
	if offset > total {
		offset = total
	}
	if limit > 0 {
		end := min(offset+limit, total)
		return matchedRows[offset:end], total, nil
	}
	return matchedRows[offset:], total, nil
}

func (s *Server) handleReferenceSync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceID string `json:"source_id,omitempty"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			writeDomainError(w, "", domain.ErrInvalidConfig, "")
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.DisallowUnknownFields()
			if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
				writeDomainError(w, "", domain.ErrInvalidConfig, "")
				return
			}
		}
	}

	ctx := r.Context()
	actor := adminActor(r)
	sourceID := strings.TrimSpace(body.SourceID)
	var (
		rawResults []pricingsync.ReferenceRefreshResult
		err        error
	)
	if sourceID != "" {
		var single pricingsync.ReferenceRefreshResult
		single, err = s.pricingsync.RefreshReferenceDetailed(ctx, sourceID, s.logger, s.logReferenceIncrease, nil)
		if errors.Is(err, domain.ErrNotFound) {
			writeDomainError(w, "", err, "")
			return
		}
		rawResults = []pricingsync.ReferenceRefreshResult{single}
	} else {
		rawResults, _ = s.pricingsync.RefreshAllReferences(ctx, s.logger, s.logReferenceIncrease, nil)
	}

	anyApplied := false
	for _, res := range rawResults {
		if res.Status == "applied" {
			anyApplied = true
			break
		}
	}

	var rec pricing.ReconcileResult
	var recErr error
	if anyApplied {
		rec, recErr = pricing.ReconcileFollowedModels(ctx, s.fullStore, actor, sourceID, "", s.logger)
		if recErr != nil {
			s.logger.Error("reconcile followed models failed after manual sync", "error", recErr)
		}
	}

	out := make([]referenceSyncSourceResult, 0, len(rawResults))
	for _, res := range rawResults {
		applied := res.Status == "applied"
		tripped := res.BreakerTripped || res.Status == "tripped"
		verID := res.ActiveID
		if tripped {
			verID = res.PendingID
		}
		item := referenceSyncSourceResult{
			SourceID:      res.SourceID,
			Changed:       applied || tripped,
			Applied:       applied,
			Tripped:       tripped,
			VersionID:     verID,
			BreakerReason: res.BreakerReason,
			BreakerAlerts: res.BreakerAlerts,
			Error:         res.Error,
		}
		if applied && rec.UpdatedModels > 0 {
			item.RecalculatedModels = rec.UpdatedModels
		}
		out = append(out, item)
	}

	payload := map[string]any{
		"results":             out,
		"recalculated_models": rec.UpdatedModels,
	}
	if len(rec.MarginAlerts) > 0 {
		payload["margin_alerts"] = rec.MarginAlerts
	}
	if recErr != nil {
		payload["reconcile_error"] = recErr.Error()
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleReferenceAutoSync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeReferenceBody(w, r, &body) || body.Enabled == nil {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	if err := s.fullStore.SetAllReferenceSourcesEnabled(r.Context(), adminActor(r), *body.Enabled); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"enabled": *body.Enabled})
}

func (s *Server) handleReferenceRelease(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VersionID string `json:"version_id"`
		Reason    string `json:"reason"`
	}
	if !decodeReferenceBody(w, r, &body) {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	sourceID := r.PathValue("id")
	actor := adminActor(r)
	if err := s.fullStore.ReleaseReferenceBreaker(r.Context(), actor, sourceID, body.VersionID, body.Reason); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	rec, err := pricing.ReconcileFollowedModels(r.Context(), s.fullStore, actor, sourceID, body.VersionID, s.logger)
	payload := map[string]any{
		"source_id":           sourceID,
		"version_id":          body.VersionID,
		"breaker_status":      domain.BreakerStatusNormal,
		"recalculated_models": rec.UpdatedModels,
	}
	if len(rec.MarginAlerts) > 0 {
		payload["margin_alerts"] = rec.MarginAlerts
	}
	if err != nil {
		s.logger.Error("reconcile followed models failed after breaker release", "source", sourceID, "version", body.VersionID, "error", err)
		payload["reconcile_error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleReferenceDismiss(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VersionID string `json:"version_id"`
		Reason    string `json:"reason"`
	}
	if !decodeReferenceBody(w, r, &body) {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	sourceID := r.PathValue("id")
	if err := s.fullStore.DismissReferenceBreaker(r.Context(), adminActor(r), sourceID, body.VersionID, body.Reason); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"source_id":           sourceID,
		"version_id":          body.VersionID,
		"breaker_status":      domain.BreakerStatusNormal,
		"recalculated_models": 0,
	})
}

func (s *Server) handleReferenceMatch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	modelID := strings.TrimSpace(query.Get("model_id"))
	q := strings.TrimSpace(query.Get("q"))
	vendor := strings.TrimSpace(query.Get("vendor"))
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	catalog, err := pricingsync.ResolveUnifiedCatalog(r.Context(), s.fullStore)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	var recommended *domain.UnifiedReferenceModel
	if modelID != "" {
		if m, ok := pricingsync.MatchReferenceModel(modelID, catalog); ok {
			copyM := m
			recommended = &copyM
		}
	}

	var candidates []domain.UnifiedReferenceModel
	if q != "" || vendor != "" {
		candidates, _ = pricingsync.SearchReferenceCatalog(catalog, q, vendor, 0, limit)
	} else if modelID != "" {
		searchKey := modelID
		if idx := strings.LastIndexByte(searchKey, '/'); idx >= 0 && idx+1 < len(searchKey) {
			searchKey = searchKey[idx+1:]
		}
		candidates, _ = pricingsync.SearchReferenceCatalog(catalog, searchKey, "", 0, limit)
		if len(candidates) == 0 && recommended != nil {
			candidates, _ = pricingsync.SearchReferenceCatalog(catalog, "", recommended.Vendor, 0, limit)
		}
	} else {
		candidates, _ = pricingsync.SearchReferenceCatalog(catalog, "", "", 0, limit)
	}

	if recommended != nil {
		dedup := make([]domain.UnifiedReferenceModel, 0, len(candidates)+1)
		dedup = append(dedup, *recommended)
		for _, c := range candidates {
			if strings.EqualFold(c.ReferenceModel, recommended.ReferenceModel) && c.SourceID == recommended.SourceID {
				continue
			}
			dedup = append(dedup, c)
			if len(dedup) >= limit {
				break
			}
		}
		candidates = dedup
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"model_id":    modelID,
		"recommended": recommended,
		"candidates":  candidates,
	})
}
