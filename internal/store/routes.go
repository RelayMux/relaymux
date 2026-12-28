package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CreateRoute(ctx context.Context, r domain.ModelRoute) (domain.ModelRoute, error) {
	return s.PublishRoute(ctx, r, domain.Actor{UserID: "system"}, false)
}

func (s *Store) UpdateRoute(ctx context.Context, r domain.ModelRoute) (domain.ModelRoute, error) {
	return s.PublishRoute(ctx, r, domain.Actor{UserID: "system"}, true)
}

func (s *Store) PublishRoute(ctx context.Context, r domain.ModelRoute, a domain.Actor, update bool) (domain.ModelRoute, error) {
	return s.publishRoute(ctx, r, a, update, nil)
}

func (s *Store) PublishRevision(ctx context.Context, r domain.ModelRoute, a domain.Actor, binding RevisionBinding) (domain.ModelRoute, error) {
	return s.publishRoute(ctx, r, a, r.ID != "", &binding)
}

func (s *Store) publishRoute(ctx context.Context, r domain.ModelRoute, a domain.Actor, update bool, binding *RevisionBinding) (domain.ModelRoute, error) {
	if update {
		prev, err := s.GetRoute(ctx, r.ID)
		if err != nil {
			return domain.ModelRoute{}, err
		}
		if r.CostRevision != prev.CostRevision {
			return domain.ModelRoute{}, domain.ErrConflict
		}
		r.ProviderID, r.ModelID = prev.ProviderID, prev.ModelID
	}
	r.ModelID = strings.TrimSpace(r.ModelID)
	r.ProviderID = strings.TrimSpace(r.ProviderID)
	r.UpstreamModel = strings.TrimSpace(r.UpstreamModel)
	r.Zone = strings.ToLower(strings.TrimSpace(r.Zone))
	if r.ModelID == "" || r.ProviderID == "" || r.UpstreamModel == "" {
		return domain.ModelRoute{}, fmt.Errorf("%w: model_id, provider_id, and upstream_model are required", domain.ErrInvalidConfig)
	}
	if r.ID == "" {
		r.ID = newID("rte")
	}
	if r.Priority < 0 {
		r.Priority = 10
	}
	if r.Weight <= 0 {
		r.Weight = 100
	}
	if r.CostSpecJSON == "" {
		r.CostSpecJSON = "{}"
	}
	r.MonthlyContractID = strings.TrimSpace(r.MonthlyContractID)
	r.PluginID = strings.TrimSpace(r.PluginID)
	if strings.TrimSpace(r.PluginConfigJSON) == "" {
		r.PluginConfigJSON = "{}"
	}
	if r.DrainState == "" {
		r.DrainState = domain.RouteDrainActive
	}
	now := time.Now().UTC()

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.ModelRoute{}, err
	}
	defer tx.Rollback()
	if binding == nil {
		if err := s.requireManualRouteProvider(ctx, tx, r.ProviderID); err != nil {
			return domain.ModelRoute{}, err
		}
	}
	if update {
		result, err := tx.ExecContext(ctx, s.rebind(`UPDATE model_routes
   SET cost_revision=cost_revision+1, upstream_model=?, priority=?, weight=?, zone=?, cost_spec_json=?, monthly_contract_id=?,
       plugin_id=?, plugin_config_json=?, allow_lossy_failover=?, drain_state=?, enabled=?, updated_at=?
   WHERE id=? AND cost_revision=?`), r.UpstreamModel, r.Priority, r.Weight, r.Zone, r.CostSpecJSON, r.MonthlyContractID,
			r.PluginID, r.PluginConfigJSON, r.AllowLossyFailover, string(r.DrainState), r.Enabled, s.nowParam(now), r.ID, r.CostRevision)
		if err != nil {
			return domain.ModelRoute{}, classifyDBErr(err)
		}
		n, err := result.RowsAffected()
		if err != nil {
			return domain.ModelRoute{}, err
		}
		if n != 1 {
			return domain.ModelRoute{}, domain.ErrConflict
		}
	} else {
		_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO model_routes (
 id, model_id, provider_id, upstream_model, priority, weight, zone,
 cost_spec_json, plugin_id, plugin_config_json, allow_lossy_failover, drain_state, enabled, created_at, updated_at, monthly_contract_id
 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			r.ID, r.ModelID, r.ProviderID, r.UpstreamModel, r.Priority, r.Weight, r.Zone,
			r.CostSpecJSON, r.PluginID, r.PluginConfigJSON, r.AllowLossyFailover, string(r.DrainState), r.Enabled, s.nowParam(now), s.nowParam(now), r.MonthlyContractID)
		if err != nil {
			return domain.ModelRoute{}, classifyDBErr(err)
		}
	}
	if err := s.syncMonthlyContract(ctx, tx, r, now); err != nil {
		return domain.ModelRoute{}, err
	}
	if binding != nil {
		if err = s.activateRevision(ctx, tx, a, r, *binding); err != nil {
			return domain.ModelRoute{}, err
		}
	}
	if err = s.audit(ctx, tx, a, "route.publish", r.ID, map[string]any{"model_id": r.ModelID, "allow_lossy_failover": r.AllowLossyFailover, "cost_revision": r.CostRevision + 1}); err != nil {
		return domain.ModelRoute{}, err
	}
	if err = tx.Commit(); err != nil {
		return domain.ModelRoute{}, err
	}
	s.invalidateHot(hotRoutes, hotComputeRouteSet)
	return s.GetRoute(ctx, r.ID)
}

func (s *Store) requireManualRouteProvider(ctx context.Context, tx *sql.Tx, providerID string) error {
	var managed int
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_deployments WHERE published_provider_id=?`), providerID).Scan(&managed); err != nil {
		return err
	}
	if managed > 0 {
		return domain.ErrConflict
	}
	return nil
}

func (s *Store) SetRouteEnabled(ctx context.Context, id string, costRevision int64, enabled bool, actor domain.Actor) (domain.ModelRoute, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.ModelRoute{}, err
	}
	defer tx.Rollback()

	route, err := s.getRouteFrom(ctx, tx, id)
	if err != nil {
		return domain.ModelRoute{}, err
	}
	if route.CostRevision != costRevision {
		return domain.ModelRoute{}, domain.ErrConflict
	}
	if err := s.requireManualRouteProvider(ctx, tx, route.ProviderID); err != nil {
		return domain.ModelRoute{}, err
	}
	now := time.Now().UTC()
	result, err := tx.ExecContext(ctx, s.rebind(`UPDATE model_routes
		SET enabled=?, cost_revision=cost_revision+1, updated_at=? WHERE id=? AND cost_revision=?`),
		enabled, s.nowParam(now), route.ID, costRevision)
	if err != nil {
		return domain.ModelRoute{}, classifyDBErr(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return domain.ModelRoute{}, err
	}
	if n != 1 {
		return domain.ModelRoute{}, domain.ErrConflict
	}
	route, err = s.getRouteFrom(ctx, tx, route.ID)
	if err != nil {
		return domain.ModelRoute{}, err
	}
	if err := s.syncMonthlyContract(ctx, tx, route, now); err != nil {
		return domain.ModelRoute{}, err
	}
	if err := s.audit(ctx, tx, actor, "route.set_enabled", route.ID, map[string]any{
		"model_id": route.ModelID, "enabled": route.Enabled, "cost_revision": route.CostRevision,
	}); err != nil {
		return domain.ModelRoute{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ModelRoute{}, err
	}
	s.invalidateHot(hotRoutes)
	return route, nil
}

func (s *Store) DeleteRoute(ctx context.Context, id string) error {
	q := s.rebind(`DELETE FROM model_routes WHERE id = ? AND NOT EXISTS (SELECT 1 FROM compute_deployments WHERE published_route_id=model_routes.id)`)
	if err := s.deleteCatalogWithMonthly(ctx, q, strings.TrimSpace(id), nil); err != nil {
		return err
	}
	s.invalidateHot(hotRoutes)
	return nil
}

func (s *Store) GetRoute(ctx context.Context, id string) (domain.ModelRoute, error) {
	return s.getRouteFrom(ctx, s.db, id)
}

func (s *Store) getRouteFrom(ctx context.Context, db rowReader, id string) (domain.ModelRoute, error) {
	q := s.rebind(`
		SELECT id, model_id, provider_id, upstream_model, priority, weight, zone,
		       cost_spec_json, plugin_id, plugin_config_json, allow_lossy_failover, drain_state, enabled, created_at, updated_at, cost_revision, monthly_contract_id
		FROM model_routes WHERE id = ?
	`)
	r, err := scanModelRoute(db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return domain.ModelRoute{}, domain.ErrNotFound
	}
	return r, err
}

func scanModelRoute(row rowScanner) (r domain.ModelRoute, err error) {
	var drainState string
	var ca, ua any
	if err = row.Scan(
		&r.ID, &r.ModelID, &r.ProviderID, &r.UpstreamModel, &r.Priority, &r.Weight, &r.Zone,
		&r.CostSpecJSON, &r.PluginID, &r.PluginConfigJSON, &r.AllowLossyFailover, &drainState, &r.Enabled, &ca, &ua, &r.CostRevision, &r.MonthlyContractID,
	); err != nil {
		return domain.ModelRoute{}, err
	}
	r.DrainState = domain.RouteDrainState(drainState)
	if r.DrainState == "" {
		r.DrainState = domain.RouteDrainActive
	}
	r.CreatedAt = parseSQLTime(ca)
	r.UpdatedAt = parseSQLTime(ua)
	return r, nil
}

// ListAllRoutes reads the catalog without joining provider credentials.
func (s *Store) ListAllRoutes(ctx context.Context) ([]domain.ModelRoute, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, model_id, provider_id, upstream_model, priority, weight, zone,
		       cost_spec_json, plugin_id, plugin_config_json, allow_lossy_failover, drain_state, enabled, created_at, updated_at, cost_revision, monthly_contract_id
		FROM model_routes ORDER BY model_id ASC, priority ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.ModelRoute{}
	for rows.Next() {
		r, err := scanModelRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListRoutesForModel(ctx context.Context, modelID string, includeSecrets bool) ([]domain.RouteWithProvider, error) {
	modelID = strings.TrimSpace(modelID)
	return readHotConfig(ctx, s.hot, hotRoutes, hotKey{id: modelID, option: includeSecrets}, cloneHotRoutes, func() ([]domain.RouteWithProvider, error) {
		return s.listRoutesForModel(ctx, modelID, includeSecrets)
	})
}

func (s *Store) listRoutesForModel(ctx context.Context, modelID string, includeSecrets bool) ([]domain.RouteWithProvider, error) {
	q := s.rebind(`
		SELECT r.id, r.model_id, r.provider_id, r.upstream_model, r.priority, r.weight, r.zone,
		       r.cost_spec_json, r.plugin_id, r.plugin_config_json, r.allow_lossy_failover, r.drain_state, r.enabled, r.created_at, r.updated_at, r.cost_revision, r.monthly_contract_id,
		       p.id, p.name, p.protocol_type, p.base_url, p.api_key_enc, p.extra_headers_json,
		       p.egress_mode, p.proxy_id, p.timeout_ms, p.max_concurrency, p.rpm_limit, p.tpm_limit, p.max_queue_wait_ms, p.max_queue_depth, p.health_status,
		       p.circuit_open_until, p.last_error, p.enabled, p.created_at, p.updated_at, p.outbound_profile_json, p.auth_config_enc,
		       ` + providerGateSQL("p") + `
		FROM model_routes r
		JOIN providers p ON p.id = r.provider_id
		WHERE r.model_id = ?
		ORDER BY r.priority ASC, r.id ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(modelID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.RouteWithProvider{}
	for rows.Next() {
		var (
			r             domain.ModelRoute
			p             domain.Provider
			drainState    string
			rca, rua      any
			protoType     string
			keyEnc        string
			headersRaw    string
			egressMode    string
			proxyID       sql.NullString
			pcu, pca, pua any
			profile, auth string
			gate          providerGateScan
		)
		if err := rows.Scan(append([]any{
			&r.ID, &r.ModelID, &r.ProviderID, &r.UpstreamModel, &r.Priority, &r.Weight, &r.Zone,
			&r.CostSpecJSON, &r.PluginID, &r.PluginConfigJSON, &r.AllowLossyFailover, &drainState, &r.Enabled, &rca, &rua, &r.CostRevision, &r.MonthlyContractID,
			&p.ID, &p.Name, &protoType, &p.BaseURL, &keyEnc, &headersRaw,
			&egressMode, &proxyID, &p.TimeoutMs, &p.MaxConcurrency, &p.RPMLimit, &p.TPMLimit, &p.MaxQueueWaitMs, &p.MaxQueueDepth, &p.HealthStatus,
			&pcu, &p.LastError, &p.Enabled, &pca, &pua, &profile, &auth,
		}, gate.targets()...)...); err != nil {
			return nil, err
		}
		gate.apply(&p)
		r.DrainState = domain.RouteDrainState(drainState)
		if r.DrainState == "" {
			r.DrainState = domain.RouteDrainActive
		}
		r.CreatedAt = parseSQLTime(rca)
		r.UpdatedAt = parseSQLTime(rua)
		p.ProtocolType = domain.ProtocolType(protoType)
		p.EgressMode = domain.EgressMode(egressMode)
		p.ExtraHeaders = unmarshalStringMap(headersRaw)
		p.HasAPIKey = keyEnc != ""
		if includeSecrets && keyEnc != "" {
			plain, err := s.decryptSecret(keyEnc)
			if err != nil {
				return nil, err
			}
			p.APIKey = plain
		}
		if proxyID.Valid && proxyID.String != "" {
			v := proxyID.String
			p.ProxyID = &v
		}
		p.CircuitOpenUntil = parseNullableSQLTime(pcu)
		p.CreatedAt = parseSQLTime(pca)
		p.UpdatedAt = parseSQLTime(pua)
		if err := s.decodeProviderOutbound(&p, profile, auth, includeSecrets); err != nil {
			return nil, err
		}
		out = append(out, domain.RouteWithProvider{Route: r, Provider: p})
	}
	return out, rows.Err()
}
