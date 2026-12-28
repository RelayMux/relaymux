package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const modelReferencePricingColumns = `model_id, pricing_mode, reference_model, reference_source,
	multiplier_ppm, resolved_source, resolved_version_id, last_synced_at, updated_at`

func scanModelReferencePricing(row rowScanner) (domain.ModelReferencePricing, error) {
	var p domain.ModelReferencePricing
	err := row.Scan(
		&p.ModelID, &p.PricingMode, &p.ReferenceModel, &p.ReferenceSource,
		&p.MultiplierPPM, &p.ResolvedSource, &p.ResolvedVersionID, &p.LastSyncedAt, &p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return p, domain.ErrNotFound
	}
	return p, err
}

func normalizeModelReferencePricing(p domain.ModelReferencePricing) (domain.ModelReferencePricing, error) {
	p.ModelID = strings.TrimSpace(p.ModelID)
	if p.ModelID == "" || strings.ContainsAny(p.ModelID, " \t\r\n") {
		return p, fmt.Errorf("%w: invalid model_id for reference pricing", domain.ErrInvalidConfig)
	}
	p.PricingMode = strings.TrimSpace(p.PricingMode)
	if p.PricingMode == "" {
		p.PricingMode = domain.ReferencePricingModeFixed
	}
	switch p.PricingMode {
	case domain.ReferencePricingModeFixed:
		if p.MultiplierPPM == 0 {
			p.MultiplierPPM = domain.DefaultMultiplierPPM
		}
		if p.MultiplierPPM < 0 {
			return p, fmt.Errorf("%w: multiplier_ppm must be positive", domain.ErrInvalidConfig)
		}
	case domain.ReferencePricingModeFollow:
		if p.MultiplierPPM <= 0 {
			return p, fmt.Errorf("%w: follow_reference requires multiplier_ppm > 0", domain.ErrInvalidConfig)
		}
		p.ReferenceModel = strings.TrimSpace(p.ReferenceModel)
		if p.ReferenceModel == "" {
			return p, fmt.Errorf("%w: follow_reference requires reference_model", domain.ErrInvalidConfig)
		}
	default:
		return p, fmt.Errorf("%w: invalid pricing_mode %q", domain.ErrInvalidConfig, p.PricingMode)
	}
	p.ReferenceSource = strings.TrimSpace(p.ReferenceSource)
	p.ResolvedSource = strings.TrimSpace(p.ResolvedSource)
	p.ResolvedVersionID = strings.TrimSpace(p.ResolvedVersionID)
	return p, nil
}

// GetModelReferencePricing returns the reference pricing binding for one model.
func (s *Store) GetModelReferencePricing(ctx context.Context, modelID string) (domain.ModelReferencePricing, error) {
	return s.getModelReferencePricingFrom(ctx, s.db, strings.TrimSpace(modelID))
}

func (s *Store) getModelReferencePricingFrom(ctx context.Context, db rowReader, modelID string) (domain.ModelReferencePricing, error) {
	q := s.rebind(`SELECT ` + modelReferencePricingColumns + ` FROM model_reference_pricing WHERE model_id = ?`)
	return scanModelReferencePricing(db.QueryRowContext(ctx, q, modelID))
}

// ListModelReferencePricing returns all model reference pricing bindings ordered by model_id.
func (s *Store) ListModelReferencePricing(ctx context.Context) ([]domain.ModelReferencePricing, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+modelReferencePricingColumns+` FROM model_reference_pricing ORDER BY model_id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ModelReferencePricing{}
	for rows.Next() {
		p, err := scanModelReferencePricing(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpsertModelReferencePricing atomically inserts or updates a model's reference pricing binding.
func (s *Store) UpsertModelReferencePricing(ctx context.Context, p domain.ModelReferencePricing) (domain.ModelReferencePricing, error) {
	p, err := normalizeModelReferencePricing(p)
	if err != nil {
		return domain.ModelReferencePricing{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ModelReferencePricing{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.upsertModelReferencePricingTx(ctx, tx, &p, time.Now().UTC().Unix()); err != nil {
		return domain.ModelReferencePricing{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ModelReferencePricing{}, err
	}
	return p, nil
}

func (s *Store) upsertModelReferencePricingTx(ctx context.Context, tx *sql.Tx, p *domain.ModelReferencePricing, nowUnix int64) error {
	p.UpdatedAt = nowUnix
	q := s.rebind(`INSERT INTO model_reference_pricing (
		model_id, pricing_mode, reference_model, reference_source,
		multiplier_ppm, resolved_source, resolved_version_id, last_synced_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT (model_id) DO UPDATE SET
		pricing_mode = excluded.pricing_mode,
		reference_model = excluded.reference_model,
		reference_source = excluded.reference_source,
		multiplier_ppm = excluded.multiplier_ppm,
		resolved_source = excluded.resolved_source,
		resolved_version_id = excluded.resolved_version_id,
		last_synced_at = excluded.last_synced_at,
		updated_at = excluded.updated_at`)
	_, err := tx.ExecContext(ctx, q,
		p.ModelID, p.PricingMode, p.ReferenceModel, p.ReferenceSource,
		p.MultiplierPPM, p.ResolvedSource, p.ResolvedVersionID, p.LastSyncedAt, p.UpdatedAt,
	)
	return classifyDBErr(err)
}

// UpsertModelWithReferencePricing saves a model and its optional reference pricing
// binding in a single ledger-fenced transaction and invalidates hotModel on commit.
func (s *Store) UpsertModelWithReferencePricing(ctx context.Context, m domain.Model, ref *domain.ModelReferencePricing) (domain.Model, domain.ModelReferencePricing, error) {
	m.ID = strings.TrimSpace(m.ID)
	if m.ID == "" || strings.ContainsAny(m.ID, " \t\r\n") {
		return domain.Model{}, domain.ModelReferencePricing{}, fmt.Errorf("%w: invalid model id", domain.ErrInvalidConfig)
	}
	if m.DisplayName == "" {
		m.DisplayName = m.ID
	}
	if m.Modality == "" {
		m.Modality = domain.ModalityLLM
	}
	if m.AccessMode == "" {
		m.AccessMode = domain.AccessPublic
	}
	if m.RoutingStrategy == "" {
		m.RoutingStrategy = domain.RoutingFailover
	}
	if m.StickyTTLSec < 60 {
		m.StickyTTLSec = 1800
	}
	if m.BillingMode == "" {
		m.BillingMode = domain.BillingPerToken
	}
	if m.RetailSpecJSON == "" {
		m.RetailSpecJSON = "{}"
	}
	capsJSON, err := domain.NormalizeCapabilitiesJSON(m.CapabilitiesJSON)
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	m.CapabilitiesJSON = capsJSON
	if m.MinHoldMicro < 0 || m.InputMicroPer1M < 0 || m.OutputMicroPer1M < 0 || m.CacheReadMicroPer1M < 0 || m.CacheWriteMicroPer1M < 0 || m.FixedMicro < 0 {
		return domain.Model{}, domain.ModelReferencePricing{}, fmt.Errorf("%w: pricing micro values cannot be negative", domain.ErrInvalidConfig)
	}

	var normRef domain.ModelReferencePricing
	if ref != nil {
		candidate := *ref
		if candidate.ModelID == "" {
			candidate.ModelID = m.ID
		}
		if candidate.ModelID != m.ID {
			return domain.Model{}, domain.ModelReferencePricing{}, fmt.Errorf("%w: reference pricing model_id mismatch", domain.ErrInvalidConfig)
		}
		normRef, err = normalizeModelReferencePricing(candidate)
		if err != nil {
			return domain.Model{}, domain.ModelReferencePricing{}, err
		}
	}

	tpJSON, err := domain.NormalizeTrafficPolicyJSON(m.TrafficPolicyJSON)
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	m.TrafficPolicyJSON = tpJSON

	now := time.Now().UTC()
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	defer func() { _ = tx.Rollback() }()

	q := s.rebind(`
		INSERT INTO models (
			id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
			billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
			fixed_micro, min_hold_micro, retail_spec_json, capabilities_json, traffic_policy_json, visible_in_storefront, enabled, sort_order, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			display_name = excluded.display_name, modality = excluded.modality, access_mode = excluded.access_mode,
			routing_strategy = excluded.routing_strategy, sticky_enabled = excluded.sticky_enabled, sticky_ttl_sec = excluded.sticky_ttl_sec,
			billing_mode = excluded.billing_mode, input_micro_per_1m = excluded.input_micro_per_1m, output_micro_per_1m = excluded.output_micro_per_1m,
			cache_read_micro_per_1m = excluded.cache_read_micro_per_1m, cache_write_micro_per_1m = excluded.cache_write_micro_per_1m,
			fixed_micro = excluded.fixed_micro, min_hold_micro = excluded.min_hold_micro, retail_spec_json = excluded.retail_spec_json,
			capabilities_json = excluded.capabilities_json, traffic_policy_json = excluded.traffic_policy_json,
			retail_revision = models.retail_revision + 1, visible_in_storefront = excluded.visible_in_storefront,
			enabled = excluded.enabled, sort_order = excluded.sort_order, updated_at = excluded.updated_at
		WHERE models.retail_revision = ?
	`)
	result, err := tx.ExecContext(ctx, q,
		m.ID, m.DisplayName, string(m.Modality), string(m.AccessMode), string(m.RoutingStrategy),
		m.StickyEnabled, m.StickyTTLSec, string(m.BillingMode), m.InputMicroPer1M, m.OutputMicroPer1M,
		m.CacheReadMicroPer1M, m.CacheWriteMicroPer1M, m.FixedMicro, m.MinHoldMicro, m.RetailSpecJSON,
		m.CapabilitiesJSON, m.TrafficPolicyJSON, m.VisibleInStorefront, m.Enabled, m.SortOrder, s.nowParam(now), s.nowParam(now), m.RetailRevision,
	)
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, classifyDBErr(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	if n != 1 {
		return domain.Model{}, domain.ModelReferencePricing{}, domain.ErrConflict
	}
	if !m.VisibleInStorefront || !m.Enabled {
		if err := s.withdrawStatusModel(ctx, tx, m.ID); err != nil {
			return domain.Model{}, domain.ModelReferencePricing{}, err
		}
	}
	if ref != nil {
		if err := s.upsertModelReferencePricingTx(ctx, tx, &normRef, now.Unix()); err != nil {
			return domain.Model{}, domain.ModelReferencePricing{}, err
		}
	} else {
		normRef, err = s.getModelReferencePricingFrom(ctx, tx, m.ID)
		if errors.Is(err, domain.ErrNotFound) {
			normRef = domain.ModelReferencePricing{
				ModelID:       m.ID,
				PricingMode:   domain.ReferencePricingModeFixed,
				MultiplierPPM: domain.DefaultMultiplierPPM,
			}
			err = nil
		}
		if err != nil {
			return domain.Model{}, domain.ModelReferencePricing{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	s.invalidateHot(hotModel, hotTierTrafficCeilings)
	saved, err := s.GetModel(ctx, m.ID)
	if err != nil {
		return domain.Model{}, domain.ModelReferencePricing{}, err
	}
	return saved, normRef, nil
}

// FollowedModelPriceUpdate specifies a recalculated retail price update for a
// model bound in follow_reference mode.
type FollowedModelPriceUpdate struct {
	ModelID              string
	RetailRevision       int64
	InputMicroPer1M      int64
	OutputMicroPer1M     int64
	CacheReadMicroPer1M  int64
	CacheWriteMicroPer1M int64
	ResolvedSource       string
	ResolvedVersionID    string
}

// ApplyFollowedModelPrices atomically applies recalculated micro-unit prices
// only to models in follow_reference mode matching their expected retail_revision.
// Targeting any fixed or missing model aborts the entire transaction with ErrConflict.
func (s *Store) ApplyFollowedModelPrices(ctx context.Context, actor domain.Actor, updates []FollowedModelPriceUpdate) (int, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	for _, u := range updates {
		if strings.TrimSpace(u.ModelID) == "" {
			return 0, fmt.Errorf("%w: model_id is required", domain.ErrInvalidConfig)
		}
		if u.InputMicroPer1M < 0 || u.OutputMicroPer1M < 0 || u.CacheReadMicroPer1M < 0 || u.CacheWriteMicroPer1M < 0 {
			return 0, fmt.Errorf("%w: pricing micro values cannot be negative", domain.ErrInvalidConfig)
		}
	}
	now := time.Now().UTC()
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	updateModelQ := s.rebind(`
		UPDATE models
		SET input_micro_per_1m = ?, output_micro_per_1m = ?,
		    cache_read_micro_per_1m = ?, cache_write_micro_per_1m = ?,
		    retail_revision = retail_revision + 1, updated_at = ?
		WHERE id = ? AND retail_revision = ?
		  AND EXISTS (
		      SELECT 1 FROM model_reference_pricing p
		      WHERE p.model_id = models.id AND p.pricing_mode = ?
		  )
	`)
	updateRefQ := s.rebind(`
		UPDATE model_reference_pricing
		SET resolved_source = ?, resolved_version_id = ?, last_synced_at = ?, updated_at = ?
		WHERE model_id = ? AND pricing_mode = ?
	`)
	for _, u := range updates {
		res, err := tx.ExecContext(ctx, updateModelQ,
			u.InputMicroPer1M, u.OutputMicroPer1M, u.CacheReadMicroPer1M, u.CacheWriteMicroPer1M,
			s.nowParam(now), u.ModelID, u.RetailRevision, domain.ReferencePricingModeFollow,
		)
		if err != nil {
			return 0, classifyDBErr(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n != 1 {
			return 0, fmt.Errorf("%w: model %q is not follow_reference or retail_revision changed", domain.ErrConflict, u.ModelID)
		}
		refRes, err := tx.ExecContext(ctx, updateRefQ,
			strings.TrimSpace(u.ResolvedSource), strings.TrimSpace(u.ResolvedVersionID),
			now.Unix(), now.Unix(), u.ModelID, domain.ReferencePricingModeFollow,
		)
		if err := referenceAffected(refRes, err, domain.ErrConflict); err != nil {
			return 0, err
		}
		if err := s.audit(ctx, tx, actor, "model.reference_price_recalculated", u.ModelID, map[string]any{
			"previous_revision":        u.RetailRevision,
			"next_revision":            u.RetailRevision + 1,
			"input_micro_per_1m":       u.InputMicroPer1M,
			"output_micro_per_1m":      u.OutputMicroPer1M,
			"cache_read_micro_per_1m":  u.CacheReadMicroPer1M,
			"cache_write_micro_per_1m": u.CacheWriteMicroPer1M,
			"resolved_source":          strings.TrimSpace(u.ResolvedSource),
			"resolved_version_id":      strings.TrimSpace(u.ResolvedVersionID),
		}); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.invalidateHot(hotModel)
	return len(updates), nil
}
