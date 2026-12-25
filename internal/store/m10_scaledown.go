package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) inheritDeploymentRevision(ctx context.Context, tx *sql.Tx, d *domain.ComputeDeployment) error {
	q := `SELECT p.series, d.revision, d.connection_id, d.driver, d.scaledown_window_override
		FROM compute_deployments d JOIN compute_revision_plans p ON p.deployment_id=d.id WHERE d.id=?`
	if s.driver == DriverPostgres {
		q += " FOR UPDATE OF d"
	}
	var connID, driver string
	var override *int
	err := tx.QueryRowContext(ctx, s.rebind(q), d.PreviousDeploymentID).Scan(&d.Series, &d.Revision, &connID, &driver, &override)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return err
	}
	d.Revision++
	if connID == d.ConnectionID && driver == string(d.Driver) && d.Driver == domain.ComputeDriverModal && d.ScaledownWindowOverride == nil {
		d.ScaledownWindowOverride = override
	}
	return nil
}

// ClaimDeploymentScaledown serializes save/apply/read across gateway processes.
// A lease outlives the launcher task so an abandoned caller cannot overlap a retry.
func (s *Store) ClaimDeploymentScaledown(ctx context.Context, id string) (func() error, error) {
	key, owner := "compute_scaledown_lock:"+id, newID("op")
	now := time.Now().UTC().Truncate(time.Second)
	res, err := s.db.ExecContext(ctx, s.rebind(`
		INSERT INTO settings (key, value_json, revision, updated_by, updated_at)
		VALUES (?, '{}', 1, ?, ?) ON CONFLICT(key) DO UPDATE
		SET updated_by=excluded.updated_by, updated_at=excluded.updated_at WHERE settings.updated_at <= ?
	`), key, owner, s.nowParam(now.Add(6*time.Minute)), s.nowParam(now))
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return nil, domain.ErrConflict
	}
	return func() error {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, err := s.db.ExecContext(release, s.rebind(`DELETE FROM settings WHERE key=? AND updated_by=?`), key, owner)
		return err
	}, nil
}

// UpdateDeploymentScaledown persists desired and observed settings without changing lifecycle state.
func (s *Store) UpdateDeploymentScaledown(ctx context.Context, actor domain.Actor, d domain.ComputeDeployment) (domain.ComputeDeployment, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE compute_deployments SET scaledown_window_override=?, scaledown_window_observed=?,
			scaledown_sync_status=?, scaledown_sync_error=?, scaledown_synced_at=?
		WHERE id=? AND revision=? AND connection_id=? AND remote_app_id=?
		  AND (lifecycle_state=? OR (lifecycle_state IN ('deployed','healthy','published')
		       AND ? IN ('deployed','healthy','published')))
	`), d.ScaledownWindowOverride, d.ScaledownWindowObserved, string(d.ScaledownSyncStatus), d.ScaledownSyncError,
		s.nullableTimeParam(d.ScaledownSyncedAt), d.ID, d.Revision, d.ConnectionID, d.RemoteAppID, string(d.LifecycleState), string(d.LifecycleState))
	if err != nil {
		return d, classifyDBErr(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return d, domain.ErrConflict
	}
	if err := s.audit(ctx, tx, actor, "compute.deployment.scaledown", d.ID, map[string]any{
		"override": d.ScaledownWindowOverride, "observed": d.ScaledownWindowObserved, "status": d.ScaledownSyncStatus,
	}); err != nil {
		return d, err
	}
	if err := tx.Commit(); err != nil {
		return d, err
	}
	return s.GetComputeDeployment(ctx, d.ID, false)
}
