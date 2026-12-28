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

	// A provider may update an existing service by name. Prevent another
	// revision from claiming that name while it still serves old requests.
	var connection, connDriver, connNS string
	q := "SELECT id, driver, namespace_prefix FROM compute_connections WHERE id=?"
	if s.driver == DriverPostgres {
		q += " FOR UPDATE"
	}
	if err = tx.QueryRowContext(ctx, s.rebind(q), d.ConnectionID).Scan(&connection, &connDriver, &connNS); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if d.PreviousDeploymentID != "" {
		if err := s.inheritDeploymentRevision(ctx, tx, &d); err != nil {
			return domain.ComputeDeployment{}, err
		}
	}
	d.ScaledownSyncStatus = domain.ScaledownInherited
	if d.ScaledownWindowOverride != nil {
		if connDriver != string(domain.ComputeDriverModal) || !domain.ValidScaledownWindow(*d.ScaledownWindowOverride) {
			return domain.ComputeDeployment{}, domain.ErrInvalidConfig
		}
		d.ScaledownSyncStatus = domain.ScaledownPending
	}
	d.ResourceNamespace = ""
	if connDriver == string(domain.ComputeDriverModal) {
		d.ResourceNamespace = connNS
	}
	var duplicates int
	if err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_deployments WHERE connection_id=? AND app_name=? AND lifecycle_state<>'stopped'`), connection, d.AppName).Scan(&duplicates); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if duplicates != 0 {
		return domain.ComputeDeployment{}, domain.ErrConflict
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_deployments (
			id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
			inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
			published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at, resource_namespace,
            scaledown_window_override, scaledown_sync_status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, NULL, NULL, NULL, NULL, '', ?, ?, ?, ?, ?)
	`), d.ID, d.Slug, d.ConnectionID, d.ArtifactID, string(d.Driver), d.Revision, d.AppName,
		d.RemoteAppID, d.BaseURL, secEnc, string(d.LifecycleState), d.HealthStatus, nowVal, nowVal, d.ResourceNamespace, d.ScaledownWindowOverride, string(d.ScaledownSyncStatus)); err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_revisions (
			id, deployment_id, revision, artifact_id, app_name, remote_app_id, base_url, provider_id, route_id, state, created_at, stopped_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, NULL, NULL, 'created', ?, NULL)
	`), newID("crv"), d.ID, d.Revision, d.ArtifactID, d.AppName, d.RemoteAppID, d.BaseURL, nowVal); err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}
	if d.Series == "" {
		d.Series = d.ID
	}
	if err := s.bindRevision(ctx, tx, d); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if err := s.audit(ctx, tx, actor, "compute.deployment.create", d.ID, map[string]any{
		"slug": d.Slug, "driver": d.Driver, "artifact_id": d.ArtifactID, "app_name": d.AppName,
	}); err != nil {
		return domain.ComputeDeployment{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ComputeDeployment{}, err
	}
	s.invalidateHot(hotComputeRouteSet)
	return s.GetComputeDeployment(ctx, d.ID, false)
}

// UpdateComputeDeployment updates mutable deployment state and syncs the active revision row atomically.
func (s *Store) UpdateComputeDeployment(ctx context.Context, actor domain.Actor, auditAction string, d domain.ComputeDeployment) (domain.ComputeDeployment, error) {
	prev, err := s.GetComputeDeployment(ctx, d.ID, true)
	if err != nil {
		return domain.ComputeDeployment{}, err
	}
	if prev.LifecycleState == domain.ComputeStateStopped && d.LifecycleState != domain.ComputeStateStopped || prev.LifecycleState == domain.ComputeStateDraining && d.LifecycleState != domain.ComputeStateDraining && d.LifecycleState != domain.ComputeStateStopped {
		return domain.ComputeDeployment{}, domain.ErrConflict
	}
	if prev.Revision != d.Revision || prev.ConnectionID != d.ConnectionID || prev.ArtifactID != d.ArtifactID || prev.AppName != d.AppName || prev.Driver != d.Driver {
		return domain.ComputeDeployment{}, domain.ErrConflict
	}
	remoteChanged := d.RemoteAppID != prev.RemoteAppID && prev.RemoteAppID != prev.AppName
	secretChanged := d.InferenceSecret != "" && prev.InferenceSecret != d.InferenceSecret
	if prev.PublishedRouteID != nil && (d.PublishedRouteID == nil || *d.PublishedRouteID != *prev.PublishedRouteID ||
		d.BaseURL != prev.BaseURL || remoteChanged || secretChanged) {
		return domain.ComputeDeployment{}, domain.ErrConflict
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

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_deployments
		SET revision = ?, remote_app_id = ?, base_url = ?, inference_secret_enc = ?,
		    lifecycle_state = ?, drain_deadline_at = ?, health_status = ?, last_health_at = ?,
		    published_provider_id = ?, published_model_id = ?, published_route_id = ?,
		    last_error = ?, updated_at = ?,
            scaledown_sync_status = CASE WHEN ? = 'deploying' AND scaledown_sync_status <> 'inherited'
                THEN 'pending' ELSE scaledown_sync_status END
		WHERE id = ? AND lifecycle_state=? AND COALESCE(published_route_id,'')=COALESCE(?,'')
	`), d.Revision, d.RemoteAppID, d.BaseURL, secEnc,
		string(d.LifecycleState), s.nullableTimeParam(d.DrainDeadlineAt), d.HealthStatus, s.nullableTimeParam(d.LastHealthAt),
		nullableString(d.PublishedProviderID), nullableString(d.PublishedModelID), nullableString(d.PublishedRouteID),
		d.LastError, nowVal, string(d.LifecycleState), d.ID, string(prev.LifecycleState), nullableString(prev.PublishedRouteID))
	if err != nil {
		return domain.ComputeDeployment{}, classifyDBErr(err)
	}

	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.ComputeDeployment{}, domain.ErrConflict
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
	s.invalidateHot(hotComputeRouteSet)
	return s.GetComputeDeployment(ctx, d.ID, false)
}

// DeleteComputeDeployment permanently removes a confirmed stopped deployment record and its
// compute child history while preserving historical model routes, providers, and billing records.
func (s *Store) DeleteComputeDeployment(ctx context.Context, actor domain.Actor, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	lockQ := `SELECT slug, app_name, artifact_id, remote_app_id, lifecycle_state, published_provider_id, published_route_id FROM compute_deployments WHERE id = ?`
	if s.driver == DriverPostgres {
		lockQ += ` FOR UPDATE`
	}
	var (
		slug, appName, artifactID, remoteAppID, state string
		pubProviderID, pubRouteID                     sql.NullString
	)
	if err := tx.QueryRowContext(ctx, s.rebind(lockQ), id).Scan(&slug, &appName, &artifactID, &remoteAppID, &state, &pubProviderID, &pubRouteID); err != nil {
		if err == sql.ErrNoRows {
			return domain.ErrNotFound
		}
		return err
	}
	if domain.ComputeDeploymentState(state) != domain.ComputeStateStopped {
		return fmt.Errorf("%w: only stopped deployments can be deleted", domain.ErrConflict)
	}
	var activeJobs int
	if err := tx.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*) FROM compute_jobs
		WHERE deployment_id = ? AND status IN ('queued', 'running', 'needs_reconcile')
	`), id).Scan(&activeJobs); err != nil {
		return err
	}
	if activeJobs > 0 {
		return fmt.Errorf("%w: deployment still has active or unconfirmed jobs", domain.ErrConflict)
	}
	var activeExecs int
	if err := tx.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*) FROM compute_executions
		WHERE deployment_id = ? AND phase NOT IN ('completed', 'failed')
	`), id).Scan(&activeExecs); err != nil {
		return err
	}
	if activeExecs > 0 {
		return fmt.Errorf("%w: deployment still has active executions", domain.ErrConflict)
	}
	if pubRouteID.Valid && strings.TrimSpace(pubRouteID.String) != "" {
		var activeRoutes int
		if err := tx.QueryRowContext(ctx, s.rebind(`
			SELECT COUNT(*) FROM model_routes
			WHERE id = ? AND (enabled = ? OR drain_state = 'draining')
		`), strings.TrimSpace(pubRouteID.String), true).Scan(&activeRoutes); err != nil {
			return err
		}
		if activeRoutes > 0 {
			return fmt.Errorf("%w: published route is still active or draining", domain.ErrConflict)
		}
	}

	for _, stmt := range []string{
		`DELETE FROM compute_executions WHERE deployment_id = ?`,
		`DELETE FROM compute_revision_plans WHERE deployment_id = ?`,
		`DELETE FROM compute_jobs WHERE deployment_id = ?`,
		`DELETE FROM compute_revisions WHERE deployment_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, s.rebind(stmt), id); err != nil {
			return classifyDBErr(err)
		}
	}
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM compute_deployments WHERE id = ? AND lifecycle_state = 'stopped'`), id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.ErrConflict
	}

	// Archive and disable the orphaned managed provider so recreating and republishing
	// a deployment with the same slug/app_name never collides on providers.name UNIQUE,
	// while keeping historical provider ID references intact for usage_records and async_tasks.
	archivedProvider := false
	if pubProviderID.Valid && strings.TrimSpace(pubProviderID.String) != "" {
		provID := strings.TrimSpace(pubProviderID.String)
		var sharedDeps, enabledRoutes int
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_deployments WHERE published_provider_id = ?`), provID).Scan(&sharedDeps); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM model_routes WHERE provider_id = ? AND (enabled = ? OR drain_state = 'draining')`), provID, true).Scan(&enabledRoutes); err != nil {
			return err
		}
		if sharedDeps == 0 && enabledRoutes == 0 {
			var curName string
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT name FROM providers WHERE id = ?`), provID).Scan(&curName); err == nil {
				suffix := strings.TrimPrefix(id, "cdp_")
				if len(suffix) > 8 {
					suffix = suffix[:8]
				}
				archivedName := fmt.Sprintf("%s-archived-%s", curName, suffix)
				if _, err := tx.ExecContext(ctx, s.rebind(`
					UPDATE providers SET name = ?, enabled = ?, updated_at = ? WHERE id = ?
				`), archivedName, false, s.nowParam(time.Now().UTC()), provID); err != nil {
					return classifyDBErr(err)
				}
				archivedProvider = true
			} else if err != sql.ErrNoRows {
				return err
			}
		}
	}

	if err := s.audit(ctx, tx, actor, "compute.deployment.delete", id, map[string]any{
		"slug": slug, "app_name": appName, "artifact_id": artifactID, "remote_app_id": remoteAppID,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotComputeRouteSet)
	if archivedProvider {
		s.invalidateHot(hotProvider, hotRoutes)
	}
	return nil
}

// GetComputeDeployment loads a deployment by ID; InferenceSecret is decrypted only when includeSecret is true.
func (s *Store) GetComputeDeployment(ctx context.Context, id string, includeSecret bool) (domain.ComputeDeployment, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
		       inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
		       published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at,
           (SELECT series FROM compute_revision_plans WHERE deployment_id=compute_deployments.id),
           COALESCE((SELECT lease_id FROM compute_revision_plans WHERE deployment_id=compute_deployments.id),''), resource_namespace,
           scaledown_window_override, scaledown_window_observed, scaledown_sync_status, scaledown_sync_error, scaledown_synced_at
		FROM compute_deployments WHERE id = ?
	`), strings.TrimSpace(id))
	return s.scanComputeDeployment(row, includeSecret)
}

// ListComputeDeployments returns all deployments without secrets.
func (s *Store) ListComputeDeployments(ctx context.Context) ([]domain.ComputeDeployment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, slug, connection_id, artifact_id, driver, revision, app_name, remote_app_id, base_url,
		       inference_secret_enc, lifecycle_state, drain_deadline_at, health_status, last_health_at,
		       published_provider_id, published_model_id, published_route_id, last_error, created_at, updated_at,
           (SELECT series FROM compute_revision_plans WHERE deployment_id=compute_deployments.id),
           COALESCE((SELECT lease_id FROM compute_revision_plans WHERE deployment_id=compute_deployments.id),''), resource_namespace,
           scaledown_window_override, scaledown_window_observed, scaledown_sync_status, scaledown_sync_error, scaledown_synced_at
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
		FROM compute_revisions WHERE deployment_id IN (
            SELECT deployment_id FROM compute_revision_plans WHERE series=(SELECT series FROM compute_revision_plans WHERE deployment_id=?)
        ) ORDER BY revision DESC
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
		d                                        domain.ComputeDeployment
		drv, secEnc, state, scaledownStatus      string
		drainDL, lastHealth, ca, ua, scaledownAt any
		pubProvID, pubModelID, pubRouteID        sql.NullString
	)
	if err := sc.Scan(
		&d.ID, &d.Slug, &d.ConnectionID, &d.ArtifactID, &drv, &d.Revision, &d.AppName, &d.RemoteAppID, &d.BaseURL,
		&secEnc, &state, &drainDL, &d.HealthStatus, &lastHealth,
		&pubProvID, &pubModelID, &pubRouteID, &d.LastError, &ca, &ua, &d.Series, &d.LeaseID, &d.ResourceNamespace,
		&d.ScaledownWindowOverride, &d.ScaledownWindowObserved, &scaledownStatus, &d.ScaledownSyncError, &scaledownAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.ComputeDeployment{}, domain.ErrNotFound
		}
		return domain.ComputeDeployment{}, err
	}
	d.Driver = domain.ComputeDriverType(drv)
	d.LifecycleState = domain.ComputeDeploymentState(state)
	d.ScaledownSyncStatus = domain.ScaledownSyncStatus(scaledownStatus)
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
	d.ScaledownSyncedAt = parseNullableSQLTime(scaledownAt)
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
