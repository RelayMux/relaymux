package store

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// CreateOrGetComputeJob inserts a new compute job or returns the existing job for the same idempotency_key.
// Returns (job, created, error).
func (s *Store) CreateOrGetComputeJob(ctx context.Context, job domain.ComputeJob) (domain.ComputeJob, bool, error) {
	job.IdempotencyKey = strings.TrimSpace(job.IdempotencyKey)
	if job.IdempotencyKey == "" || strings.TrimSpace(job.ConnectionID) == "" || job.Action == "" {
		return domain.ComputeJob{}, false, fmt.Errorf("%w: idempotency_key, connection_id, and action are required", domain.ErrInvalidConfig)
	}
	if existing, err := s.GetComputeJobByIdempotencyKey(ctx, job.IdempotencyKey); err == nil {
		return sameComputeJob(existing, job)
	} else if err != domain.ErrNotFound {
		return domain.ComputeJob{}, false, err
	}

	if job.ID == "" {
		job.ID = newID("cjb")
	}
	if job.Status == "" {
		job.Status = domain.ComputeJobQueued
	}
	if strings.TrimSpace(job.ResultJSON) == "" {
		job.ResultJSON = "{}"
	}
	nowVal := s.nowParam(time.Now().UTC())

	_, err := s.db.ExecContext(ctx, s.rebind(`
		INSERT INTO compute_jobs (
			id, deployment_id, connection_id, revision, action, idempotency_key, status,
			attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?, ?, NULL)
	`), job.ID, nullableString(job.DeploymentID), job.ConnectionID, job.Revision, string(job.Action),
		job.IdempotencyKey, string(job.Status), job.Attempts, job.RemoteRef, job.SanitizedLog,
		job.ResultJSON, job.ErrorMessage, nowVal, nowVal)
	if err != nil {
		// Handle concurrent duplicate idempotency_key race cleanly.
		if existing, getErr := s.GetComputeJobByIdempotencyKey(ctx, job.IdempotencyKey); getErr == nil {
			return sameComputeJob(existing, job)
		}
		return domain.ComputeJob{}, false, classifyDBErr(err)
	}
	created, err := s.GetComputeJob(ctx, job.ID)
	return created, true, err
}

// GetComputeJob fetches a compute job by primary key.
func (s *Store) GetComputeJob(ctx context.Context, id string) (domain.ComputeJob, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, deployment_id, connection_id, revision, action, idempotency_key, status,
		       attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
		FROM compute_jobs WHERE id = ?
	`), strings.TrimSpace(id))
	return scanComputeJob(row)
}

// GetComputeJobByIdempotencyKey fetches a compute job by its unique idempotency key.
func (s *Store) GetComputeJobByIdempotencyKey(ctx context.Context, key string) (domain.ComputeJob, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, deployment_id, connection_id, revision, action, idempotency_key, status,
		       attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
		FROM compute_jobs WHERE idempotency_key = ?
	`), strings.TrimSpace(key))
	return scanComputeJob(row)
}

// ListComputeJobs returns recent compute jobs filtered optionally by deploymentID.
func (s *Store) ListComputeJobs(ctx context.Context, deploymentID string, limit int) ([]domain.ComputeJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		q    string
		args []any
	)
	if id := strings.TrimSpace(deploymentID); id != "" {
		q = `
			SELECT id, deployment_id, connection_id, revision, action, idempotency_key, status,
			       attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
			FROM compute_jobs WHERE deployment_id = ? ORDER BY created_at DESC, id DESC LIMIT ?
		`
		args = []any{id, limit}
	} else {
		q = `
			SELECT id, deployment_id, connection_id, revision, action, idempotency_key, status,
			       attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
			FROM compute_jobs ORDER BY created_at DESC, id DESC LIMIT ?
		`
		args = []any{limit}
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ComputeJob{}
	for rows.Next() {
		item, err := scanComputeJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// FindUnconfirmedDeploymentJob checks whether a deployment has a running or needs_reconcile job
// whose remote side effects must be reconciled before any retry is permitted.
func (s *Store) FindUnconfirmedDeploymentJob(ctx context.Context, deploymentID string) (domain.ComputeJob, bool, error) {
	row := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, deployment_id, connection_id, revision, action, idempotency_key, status,
		       attempts, remote_ref, sanitized_log, result_json, error_message, lease_until, created_at, updated_at, completed_at
		FROM compute_jobs
		WHERE deployment_id = ? AND action IN ('deploy', 'stop') AND status IN ('running', 'needs_reconcile')
		ORDER BY created_at DESC LIMIT 1
	`), strings.TrimSpace(deploymentID))
	job, err := scanComputeJob(row)
	if err == domain.ErrNotFound {
		return domain.ComputeJob{}, false, nil
	}
	if err != nil {
		return domain.ComputeJob{}, false, err
	}
	return job, true, nil
}

// MarkInFlightComputeJobsForReconcile runs on boot/restart recovery: transitions any interrupted
// running jobs to needs_reconcile rather than assuming failure or blindly retrying.
func (s *Store) MarkInFlightComputeJobsForReconcile(ctx context.Context) (int64, error) {
	nowVal := s.nowParam(time.Now().UTC())
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE compute_jobs
		SET status = 'needs_reconcile', lease_until = NULL, updated_at = ?
		WHERE status = 'running'
	`), nowVal)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// StartComputeJob atomically claims a queued job as running with a bounded lease.
func (s *Store) StartComputeJob(ctx context.Context, id string, leaseUntil time.Time) (bool, error) {
	nowVal := s.nowParam(time.Now().UTC())
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE compute_jobs
		SET status = 'running', attempts = attempts + 1, lease_until = ?, updated_at = ?
		WHERE id = ? AND status = 'queued'
	`), s.nowParam(leaseUntil), nowVal, strings.TrimSpace(id))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// MarkComputeJobNeedsReconcile marks an unconfirmed remote action so restart/reconcile resolves it safely.
func (s *Store) MarkComputeJobNeedsReconcile(ctx context.Context, id, remoteRef, sanitizedLog, errMsg string) error {
	nowVal := s.nowParam(time.Now().UTC())
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE compute_jobs
		SET status = 'needs_reconcile', remote_ref = COALESCE(NULLIF(?, ''), remote_ref),
		    sanitized_log = ?, error_message = ?, lease_until = NULL, updated_at = ?
		WHERE id = ? AND status IN ('queued', 'running', 'needs_reconcile')
	`), strings.TrimSpace(remoteRef), sanitizedLog, errMsg, nowVal, strings.TrimSpace(id))
	return err
}

// FinishComputeJob transitions a job into terminal succeeded or failed state.
func (s *Store) FinishComputeJob(ctx context.Context, id string, status domain.ComputeJobStatus, remoteRef, sanitizedLog, resultJSON, errMsg string) error {
	if !status.IsTerminal() {
		return fmt.Errorf("%w: finish requires terminal status", domain.ErrInvalidConfig)
	}
	if strings.TrimSpace(resultJSON) == "" {
		resultJSON = "{}"
	}
	nowVal := s.nowParam(time.Now().UTC())
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE compute_jobs
		SET status = ?, remote_ref = COALESCE(NULLIF(?, ''), remote_ref),
		    sanitized_log = ?, result_json = ?, error_message = ?, lease_until = NULL,
		    updated_at = ?, completed_at = ?
		WHERE id = ?
	`), string(status), strings.TrimSpace(remoteRef), sanitizedLog, resultJSON, errMsg, nowVal, nowVal, strings.TrimSpace(id))
	return err
}

func scanComputeJob(sc rowScanner) (domain.ComputeJob, error) {
	var (
		j              domain.ComputeJob
		depID          sql.NullString
		action, status string
		lu, ca, ua, co any
	)
	if err := sc.Scan(
		&j.ID, &depID, &j.ConnectionID, &j.Revision, &action, &j.IdempotencyKey, &status,
		&j.Attempts, &j.RemoteRef, &j.SanitizedLog, &j.ResultJSON, &j.ErrorMessage, &lu, &ca, &ua, &co,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.ComputeJob{}, domain.ErrNotFound
		}
		return domain.ComputeJob{}, err
	}
	if depID.Valid && depID.String != "" {
		v := depID.String
		j.DeploymentID = &v
	}
	j.Action = domain.ComputeJobAction(action)
	j.Status = domain.ComputeJobStatus(status)
	j.LeaseUntil = parseNullableSQLTime(lu)
	j.CreatedAt = parseSQLTime(ca)
	j.UpdatedAt = parseSQLTime(ua)
	j.CompletedAt = parseNullableSQLTime(co)
	return j, nil
}

func nullableString(p *string) any {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return v
}

func sameComputeJob(prev, job domain.ComputeJob) (domain.ComputeJob, bool, error) {
	if prev.ConnectionID != job.ConnectionID || prev.Action != job.Action || prev.Revision != job.Revision || !reflect.DeepEqual(prev.DeploymentID, job.DeploymentID) {
		return domain.ComputeJob{}, false, domain.ErrConflict
	}
	return prev, false, nil
}

// Serialize claims per revision, including concurrent submissions with different keys.
// The state comparison closes the gap between preflight and taking the lock.
func (s *Store) ClaimMutation(ctx context.Context, j domain.ComputeJob, d domain.ComputeDeployment, until time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.claimMutationTx(ctx, tx, j, d, until); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) claimMutationTx(ctx context.Context, tx *sql.Tx, j domain.ComputeJob, d domain.ComputeDeployment, until time.Time) error {
	result, err := tx.ExecContext(ctx, s.rebind(`UPDATE compute_deployments SET lifecycle_state=lifecycle_state WHERE id=? AND revision=? AND lifecycle_state=? AND COALESCE(published_route_id,'')=COALESCE(?,'')`), d.ID, d.Revision, d.LifecycleState, nullableString(d.PublishedRouteID))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return domain.ErrConflict
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_jobs WHERE deployment_id=? AND ((action IN ('deploy','stop') AND status IN ('running','needs_reconcile')) OR (action='health_check' AND (status='running' OR (status='needs_reconcile' AND idempotency_key LIKE 'trial-%'))))`), d.ID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return domain.ErrReconcileRequired
	}
	result, err = tx.ExecContext(ctx, s.rebind(`UPDATE compute_jobs SET status='running',attempts=attempts+1,lease_until=?,updated_at=? WHERE id=? AND deployment_id=? AND revision=? AND status='queued'`), s.nowParam(until), s.nowParam(time.Now()), j.ID, d.ID, d.Revision)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return domain.ErrConflict
	}
	return nil
}
