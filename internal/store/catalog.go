package store

import (
	"context"
	"database/sql"
	"encoding/json"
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
	if err := domain.ValidateProviderShaping(p.RPMLimit, p.TPMLimit, p.MaxQueueWaitMs, p.MaxQueueDepth); err != nil {
		return domain.Provider{}, err
	}
	if p.HealthStatus == "" {
		p.HealthStatus = "unknown"
	}
	if strings.TrimSpace(p.PricingSyncJSON) == "" {
		p.PricingSyncJSON = "{}"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Provider{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.bindProviderOwnership(ctx, tx, &p); err != nil {
		return domain.Provider{}, err
	}
	profile, auth, err := s.encodeProviderOutbound(p)
	if err != nil {
		return domain.Provider{}, err
	}
	encKey, err := s.encryptSecret(p.APIKey)
	if err != nil {
		return domain.Provider{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO providers (
			id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
			egress_mode, proxy_id, timeout_ms, max_concurrency, rpm_limit, tpm_limit, max_queue_wait_ms, max_queue_depth, health_status,
			circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at, outbound_profile_json, auth_config_enc, compute_connection_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '', ?, ?, ?, ?, ?, COALESCE(?, ''), ?)
	`)
	if _, err := tx.ExecContext(ctx, q,
		p.ID, p.Name, string(p.ProtocolType), p.BaseURL, encKey, marshalStringMap(p.ExtraHeaders),
		string(p.EgressMode), p.ProxyID, p.TimeoutMs, p.MaxConcurrency, p.RPMLimit, p.TPMLimit, p.MaxQueueWaitMs, p.MaxQueueDepth, p.HealthStatus,
		p.PricingSyncJSON, p.Enabled, s.nowParam(now), s.nowParam(now), profile, auth, nullableString(p.ComputeConnectionID),
	); err != nil {
		return domain.Provider{}, classifyDBErr(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Provider{}, err
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return s.GetProvider(ctx, p.ID, false)
}

func (s *Store) UpdateProvider(ctx context.Context, p domain.Provider, keepAPIKey bool) (domain.Provider, error) {
	var managed int
	if err := s.db.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_deployments WHERE published_provider_id=?`), p.ID).Scan(&managed); err != nil {
		return domain.Provider{}, err
	}
	if managed != 0 {
		return domain.Provider{}, domain.ErrConflict
	}
	existing, err := s.getProvider(ctx, p.ID, true)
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
	if err := domain.ValidateProviderShaping(p.RPMLimit, p.TPMLimit, p.MaxQueueWaitMs, p.MaxQueueDepth); err != nil {
		return domain.Provider{}, err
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
	if p.ComputeConnectionID == nil {
		p.ComputeConnectionID = existing.ComputeConnectionID
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Provider{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.bindProviderOwnership(ctx, tx, &p); err != nil {
		return domain.Provider{}, err
	}
	profile, auth, err := s.encodeProviderOutbound(p)
	if err != nil {
		return domain.Provider{}, err
	}
	encKey, err := s.encryptSecret(apiKey)
	if err != nil {
		return domain.Provider{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE providers
		SET name = ?, protocol_type = ?, base_url = ?, api_key_enc = ?, extra_headers_json = ?,
		    egress_mode = ?, proxy_id = ?, timeout_ms = ?, max_concurrency = ?, rpm_limit = ?, tpm_limit = ?, max_queue_wait_ms = ?, max_queue_depth = ?,
		    pricing_sync_json = ?, enabled = ?, updated_at = ?,
		    outbound_profile_json = ?, auth_config_enc = COALESCE(?, auth_config_enc), compute_connection_id = ?
		WHERE id = ?
	`)
	if _, err := tx.ExecContext(ctx, q,
		p.Name, string(p.ProtocolType), p.BaseURL, encKey, marshalStringMap(p.ExtraHeaders),
		string(p.EgressMode), p.ProxyID, p.TimeoutMs, p.MaxConcurrency, p.RPMLimit, p.TPMLimit, p.MaxQueueWaitMs, p.MaxQueueDepth,
		pricingSync, p.Enabled, s.nowParam(now), profile, auth,
		nullableString(p.ComputeConnectionID), p.ID,
	); err != nil {
		return domain.Provider{}, classifyDBErr(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Provider{}, err
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return s.GetProvider(ctx, p.ID, false)
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	q := s.rebind(`DELETE FROM providers WHERE id = ? AND NOT EXISTS (SELECT 1 FROM compute_deployments WHERE published_provider_id=providers.id)`)
	if err := s.deleteCatalogWithMonthly(ctx, q, strings.TrimSpace(id), nil); err != nil {
		return classifyDBErr(err)
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return nil
}

func (s *Store) GetProvider(ctx context.Context, id string, includeSecret bool) (domain.Provider, error) {
	id = strings.TrimSpace(id)
	return readHotConfig(ctx, s.hot, hotProvider, hotKey{id: id, option: includeSecret}, cloneHotProvider, func() (domain.Provider, error) {
		return s.getProvider(ctx, id, includeSecret)
	})
}

func (s *Store) getProvider(ctx context.Context, id string, includeSecret bool) (domain.Provider, error) {
	q := s.rebind(`
		SELECT id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
		       egress_mode, proxy_id, timeout_ms, max_concurrency, rpm_limit, tpm_limit, max_queue_wait_ms, max_queue_depth, health_status,
		       circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at, outbound_profile_json, auth_config_enc,
		       ` + providerGateSQL("providers") + `
		FROM providers WHERE id = ?
	`)
	return s.scanProvider(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)), includeSecret)
}

// ListProvidersCached returns non-secret provider metadata from the short-TTL hot cache.
func (s *Store) ListProvidersCached(ctx context.Context) ([]domain.Provider, error) {
	return readHotConfig(ctx, s.hot, hotProvidersAll, hotKey{id: "all"}, cloneHotProviders, func() ([]domain.Provider, error) {
		return s.ListProviders(ctx, false)
	})
}

func (s *Store) ListProviders(ctx context.Context, includeSecret bool) ([]domain.Provider, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, protocol_type, base_url, api_key_enc, extra_headers_json,
		       egress_mode, proxy_id, timeout_ms, max_concurrency, rpm_limit, tpm_limit, max_queue_wait_ms, max_queue_depth, health_status,
		       circuit_open_until, last_error, pricing_sync_json, enabled, created_at, updated_at, outbound_profile_json, auth_config_enc,
		       `+providerGateSQL("providers")+`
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
	if err == nil {
		s.invalidateProviderHealth(providerID)
	}
	return err
}

func (s *Store) ResetProviderCircuit(ctx context.Context, providerID string) error {
	now := time.Now().UTC()
	id := strings.TrimSpace(providerID)
	q := s.rebind(`UPDATE providers SET health_status = 'healthy', last_error = '', circuit_open_until = NULL, updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, s.nowParam(now), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	s.invalidateProviderHealth(id)
	return nil
}

func (s *Store) scanProvider(sc rowScanner, includeSecret bool) (domain.Provider, error) {
	var (
		p             domain.Provider
		protoType     string
		keyEnc        string
		headersRaw    string
		egressMode    string
		proxyID       sql.NullString
		cu, ca, ua    any
		profile, auth string
		gate          providerGateScan
	)
	err := sc.Scan(append([]any{
		&p.ID, &p.Name, &protoType, &p.BaseURL, &keyEnc, &headersRaw,
		&egressMode, &proxyID, &p.TimeoutMs, &p.MaxConcurrency, &p.RPMLimit, &p.TPMLimit, &p.MaxQueueWaitMs, &p.MaxQueueDepth, &p.HealthStatus,
		&cu, &p.LastError, &p.PricingSyncJSON, &p.Enabled, &ca, &ua, &profile, &auth,
	}, gate.targets()...)...)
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
	gate.apply(&p)
	if err := s.decodeProviderOutbound(&p, profile, auth, includeSecret); err != nil {
		return domain.Provider{}, err
	}
	return p, nil
}

func (s *Store) encodeProviderOutbound(p domain.Provider) (string, any, error) {
	if err := p.OutboundProfile.Validate(); err != nil {
		return "", nil, err
	}
	profile, err := json.Marshal(p.OutboundProfile)
	if err != nil {
		return "", nil, err
	}
	switch raw := strings.TrimSpace(p.AuthConfigJSON); raw {
	case "":
		return string(profile), nil, nil
	case "null":
		return string(profile), "", nil
	default:
		if raw[0] != '{' || !json.Valid([]byte(raw)) {
			return "", nil, fmt.Errorf("%w: auth_config must be an object or null", domain.ErrInvalidConfig)
		}
		enc, err := s.encryptSecret(raw)
		return string(profile), enc, err
	}
}

func (s *Store) decodeProviderOutbound(p *domain.Provider, profile, auth string, includeSecret bool) error {
	if err := json.Unmarshal([]byte(profile), &p.OutboundProfile); err != nil {
		return fmt.Errorf("%w: corrupt outbound profile", domain.ErrInvalidConfig)
	}
	if err := p.OutboundProfile.Validate(); err != nil {
		return err
	}
	p.HasAuthConfig = auth != ""
	if includeSecret && p.HasAuthConfig {
		plain, err := s.decryptSecret(auth)
		if err != nil {
			return err
		}
		p.AuthConfigJSON = plain
	}
	return nil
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
	capsJSON, err := domain.NormalizeCapabilitiesJSON(m.CapabilitiesJSON)
	if err != nil {
		return domain.Model{}, err
	}
	m.CapabilitiesJSON = capsJSON
	tpJSON, err := domain.NormalizeTrafficPolicyJSON(m.TrafficPolicyJSON)
	if err != nil {
		return domain.Model{}, err
	}
	m.TrafficPolicyJSON = tpJSON
	if m.MinHoldMicro < 0 || m.InputMicroPer1M < 0 || m.OutputMicroPer1M < 0 || m.CacheReadMicroPer1M < 0 || m.CacheWriteMicroPer1M < 0 || m.FixedMicro < 0 {
		return domain.Model{}, fmt.Errorf("%w: pricing micro values cannot be negative", domain.ErrInvalidConfig)
	}
	now := time.Now().UTC()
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
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.Model{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, q,
		m.ID, m.DisplayName, string(m.Modality), string(m.AccessMode), string(m.RoutingStrategy),
		m.StickyEnabled, m.StickyTTLSec, string(m.BillingMode), m.InputMicroPer1M, m.OutputMicroPer1M,
		m.CacheReadMicroPer1M, m.CacheWriteMicroPer1M, m.FixedMicro, m.MinHoldMicro, m.RetailSpecJSON,
		m.CapabilitiesJSON, m.TrafficPolicyJSON, m.VisibleInStorefront, m.Enabled, m.SortOrder, s.nowParam(now), s.nowParam(now), m.RetailRevision,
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
	if !m.VisibleInStorefront || !m.Enabled {
		if err := s.withdrawStatusModel(ctx, tx, m.ID); err != nil {
			return domain.Model{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Model{}, err
	}
	s.invalidateHot(hotModel, hotTierTrafficCeilings)
	return s.GetModel(ctx, m.ID)
}

func (s *Store) GetModel(ctx context.Context, id string) (domain.Model, error) {
	id = strings.TrimSpace(id)
	return readHotConfig(ctx, s.hot, hotModel, hotKey{id: id}, nil, func() (domain.Model, error) {
		return s.getModel(ctx, id)
	})
}

func (s *Store) getModel(ctx context.Context, id string) (domain.Model, error) {
	return s.getModelFrom(ctx, s.db, id)
}

func (s *Store) getModelFrom(ctx context.Context, db rowReader, id string) (domain.Model, error) {
	q := s.rebind(`
		SELECT id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
		       billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
		       fixed_micro, min_hold_micro, retail_spec_json, capabilities_json, traffic_policy_json, visible_in_storefront, enabled, sort_order, created_at, updated_at, retail_revision
		FROM models WHERE id = ?
	`)
	return scanModel(db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListModels(ctx context.Context, enabledOnly bool) ([]domain.Model, error) {
	q := `
		SELECT id, display_name, modality, access_mode, routing_strategy, sticky_enabled, sticky_ttl_sec,
		       billing_mode, input_micro_per_1m, output_micro_per_1m, cache_read_micro_per_1m, cache_write_micro_per_1m,
		       fixed_micro, min_hold_micro, retail_spec_json, capabilities_json, traffic_policy_json, visible_in_storefront, enabled, sort_order, created_at, updated_at, retail_revision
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
	q := s.rebind(`DELETE FROM models WHERE id = ? AND NOT EXISTS (SELECT 1 FROM compute_deployments WHERE published_model_id=models.id)`)
	if err := s.deleteCatalogWithMonthly(ctx, q, strings.TrimSpace(id), s.withdrawStatusModel); err != nil {
		return err
	}
	s.invalidateHot(hotModel, hotRoutes, hotTierTrafficCeilings)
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
		&m.FixedMicro, &m.MinHoldMicro, &m.RetailSpecJSON, &m.CapabilitiesJSON, &m.TrafficPolicyJSON, &m.VisibleInStorefront, &m.Enabled, &m.SortOrder, &ca, &ua, &m.RetailRevision,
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
