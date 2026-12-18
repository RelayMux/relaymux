package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// CreateComputeDeployment creates a draft deployment record and initial revision snapshot with audit logging.
func (s *Store) CreateComputeDeployment(ctx context.Context, actor domain.Actor, d domain.ComputeDeployment) (domain.ComputeDeployment, error) {
	d.Slug = strings.ToLower(strings.TrimSpace(d.Slug))
	d.AppName = strings.ToLower(strings.TrimSpace(d.AppName))
	if d.Slug == "" || d.ConnectionID == "" || d.ArtifactID == "" || d.AppName == "" {
		return domain.ComputeDeployment{}, fmt.Errorf("%w: slug, connection_id, artifact_id, and app_name are required", domain.ErrInvalidConfig)
	}
	if d.ID == "" {
		d.ID = newID("cdp")
	}
	if d.Revision <= 0 {
		d.Revision = 1
	}
	if d.LifecycleState == "" {
		d.LifecycleState = domain.ComputeStateDraft
	}
	if d.HealthStatus == "" {
		d.HealthStatus = "unknown"
	}
	secEnc, err := s.encryptSecret(d.InferenceSecret)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	nowVal := s.nowParam(time.Now().UTC())

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_deployments (
			id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
			inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
			published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, NULL, NULL, NULL, NULL, '', ?, ?)
	`), d.ID, d.Slug, d.ConnectionID, d.ArtifactID, string(d.Driver), d.Revision, d.AppName,
		d.RemoteAppID, d.BaseURL, secEnc, string(d.LifecycleState), d.HealthStatus, nowVal, nowVal); err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_revisions (
			id, deployment_id, revision, artifact_id, app_name, remote_app_id, base_url, provider_id, route_id, state, created_at, stopped_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, NULL, NULL, 'created', ?, NULL)
	`), newID("crv"), d.ID, d.Revision, d.ArtifactID, d.AppName, d.RemoteAppID, d.BaseURL, nowVal); err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "compute.deployment.create", d.ID, map[string]any{
		"slug": d.Slug, "driver": d.Driver, "artifact_id": d.ArtifactID, "app_name": d.AppName,
	}); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ComputeDeployment{}, err
	}
	return s.GetComputeDeployment(ctx, d.ID, false)
}

// UpdateComputeDeployment updates mutable deployment state and syncs the active revision row atomically.
func (s *Store) UpdateComputeDeployment(ctx context.Context, actor domain.Actor, auditAction string, d domain.ComputeDeployment) (domain.ComputeDeployment, error) {
	prev, err := s.GetComputeDeployment(ctx, d.ID, true)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	rawSec := d.InferenceSecret
	if rawSec == "" {
		rawSec = prev.InferenceSecret
	}
	secEnc, err := s.encryptSecret(rawSec)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	nowVal := s.nowParam(time.Now().UTC())

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_deployments
		SET revision = ?, remote_app_id = ?, base_url = ?, inference_secret_enc = ?,
		    lifecycle_state = ?, drain_deadline_at = ?, health_status = ?, last_health_at = ?,
		    published_provider_id = ?, published_model_id = ?, published_route_id = ?,
		    last_error = ?, updated_at = ?
		WHERE id = ?
	`), d.Revision, d.RemoteAppID, d.BaseURL, secEnc,
		string(d.LifecycleState), s.nullableTimeParam(d.DrainDeadlineAt), d.HealthStatus, s.nullableTimeParam(d.LastHealthAt),
		nullableString(d.PublishedProviderID), nullableString(d.PublishedModelID), nullableString(d.PublishedRouteID),
		d.LastError, nowVal, d.ID); err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}

	var stoppedAt any
	if d.LifecycleState == domain.ComputeStateStopped {
		stoppedAt = nowVal
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_revisions
		SET remote_app_id = ?, base_url = ?, provider_id = ?, route_id = ?, state = ?, stopped_at = COALESCE(?, stopped_at)
		WHERE deployment_id = ? AND revision = ?
	`), d.RemoteAppID, d.BaseURL, nullableString(d.PublishedProviderID), nullableString(d.PublishedRouteID),
		string(d.LifecycleState), stoppedAt, d.ID, d.Revision); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if auditAction != "" {
		if err := s.audit(ctx, tx, actor, auditAction, d.ID, map[string]any{
			"lifecycle_state": d.LifecycleState, "revision": d.Revision, "health_status": d.HealthStatus,
		}); err != nil {
			return domain.ComputeDeployment{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.ComputeDeployment{}, err
	}
	return s.GetComputeDeployment(ctx, d.ID, false)
}

// GetComputeDeployment loads a deployment by ID; InferenceSecret is decrypted only when includeSecret is true.
func (s *Store) GetComputeDeployment(ctx context.Context, id string, includeSecret bool) (domain.ComputeDeployment, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
		       inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
		       published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at
		FROM compute_deployments WHERE id = ?
	`), strings.TrimSpace(id))
	return s.scanComputeDeployment(row, includeSecret)
}

// ListComputeDeployments returns all deployments without secrets.
func (s *Store) ListComputeDeployments(ctx context.Context) ([]domain.ComputeDeployment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
		       inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
		       published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at
		FROM compute_deployments ORDER BY created_at DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ComputeDeployment{}
	for rows.Next() {
		item, err := s.scanComputeDeployment(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListComputeRevisions lists immutable revision snapshots for a deployment.
func (s *Store) ListComputeRevisions(ctx context.Context, deploymentID string) ([]domain.ComputeRevision, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, deployment_id, revision, artifact_id, app_name, remote_app_id, base_url, provider_id, route_id, state, created_at, stopped_at
		FROM compute_revisions WHERE deployment_id = ? ORDER BY revision DESC
	`), strings.TrimSpace(deploymentID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ComputeRevision{}
	for rows.Next() {
		var (
			r        domain.ComputeRevision
			pid, rid sql.NullString
			ca, sa   any
		)
		if err := rows.Scan(&r.ID, &r.DeploymentID, &r.Revision, &r.ArtifactID, &r.AppName, &r.RemoteAppID, &r.BaseURL, &pid, &rid, &r.State, &ca, &sa); err != nil {
			return nil, err
		}
		if pid.Valid && pid.String != "" {
			v := pid.String
			r.ProviderID = &v
		}
		if rid.Valid && rid.String != "" {
			v := rid.String
			r.RouteID = &v
		}
		r.CreatedAt = parseSQLTime(ca)
		r.StoppedAt = parseNullableSQLTime(sa)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) scanComputeDeployment(sc rowScanner, includeSecret bool) (domain.ComputeDeployment, error) {
	var (
		d                                 domain.ComputeDeployment
		drv, secEnc, state                string
		drainDL, lastHealth, ca, ua       any
		pubProvID, pubModelID, pubRouteID sql.NullString
	)
	if err := sc.Scan(
		&d.ID, &d.Slug, &d.ConnectionID, &d.ArtifactID, &drv, &d.Revision, &d.AppName, &d.RemoteAppID, &d.BaseURL,
		&secEnc, &state, &drainDL, &d.HealthStatus, &lastHealth,
		&pubProvID, &pubModelID, &pubRouteID, &d.LastError, &ca, &ua,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.ComputeDeployment{}, domain.ErrNotFound
		}
		return domain.ComputeDeployment{}, err
	}
	d.Driver = domain.ComputeDriverType(drv)
	d.LifecycleState = domain.ComputeDeploymentState(state)
	d.HasInferenceSecret = secEnc != ""
	if includeSecret && secEnc != "" {
		plain, err := s.decryptSecret(secEnc)
		if err != nil {
			return domain.ComputeDeployment{}, err
		}
		d.InferenceSecret = plain
	}
	d.DrainDeadlineAt = parseNullableSQLTime(drainDL)
	d.LastHealthAt = parseNullableSQLTime(lastHealth)
	if pubProvID.Valid && pubProvID.String != "" {
		v := pubProvID.String
		d.PublishedProviderID = &v
	}
	if pubModelID.Valid && pubModelID.String != "" {
		v := pubModelID.String
		d.PublishedModelID = &v
	}
	if pubRouteID.Valid && pubRouteID.String != "" {
		v := pubRouteID.String
		d.PublishedRouteID = &v
	}
	d.CreatedAt = parseSQLTime(ca)
	d.UpdatedAt = parseSQLTime(ua)
	return d, nil
}
