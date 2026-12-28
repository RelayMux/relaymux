package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// CreateComputeConnection persists a new operator platform connection with AES-GCM encrypted credentials and audit entry.
func (s *Store) CreateComputeConnection(ctx context.Context, actor domain.Actor, c domain.ComputeConnection) (domain.ComputeConnection, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || !c.Driver.Valid() {
		return domain.ComputeConnection{}, fmt.Errorf("%w: valid name and driver are required", domain.ErrInvalidConfig)
	}
	if c.EgressMode == "" {
		c.EgressMode = domain.EgressDirect
	}
	if c.EgressMode != domain.EgressDirect && c.EgressMode != domain.EgressProxyRequired {
		return domain.ComputeConnection{}, fmt.Errorf("%w: invalid egress_mode", domain.ErrInvalidConfig)
	}
	if c.ID == "" {
		c.ID = newID("ccn")
	}
	if strings.TrimSpace(c.MetadataJSON) == "" {
		c.MetadataJSON = "{}"
	}
	if strings.TrimSpace(c.Status) == "" {
		c.Status = "unverified"
	}
	credEnc, err := s.encryptSecret(c.CredentialJSON)
	if err != nil {
		return domain.ComputeConnection{}, err
	}
	now := time.Now().UTC()
	nowVal := s.nowParam(now)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeConnection{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.prepareModalConnection(ctx, tx, &c); err != nil {
		return domain.ComputeConnection{}, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_connections (
			id, name, driver, credential_enc, egress_mode, proxy_id, metadata_json,
			status, last_verified_at, last_error, enabled, created_at, updated_at, namespace_prefix, workspace_id, environment_name
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL, '', ?, ?, ?, ?, ?, ?)
	`), c.ID, c.Name, string(c.Driver), credEnc, string(c.EgressMode), nullableString(c.ProxyID),
		c.MetadataJSON, c.Status, c.Enabled, nowVal, nowVal, c.NamespacePrefix, c.WorkspaceID, c.EnvironmentName); err != nil {
		return domain.ComputeConnection{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "compute.connection.create", c.ID, map[string]any{
		"name": c.Name, "driver": c.Driver, "egress_mode": c.EgressMode, "has_credentials": credEnc != "",
	}); err != nil {
		return domain.ComputeConnection{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ComputeConnection{}, err
	}
	return s.GetComputeConnection(ctx, c.ID, false)
}

// UpdateComputeConnection updates connection fields, preserving existing encrypted credentials if CredentialJSON is empty.
func (s *Store) UpdateComputeConnection(ctx context.Context, actor domain.Actor, c domain.ComputeConnection) (domain.ComputeConnection, error) {
	prev, err := s.GetComputeConnection(ctx, c.ID, true)
	if err != nil {
		return domain.ComputeConnection{}, err
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = prev.Name
	}
	if c.EgressMode == "" {
		c.EgressMode = prev.EgressMode
	}
	if c.EgressMode != domain.EgressDirect && c.EgressMode != domain.EgressProxyRequired {
		return domain.ComputeConnection{}, fmt.Errorf("%w: invalid egress_mode", domain.ErrInvalidConfig)
	}
	if strings.TrimSpace(c.MetadataJSON) == "" {
		c.MetadataJSON = prev.MetadataJSON
	}
	c.Driver = prev.Driver
	if c.WorkspaceID == "" && c.EnvironmentName == "" {
		c.WorkspaceID, c.EnvironmentName = prev.WorkspaceID, prev.EnvironmentName
	}
	if strings.TrimSpace(c.NamespacePrefix) == "" {
		c.NamespacePrefix = prev.NamespacePrefix
	}
	egressChanged := c.EgressMode != prev.EgressMode || deref(c.ProxyID) != deref(prev.ProxyID)
	rawCred := c.CredentialJSON
	rotated := strings.TrimSpace(rawCred) != ""
	if !rotated {
		rawCred = prev.CredentialJSON
	}
	credEnc, err := s.encryptSecret(rawCred)
	if err != nil {
		return domain.ComputeConnection{}, err
	}
	now := time.Now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeConnection{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.prepareModalConnection(ctx, tx, &c); err != nil {
		return domain.ComputeConnection{}, err
	}
	result, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_connections
		SET name = ?, credential_enc = ?, egress_mode = ?, proxy_id = ?, metadata_json = ?, enabled = ?, updated_at = ?,
		    workspace_id = ?, environment_name = ?, status = CASE WHEN ? THEN 'unverified' ELSE status END, last_verified_at = CASE WHEN ? THEN NULL ELSE last_verified_at END,
		    namespace_prefix = ?, last_egress_ip = CASE WHEN ? THEN '' ELSE last_egress_ip END
		WHERE id = ? AND (workspace_id = '' OR (workspace_id = ? AND environment_name = ?))
	`), c.Name, credEnc, string(c.EgressMode), nullableString(c.ProxyID), c.MetadataJSON, c.Enabled, s.nowParam(now),
		c.WorkspaceID, c.EnvironmentName, rotated || egressChanged, rotated || egressChanged, c.NamespacePrefix, egressChanged, c.ID, c.WorkspaceID, c.EnvironmentName)
	if err != nil {
		return domain.ComputeConnection{}, classifyDBErr(err)
	}
	if count, err := result.RowsAffected(); err != nil {
		return domain.ComputeConnection{}, err
	} else if count != 1 {
		return domain.ComputeConnection{}, fmt.Errorf("%w: a bound workspace and environment are immutable", domain.ErrConflict)
	}
	if egressChanged {
		if err := s.cascadeConnectionEgress(ctx, tx, c); err != nil {
			return domain.ComputeConnection{}, err
		}
	}
	if err := s.audit(ctx, tx, actor, "compute.connection.update", c.ID, map[string]any{
		"name": c.Name, "egress_mode": c.EgressMode, "credentials_rotated": rotated, "enabled": c.Enabled, "egress_cascaded": egressChanged,
	}); err != nil {
		return domain.ComputeConnection{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ComputeConnection{}, err
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return s.GetComputeConnection(ctx, c.ID, false)
}

// RecordComputeConnectionStatus records a verification outcome and writes an audit event.
func (s *Store) RecordComputeConnectionStatus(ctx context.Context, actor domain.Actor, id, status, lastErr string, verifiedAt *time.Time) error {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_connections
		SET status = ?, last_error = ?, last_verified_at = COALESCE(?, last_verified_at), updated_at = ?
		WHERE id = ?
	`), strings.TrimSpace(status), lastErr, s.nullableTimeParam(verifiedAt), s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if err := s.audit(ctx, tx, actor, "compute.connection.verify", id, map[string]any{"status": status}); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteComputeConnection removes an unused platform connection with an audit log entry.
func (s *Store) DeleteComputeConnection(ctx context.Context, actor domain.Actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	id = strings.TrimSpace(id)
	bound, err := s.ownerRefs(ctx, tx, `SELECT id, name FROM providers WHERE compute_connection_id=? ORDER BY name`, id)
	if err != nil {
		return err
	}
	if len(bound) > 0 {
		return fmt.Errorf("%w: connection still owns %d provider(s), first %q", domain.ErrConflict, len(bound), bound[0].Name)
	}
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM compute_connections WHERE id = ?`), id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if err := s.audit(ctx, tx, actor, "compute.connection.delete", id, map[string]any{}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotProvider, hotRoutes)
	return nil
}

// GetComputeConnection fetches a connection; plaintext credentials are decrypted only when includeSecret is true.
func (s *Store) GetComputeConnection(ctx context.Context, id string, includeSecret bool) (domain.ComputeConnection, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, name, driver, credential_enc, egress_mode, proxy_id, metadata_json,
		       status, last_verified_at, last_error, enabled, created_at, updated_at,
		       namespace_prefix, last_egress_ip, workspace_id, environment_name
		FROM compute_connections WHERE id = ?
	`), strings.TrimSpace(id))
	return s.scanComputeConnection(row, includeSecret)
}

// ListComputeConnections lists all connections without decrypting secrets.
func (s *Store) ListComputeConnections(ctx context.Context) ([]domain.ComputeConnection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, driver, credential_enc, egress_mode, proxy_id, metadata_json,
		       status, last_verified_at, last_error, enabled, created_at, updated_at,
		       namespace_prefix, last_egress_ip, workspace_id, environment_name
		FROM compute_connections ORDER BY created_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ComputeConnection{}
	for rows.Next() {
		item, err := s.scanComputeConnection(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertComputeArtifact seeds a legacy artifact without rewriting a released definition.
func (s *Store) UpsertComputeArtifact(ctx context.Context, a domain.ComputeArtifact) (domain.ComputeArtifact, error) {
	a.ID = strings.TrimSpace(a.ID)
	a.Name = strings.TrimSpace(a.Name)
	a.Version = strings.TrimSpace(a.Version)
	a.ArtifactSHA256 = strings.TrimSpace(a.ArtifactSHA256)
	if a.ID == "" || a.Name == "" || a.Version == "" || a.ArtifactSHA256 == "" {
		return domain.ComputeArtifact{}, fmt.Errorf("%w: artifact id, name, version, and sha256 are required", domain.ErrInvalidConfig)
	}
	if strings.TrimSpace(a.RuntimeSpecJSON) == "" {
		a.RuntimeSpecJSON = "{}"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeArtifact{}, err
	}
	defer tx.Rollback()
	if err = s.insertArtifact(ctx, tx, a); err != nil {
		return domain.ComputeArtifact{}, err
	}
	if err = tx.Commit(); err != nil {
		return domain.ComputeArtifact{}, err
	}
	return s.GetComputeArtifact(ctx, a.ID)
}

// SyncBuiltinComputeArtifact seeds or refreshes a compiled-in Modal artifact on server startup
// so databases upgraded from older releases adopt updated builtin script digests without manual SQL,
// while preserving UpsertComputeArtifact's immutability contract and never mutating portable builds.
func (s *Store) SyncBuiltinComputeArtifact(ctx context.Context, a domain.ComputeArtifact) (domain.ComputeArtifact, bool, error) {
	a.ID = strings.TrimSpace(a.ID)
	a.Name = strings.TrimSpace(a.Name)
	a.Version = strings.TrimSpace(a.Version)
	a.ArtifactSHA256 = strings.TrimSpace(a.ArtifactSHA256)
	if a.ID == "" || a.Name == "" || a.Version == "" || a.ArtifactSHA256 == "" {
		return domain.ComputeArtifact{}, false, fmt.Errorf("%w: artifact id, name, version, and sha256 are required", domain.ErrInvalidConfig)
	}
	if a.Driver != domain.ComputeDriverModal || !strings.HasPrefix(a.ID, "art-modal-") {
		return domain.ComputeArtifact{}, false, fmt.Errorf("%w: only builtin Modal artifacts may be synced", domain.ErrInvalidConfig)
	}
	if strings.TrimSpace(a.RuntimeSpecJSON) == "" {
		a.RuntimeSpecJSON = "{}"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeArtifact{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	var prev domain.ComputeArtifact
	var prevDrv, prevMod string
	var ca, ua any
	q := `SELECT id, name, version, driver, modality, protocol_plugin_id, runtime_spec_json, artifact_sha256, enabled, created_at, updated_at FROM compute_artifacts WHERE id = ?`
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE`
	}
	err = tx.QueryRowContext(ctx, s.rebind(q), a.ID).Scan(
		&prev.ID, &prev.Name, &prev.Version, &prevDrv, &prevMod, &prev.ProtocolPluginID,
		&prev.RuntimeSpecJSON, &prev.ArtifactSHA256, &prev.Enabled, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		if err = s.insertArtifact(ctx, tx, a); err != nil {
			return domain.ComputeArtifact{}, false, err
		}
		if err = tx.Commit(); err != nil {
			return domain.ComputeArtifact{}, false, err
		}
		saved, getErr := s.GetComputeArtifact(ctx, a.ID)
		return saved, false, getErr
	}
	if err != nil {
		return domain.ComputeArtifact{}, false, err
	}
	prev.Driver = domain.ComputeDriverType(prevDrv)
	prev.Modality = domain.Modality(prevMod)
	if prev.Name == a.Name && prev.Version == a.Version && prev.Driver == a.Driver &&
		prev.Modality == a.Modality && prev.ProtocolPluginID == a.ProtocolPluginID &&
		prev.RuntimeSpecJSON == a.RuntimeSpecJSON && prev.ArtifactSHA256 == a.ArtifactSHA256 &&
		prev.Enabled == a.Enabled {
		return prev, false, nil
	}
	if prev.Driver != domain.ComputeDriverModal {
		return domain.ComputeArtifact{}, false, domain.ErrConflict
	}
	var buildRefs int
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_builds WHERE artifact_id = ?`), a.ID).Scan(&buildRefs); err != nil {
		return domain.ComputeArtifact{}, false, err
	}
	if buildRefs > 0 {
		return domain.ComputeArtifact{}, false, domain.ErrConflict
	}

	now := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_artifacts
		SET name = ?, version = ?, modality = ?, protocol_plugin_id = ?,
		    runtime_spec_json = ?, artifact_sha256 = ?, enabled = ?, updated_at = ?
		WHERE id = ? AND driver = ?
	`), a.Name, a.Version, string(a.Modality), a.ProtocolPluginID,
		a.RuntimeSpecJSON, a.ArtifactSHA256, a.Enabled, now, a.ID, string(domain.ComputeDriverModal)); err != nil {
		return domain.ComputeArtifact{}, false, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, domain.Actor{UserID: "system"}, "compute.artifact.sync", a.ID, map[string]any{
		"previous_version": prev.Version,
		"version":          a.Version,
		"previous_sha256":  prev.ArtifactSHA256,
		"artifact_sha256":  a.ArtifactSHA256,
	}); err != nil {
		return domain.ComputeArtifact{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return domain.ComputeArtifact{}, false, err
	}
	saved, getErr := s.GetComputeArtifact(ctx, a.ID)
	return saved, true, getErr
}

func (s *Store) insertArtifact(ctx context.Context, tx *sql.Tx, a domain.ComputeArtifact) error {
	now := s.nowParam(time.Now().UTC())
	_, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_artifacts (
			id, name, version, driver, modality, protocol_plugin_id, runtime_spec_json, artifact_sha256, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO NOTHING
	`), a.ID, a.Name, a.Version, string(a.Driver), string(a.Modality), a.ProtocolPluginID, a.RuntimeSpecJSON, a.ArtifactSHA256, a.Enabled, now, now)
	if err != nil {
		return classifyDBErr(err)
	}
	var count int
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_artifacts WHERE id=? AND name=? AND version=? AND driver=? AND modality=? AND protocol_plugin_id=? AND runtime_spec_json=? AND artifact_sha256=?`), a.ID, a.Name, a.Version, a.Driver, a.Modality, a.ProtocolPluginID, a.RuntimeSpecJSON, a.ArtifactSHA256).Scan(&count)
	if err != nil {
		return err
	}
	if count != 1 {
		return domain.ErrConflict
	}
	return nil
}

// GetComputeArtifact returns a single trusted artifact.
func (s *Store) GetComputeArtifact(ctx context.Context, id string) (domain.ComputeArtifact, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, name, version, driver, modality, protocol_plugin_id, runtime_spec_json, artifact_sha256, enabled, created_at, updated_at
		FROM compute_artifacts WHERE id = ?
	`), strings.TrimSpace(id))
	return scanComputeArtifact(row)
}

// ListComputeArtifacts lists trusted deployment artifacts.
func (s *Store) ListComputeArtifacts(ctx context.Context) ([]domain.ComputeArtifact, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, version, driver, modality, protocol_plugin_id, runtime_spec_json, artifact_sha256, enabled, created_at, updated_at
		FROM compute_artifacts ORDER BY name ASC, version DESC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ComputeArtifact{}
	for rows.Next() {
		item, err := scanComputeArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// BeginRouteDrain executes the transactional drain fence: locks the route row, marks it disabled/draining
// (leaving provider and credentials intact for polling existing tasks), and counts active tasks atomically.
func (s *Store) BeginRouteDrain(ctx context.Context, actor domain.Actor, routeID string) (domain.RouteDrainSnapshot, error) {
	routeID = strings.TrimSpace(routeID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.RouteDrainSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()

	lockQ := s.rebind(`SELECT id FROM model_routes WHERE id = ?`)
	if s.driver == DriverPostgres {
		lockQ += ` FOR UPDATE`
	}
	var lockedID string
	if err := tx.QueryRowContext(ctx, lockQ, routeID).Scan(&lockedID); err != nil {
		if err == sql.ErrNoRows {
			return domain.RouteDrainSnapshot{}, domain.ErrNotFound
		}
		return domain.RouteDrainSnapshot{}, err
	}

	nowVal := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE model_routes SET enabled = ?, drain_state = 'draining', updated_at = ? WHERE id = ?
	`), false, nowVal, routeID); err != nil {
		return domain.RouteDrainSnapshot{}, err
	}

	var (
		active     int
		maxTimeout any
	)
	if err := tx.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*), MAX(timeout_at) FROM (
			SELECT timeout_at FROM async_tasks WHERE route_id = ? AND status IN ('queued','submitting','in_progress')
			UNION ALL
			SELECT expires_at FROM compute_calls WHERE route_id=? AND expires_at>?
            UNION ALL SELECT NULL FROM compute_executions x WHERE x.route_id=? AND x.phase NOT IN ('completed','failed')
             AND NOT EXISTS (SELECT 1 FROM async_tasks a WHERE a.id=x.owner_id AND a.status IN ('queued','submitting','in_progress'))
		) AS in_flight
	`), routeID, routeID, nowVal, routeID).Scan(&active, &maxTimeout); err != nil {
		return domain.RouteDrainSnapshot{}, err
	}

	if err := s.audit(ctx, tx, actor, "route.drain.begin", routeID, map[string]any{"active_tasks": active}); err != nil {
		return domain.RouteDrainSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RouteDrainSnapshot{}, err
	}
	s.invalidateHot(hotRoutes, hotComputeRouteSet)
	return domain.RouteDrainSnapshot{
		RouteID:        routeID,
		ActiveTasks:    active,
		MaxTaskTimeout: parseNullableSQLTime(maxTimeout),
	}, nil
}

// CountActiveRouteTasks returns the number of active async and synchronous calls pinned to a route.
func (s *Store) CountActiveRouteTasks(ctx context.Context, routeID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT (SELECT COUNT(*) FROM compute_executions x WHERE x.route_id=? AND x.phase NOT IN ('completed','failed')
             AND NOT EXISTS (SELECT 1 FROM async_tasks a WHERE a.id=x.owner_id AND a.status IN ('queued','submitting','in_progress')))+
               (SELECT COUNT(*) FROM async_tasks WHERE route_id=? AND status IN ('queued','submitting','in_progress'))+
		       (SELECT COUNT(*) FROM compute_calls WHERE route_id=? AND expires_at>?)
	`), routeID, routeID, routeID, s.nowParam(time.Now())).Scan(&n)
	return n, err
}

// CompleteRouteDrain transitions a draining route into its final drained state.
func (s *Store) CompleteRouteDrain(ctx context.Context, actor domain.Actor, routeID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE model_routes SET enabled = ?, drain_state = 'drained', updated_at = ?
		WHERE id = ? AND drain_state='draining' AND NOT EXISTS (
			SELECT 1 FROM async_tasks WHERE route_id=model_routes.id AND status IN ('queued','submitting','in_progress')
		) AND NOT EXISTS (SELECT 1 FROM compute_executions WHERE route_id=model_routes.id AND phase NOT IN ('completed','failed')) AND NOT EXISTS (SELECT 1 FROM compute_calls WHERE route_id=model_routes.id AND expires_at>?)
	`), false, s.nowParam(time.Now().UTC()), strings.TrimSpace(routeID), s.nowParam(time.Now()))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if err := s.audit(ctx, tx, actor, "route.drain.complete", routeID, map[string]any{}); err != nil {
		return err
	}
	err = tx.Commit()
	if err == nil {
		s.invalidateHot(hotRoutes, hotComputeRouteSet)
	}
	return err
}

func (s *Store) scanComputeConnection(sc rowScanner, includeSecret bool) (domain.ComputeConnection, error) {
	var (
		c                   domain.ComputeConnection
		drv, credEnc, eMode string
		proxyID             sql.NullString
		lastVer, ca, ua     any
	)
	if err := sc.Scan(
		&c.ID, &c.Name, &drv, &credEnc, &eMode, &proxyID, &c.MetadataJSON,
		&c.Status, &lastVer, &c.LastError, &c.Enabled, &ca, &ua,
		&c.NamespacePrefix, &c.LastEgressIP, &c.WorkspaceID, &c.EnvironmentName,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.ComputeConnection{}, domain.ErrNotFound
		}
		return domain.ComputeConnection{}, err
	}
	c.Driver = domain.ComputeDriverType(drv)
	c.EgressMode = domain.EgressMode(eMode)
	c.HasCredentials = credEnc != ""
	if includeSecret && credEnc != "" {
		plain, err := s.decryptSecret(credEnc)
		if err != nil {
			return domain.ComputeConnection{}, err
		}
		c.CredentialJSON = plain
	}
	if proxyID.Valid && proxyID.String != "" {
		v := proxyID.String
		c.ProxyID = &v
	}
	c.LastVerifiedAt = parseNullableSQLTime(lastVer)
	c.CreatedAt = parseSQLTime(ca)
	c.UpdatedAt = parseSQLTime(ua)
	return c, nil
}

func scanComputeArtifact(sc rowScanner) (domain.ComputeArtifact, error) {
	var (
		a        domain.ComputeArtifact
		drv, mod string
		ca, ua   any
	)
	if err := sc.Scan(
		&a.ID, &a.Name, &a.Version, &drv, &mod, &a.ProtocolPluginID,
		&a.RuntimeSpecJSON, &a.ArtifactSHA256, &a.Enabled, &ca, &ua,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.ComputeArtifact{}, domain.ErrNotFound
		}
		return domain.ComputeArtifact{}, err
	}
	a.Driver = domain.ComputeDriverType(drv)
	a.Modality = domain.Modality(mod)
	a.CreatedAt = parseSQLTime(ca)
	a.UpdatedAt = parseSQLTime(ua)
	return a, nil
}
