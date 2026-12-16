package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CreateProvider(ctx context.Context, p domain.Provider) (domain.Provider, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if p.Name == "" || p.BaseURL == "" || p.ProtocolType == "" {
		return domain.Provider{}, fmt.Errorf("%w: provider name, protocol_type, and base_url are required", domain.ErrInvalidConfig)
	}
	if p.ID == "" {
		p.ID = newID("prv")
	}
	if p.EgressMode == "" {
		p.EgressMode = domain.EgressDirect
	}
	if p.TimeoutMs <= 0 {
		p.TimeoutMs = 120_000
	}
	if p.MaxConcurrency <= 0 {
		p.MaxConcurrency = 20
	}
	if p.HealthStatus == "" {
		p.HealthStatus = "unknown"
	}
	if strings.TrimSpace(p.PricingSyncJSON) == "" {
		p.PricingSyncJSON = "{}"
	}
	encKey, err := s.encryptSecret(p.APIKey)
	if err != nil {
		return domain.Provider{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO providers (
			id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
			egress_mode, proxy_id, timeout_ms, max_concurrency, health_status,
			circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q,
		p.ID, p.Name, string(p.ProtocolType), p.BaseURL, encKey, marshalStringMap(p.ExtraHeaders),
		string(p.EgressMode), p.ProxyID, p.TimeoutMs, p.MaxConcurrency, p.HealthStatus,
		p.PricingSyncJSON, p.Enabled, s.nowParam(now), s.nowParam(now),
	); err != nil {
		return domain.Provider{}, classifyDBErr(err)
	}
	return s.GetProvider(ctx, p.ID, false)
}

func (s *Store) UpdateProvider(ctx context.Context, p domain.Provider, keepAPIKey bool) (domain.Provider, error) {
	existing, err := s.GetProvider(ctx, p.ID, true)
	if err != nil {
		return domain.Provider{}, err
	}
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if p.Name == "" || p.BaseURL == "" || p.ProtocolType == "" {
		return domain.Provider{}, fmt.Errorf("%w: provider name, protocol_type, and base_url are required", domain.ErrInvalidConfig)
	}
	if p.EgressMode == "" {
		p.EgressMode = domain.EgressDirect
	}
	if p.TimeoutMs <= 0 {
		p.TimeoutMs = 120_000
	}
	if p.MaxConcurrency <= 0 {
		p.MaxConcurrency = 20
	}
	apiKey := p.APIKey
	if keepAPIKey {
		apiKey = existing.APIKey
	}
	pricingSync := strings.TrimSpace(p.PricingSyncJSON)
	if pricingSync == "" {
		pricingSync = existing.PricingSyncJSON
	}
	if pricingSync == "" {
		pricingSync = "{}"
	}
	encKey, err := s.encryptSecret(apiKey)
	if err != nil {
		return domain.Provider{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE providers
		SET name = ?, protocol_type = ?, base_url = ?, api_key_enc = ?, extra_headers_json = ?,
		    egress_mode = ?, proxy_id = ?, timeout_ms = ?, max_concurrency = ?, pricing_sync_json = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`)
	if _, err := s.db.ExecContext(ctx, q,
		p.Name, string(p.ProtocolType), p.BaseURL, encKey, marshalStringMap(p.ExtraHeaders),
		string(p.EgressMode), p.ProxyID, p.TimeoutMs, p.MaxConcurrency, pricingSync, p.Enabled, s.nowParam(now), p.ID,
	); err != nil {
		return domain.Provider{}, classifyDBErr(err)
	}
	return s.GetProvider(ctx, p.ID, false)
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	q := s.rebind(`DELETE FROM providers WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, strings.TrimSpace(id))
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) GetProvider(ctx context.Context, id string, includeSecret bool) (domain.Provider, error) {
	q := s.rebind(`
		SELECT id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
		       egress_mode, proxy_id, timeout_ms, max_concurrency, health_status,
		       circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at
		FROM providers WHERE id = ?
	`)
	return s.scanProvider(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)), includeSecret)
}

func (s *Store) ListProviders(ctx context.Context, includeSecret bool) ([]domain.Provider, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
		       egress_mode, proxy_id, timeout_ms, max_concurrency, health_status,
		       circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at
		FROM providers ORDER BY name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Provider{}
	for rows.Next() {
		p, err := s.scanProvider(rows, includeSecret)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RecordProviderHealth(ctx context.Context, providerID, healthStatus, lastError string, circuitOpenUntil *time.Time) error {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE providers SET health_status = ?, last_error = ?, circuit_open_until = ?, updated_at = ? WHERE id = ?`)
	_, err := s.db.ExecContext(ctx, q, healthStatus, lastError, s.nullableTimeParam(circuitOpenUntil), s.nowParam(now), providerID)
	return err
}

func (s *Store) ResetProviderCircuit(ctx context.Context, providerID string) error {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE providers SET health_status = 'healthy', last_error = '', circuit_open_until = NULL, updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, s.nowParam(now), strings.TrimSpace(providerID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) scanProvider(sc rowScanner, includeSecret bool) (domain.Provider, error) {
	var (
		p          domain.Provider
		protoType  string
		keyEnc     string
		headersRaw string
		egressMode string
		proxyID    sql.NullString
		cu, ca, ua any
	)
	err := sc.Scan(
		&p.ID, &p.Name, &protoType, &p.BaseURL, &keyEnc, &headersRaw,
		&egressMode, &proxyID, &p.TimeoutMs, &p.MaxConcurrency, &p.HealthStatus,
		&cu, &p.LastError, &p.PricingSyncJSON, &p.Enabled, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		return domain.Provider{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Provider{}, err
	}
	p.ProtocolType = domain.ProtocolType(protoType)
	p.EgressMode = domain.EgressMode(egressMode)
	p.ExtraHeaders = unmarshalStringMap(headersRaw)
	p.HasAPIKey = keyEnc != ""
	if includeSecret && keyEnc != "" {
		plain, err := s.decryptSecret(keyEnc)
		if err != nil {
			return domain.Provider{}, err
		}
		p.APIKey = plain
	}
	if proxyID.Valid && proxyID.String != "" {
		v := proxyID.String
		p.ProxyID = &v
	}
	p.CircuitOpenUntil = parseNullableSQLTime(cu)
	p.CreatedAt = parseSQLTime(ca)
	p.UpdatedAt = parseSQLTime(ua)
	return p, nil
}

func (s *Store) UpsertModel(ctx context.Context, m domain.Model) (domain.Model, error) {
	m.ID = strings.TrimSpace(m.ID)
	if m.ID == "" || strings.ContainsAny(m.ID, " \t\r\n") {
		return domain.Model{}, fmt.Errorf("%w: invalid model id", domain.ErrInvalidConfig)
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
	if m.MinHoldMicro < 0 || m.InputMicroPer1M < 0 || m.OutputMicroPer1M < 0 || m.CacheReadMicroPer1M < 0 || m.CacheWriteMicroPer1M < 0 || m.FixedMicro < 0 {
		return domain.Model{}, fmt.Errorf("%w: pricing micro values cannot be negative", domain.ErrInvalidConfig)
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO models (
			id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
			billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
			fixed_micro, min_hold_micro, retail_spec_json, visible_in_storefront, enabled, sort_order, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			display_name = excluded.display_name,
			modality = excluded.modality,
			access_mode = excluded.access_mode,
			routing_strategy = excluded.routing_strategy,
			sticky_enabled = excluded.sticky_enabled,
			sticky_ttl_sec = excluded.sticky_ttl_sec,
			billing_mode = excluded.billing_mode,
			input_micro_per_1m = excluded.input_micro_per_1m,
			output_micro_per_1m = excluded.output_micro_per_1m,
			cache_read_micro_per_1m = excluded.cache_read_micro_per_1m,
			cache_write_micro_per_1m = excluded.cache_write_micro_per_1m,
			fixed_micro = excluded.fixed_micro,
			min_hold_micro = excluded.min_hold_micro,
			retail_spec_json = excluded.retail_spec_json,
			retail_revision = models.retail_revision + 1,
			visible_in_storefront = excluded.visible_in_storefront,
			enabled = excluded.enabled,
			sort_order = excluded.sort_order,
			updated_at = excluded.updated_at
		WHERE models.retail_revision = ?
	`)
	result, err := s.db.ExecContext(ctx, q,
		m.ID, m.DisplayName, string(m.Modality), string(m.AccessMode), string(m.RoutingStrategy),
		m.StickyEnabled, m.StickyTTLSec, string(m.BillingMode), m.InputMicroPer1M, m.OutputMicroPer1M,
		m.CacheReadMicroPer1M, m.CacheWriteMicroPer1M, m.FixedMicro, m.MinHoldMicro, m.RetailSpecJSON,
		m.VisibleInStorefront, m.Enabled, m.SortOrder, s.nowParam(now), s.nowParam(now), m.RetailRevision,
	)
	if err != nil {
		return domain.Model{}, classifyDBErr(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return domain.Model{}, err
	}
	if n != 1 {
		return domain.Model{}, domain.ErrConflict
	}
	return s.GetModel(ctx, m.ID)
}

func (s *Store) GetModel(ctx context.Context, id string) (domain.Model, error) {
	q := s.rebind(`
		SELECT id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
		       billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
		       fixed_micro, min_hold_micro, retail_spec_json, visible_in_storefront, enabled, sort_order, created_at, updated_at, retail_revision
		FROM models WHERE id = ?
	`)
	return scanModel(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListModels(ctx context.Context, enabledOnly bool) ([]domain.Model, error) {
	q := `
		SELECT id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
		       billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
		       fixed_micro, min_hold_micro, retail_spec_json, visible_in_storefront, enabled, sort_order, created_at, updated_at, retail_revision
		FROM models
	`
	if enabledOnly {
		if s.driver == DriverPostgres {
			q += ` WHERE enabled = TRUE`
		} else {
			q += ` WHERE enabled = 1`
		}
	}
	q += ` ORDER BY sort_order ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Model{}
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteModel(ctx context.Context, id string) error {
	q := s.rebind(`DELETE FROM models WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func scanModel(sc rowScanner) (domain.Model, error) {
	var (
		m                                        domain.Model
		modality, accessMode, strategy, billMode string
		ca, ua                                   any
	)
	err := sc.Scan(
		&m.ID, &m.DisplayName, &modality, &accessMode, &strategy, &m.StickyEnabled, &m.StickyTTLSec,
		&billMode, &m.InputMicroPer1M, &m.OutputMicroPer1M, &m.CacheReadMicroPer1M, &m.CacheWriteMicroPer1M,
		&m.FixedMicro, &m.MinHoldMicro, &m.RetailSpecJSON, &m.VisibleInStorefront, &m.Enabled, &m.SortOrder, &ca, &ua, &m.RetailRevision,
	)
	if err == sql.ErrNoRows {
		return domain.Model{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Model{}, err
	}
	m.Modality = domain.Modality(modality)
	m.AccessMode = domain.AccessMode(accessMode)
	m.RoutingStrategy = domain.RoutingStrategy(strategy)
	m.BillingMode = domain.BillingMode(billMode)
	m.CreatedAt = parseSQLTime(ca)
	m.UpdatedAt = parseSQLTime(ua)
	return m, nil
}

func (s *Store) CreateRoute(ctx context.Context, r domain.ModelRoute) (domain.ModelRoute, error) {
	return s.PublishRoute(ctx, r, domain.Actor{UserID: "system"}, false)
}

func (s *Store) UpdateRoute(ctx context.Context, r domain.ModelRoute) (domain.ModelRoute, error) {
	return s.PublishRoute(ctx, r, domain.Actor{UserID: "system"}, true)
}

func (s *Store) PublishRoute(ctx context.Context, r domain.ModelRoute, a domain.Actor, update bool) (domain.ModelRoute, error) {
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
	now := time.Now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ModelRoute{}, err
	}
	defer tx.Rollback()
	if update {
		result, err := tx.ExecContext(ctx, s.rebind(`UPDATE model_routes
   SET cost_revision=cost_revision+1, upstream_model=?, priority=?,weight=?,zone=?,cost_spec_json=?,
       allow_lossy_failover=?,enabled=?,updated_at=?
   WHERE id=? AND cost_revision=?`), r.UpstreamModel, r.Priority, r.Weight, r.Zone, r.CostSpecJSON, r.AllowLossyFailover, r.Enabled, s.nowParam(now), r.ID, r.CostRevision)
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
 cost_spec_json, allow_lossy_failover, enabled, created_at, updated_at
 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			r.ID, r.ModelID, r.ProviderID, r.UpstreamModel, r.Priority, r.Weight, r.Zone, r.CostSpecJSON, r.AllowLossyFailover, r.Enabled, s.nowParam(now), s.nowParam(now))
		if err != nil {
			return domain.ModelRoute{}, classifyDBErr(err)
		}
	}
	if err = s.audit(ctx, tx, a, "route.publish", r.ID, map[string]any{"model_id": r.ModelID, "allow_lossy_failover": r.AllowLossyFailover, "cost_revision": r.CostRevision + 1}); err != nil {
		return domain.ModelRoute{}, err
	}
	if err = tx.Commit(); err != nil {
		return domain.ModelRoute{}, err
	}
	return s.GetRoute(ctx, r.ID)
}

func (s *Store) DeleteRoute(ctx context.Context, id string) error {
	q := s.rebind(`DELETE FROM model_routes WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) GetRoute(ctx context.Context, id string) (domain.ModelRoute, error) {
	q := s.rebind(`
		SELECT id, model_id, provider_id, upstream_model, priority, weight, zone,
		       cost_spec_json, allow_lossy_failover, enabled, created_at, updated_at, cost_revision
		FROM model_routes WHERE id = ?
	`)
	var (
		r      domain.ModelRoute
		ca, ua any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)).Scan(
		&r.ID, &r.ModelID, &r.ProviderID, &r.UpstreamModel, &r.Priority, &r.Weight, &r.Zone,
		&r.CostSpecJSON, &r.AllowLossyFailover, &r.Enabled, &ca, &ua, &r.CostRevision,
	)
	if err == sql.ErrNoRows {
		return domain.ModelRoute{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.ModelRoute{}, err
	}
	r.CreatedAt = parseSQLTime(ca)
	r.UpdatedAt = parseSQLTime(ua)
	return r, nil
}

func (s *Store) ListRoutesForModel(ctx context.Context, modelID string, includeSecrets bool) ([]domain.RouteWithProvider, error) {
	q := s.rebind(`
		SELECT r.id, r.model_id, r.provider_id, r.upstream_model, r.priority, r.weight, r.zone,
		       r.cost_spec_json, r.allow_lossy_failover, r.enabled, r.created_at, r.updated_at, r.cost_revision,
		       p.id, p.name, p.protocol_type, p.base_url, p.api_key_enc, p.extra_headers_json,
		       p.egress_mode, p.proxy_id, p.timeout_ms, p.max_concurrency, p.health_status,
		       p.circuit_open_until, p.last_error, p.enabled, p.created_at, p.updated_at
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
			rca, rua      any
			protoType     string
			keyEnc        string
			headersRaw    string
			egressMode    string
			proxyID       sql.NullString
			pcu, pca, pua any
		)
		if err := rows.Scan(
			&r.ID, &r.ModelID, &r.ProviderID, &r.UpstreamModel, &r.Priority, &r.Weight, &r.Zone,
			&r.CostSpecJSON, &r.AllowLossyFailover, &r.Enabled, &rca, &rua, &r.CostRevision,
			&p.ID, &p.Name, &protoType, &p.BaseURL, &keyEnc, &headersRaw,
			&egressMode, &proxyID, &p.TimeoutMs, &p.MaxConcurrency, &p.HealthStatus,
			&pcu, &p.LastError, &p.Enabled, &pca, &pua,
		); err != nil {
			return nil, err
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
		out = append(out, domain.RouteWithProvider{Route: r, Provider: p})
	}
	return out, rows.Err()
}
