package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ListRoutesForProvider lists all routes referencing a specific provider.
func (s *Store) ListRoutesForProvider(ctx context.Context, providerID string) ([]domain.ModelRoute, error) {
	q := s.rebind(`
		SELECT id, model_id, provider_id, upstream_model, priority, weight, zone,
		       cost_spec_json, allow_lossy_failover, enabled, created_at, updated_at, cost_revision
		FROM model_routes
		WHERE provider_id = ?
		ORDER BY model_id ASC, priority ASC, id ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(providerID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ModelRoute{}
	for rows.Next() {
		var r domain.ModelRoute
		var ca, ua any
		if err := rows.Scan(
			&r.ID, &r.ModelID, &r.ProviderID, &r.UpstreamModel, &r.Priority, &r.Weight, &r.Zone,
			&r.CostSpecJSON, &r.AllowLossyFailover, &r.Enabled, &ca, &ua, &r.CostRevision,
		); err != nil {
			return nil, err
		}
		r.CreatedAt = parseSQLTime(ca)
		r.UpdatedAt = parseSQLTime(ua)
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpdateProviderPricingSync updates a provider's pricing_sync_json payload.
func (s *Store) UpdateProviderPricingSync(ctx context.Context, providerID, syncJSON string) error {
	if !json.Valid([]byte(syncJSON)) {
		return fmt.Errorf("%w: pricing_sync_json must be valid JSON", domain.ErrInvalidConfig)
	}
	q := s.rebind(`UPDATE providers SET pricing_sync_json = ?, updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, syncJSON, s.nowParam(time.Now().UTC()), strings.TrimSpace(providerID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return nil
}

// RouteCostPatch defines a single revision-checked route cost update applied during pricing sync.
type RouteCostPatch struct {
	RouteID      string
	CostRevision int64
	CostSpecJSON string
}

// ApplySyncedRoutes atomically applies revision-checked route cost patches and records an audit entry.
func (s *Store) ApplySyncedRoutes(ctx context.Context, actor domain.Actor, providerID string, patches []RouteCostPatch, syncJSON string) (int, error) {
	if len(patches) == 0 {
		return 0, fmt.Errorf("%w: at least one route update is required", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := s.nowParam(time.Now().UTC())
	applied := make([]map[string]any, 0, len(patches))
	for _, p := range patches {
		res, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE model_routes
			SET cost_revision = cost_revision + 1, cost_spec_json = ?, updated_at = ?
			WHERE id = ? AND provider_id = ? AND cost_revision = ?
		`), p.CostSpecJSON, now, p.RouteID, providerID, p.CostRevision)
		if err != nil {
			return 0, classifyDBErr(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n != 1 {
			return 0, domain.ErrConflict
		}
		applied = append(applied, map[string]any{
			"route_id":          p.RouteID,
			"previous_revision": p.CostRevision,
			"next_revision":     p.CostRevision + 1,
		})
	}
	if strings.TrimSpace(syncJSON) != "" && json.Valid([]byte(syncJSON)) {
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE providers SET pricing_sync_json = ?, updated_at = ? WHERE id = ?`), syncJSON, now, providerID); err != nil {
			return 0, err
		}
	}
	if err := s.audit(ctx, tx, actor, "pricing_sync.apply", providerID, map[string]any{
		"applied_count": len(applied),
		"routes":        applied,
	}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return len(applied), nil
}
