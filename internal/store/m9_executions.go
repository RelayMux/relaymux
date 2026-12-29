package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Execution identifies a single call independently of its customer's terminal state.
// Neither payloads nor object permissions belong in this table.
type Execution struct {
	Request, Deployment, Artifact, Route, Owner, Digest, Phase, Handle string
	Revision                                                           int
	Deadline, Heartbeat                                                int64
}

func (e Execution) Key() string {
	key, _ := domain.ContentDigest([]any{e.Deployment, e.Revision, e.Request})
	return key
}

func (e Execution) Terminal() bool { return e.Phase == "completed" || e.Phase == "failed" }

func (s *Store) ManagedTarget(ctx context.Context, route, provider string) (Execution, domain.DeploymentTarget, error) {
	var e Execution
	var t domain.DeploymentTarget
	var raw string
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT d.id,d.revision,d.artifact_id,b.target_json FROM compute_deployments d
 JOIN compute_builds b ON b.artifact_id=d.artifact_id WHERE d.published_route_id=? OR d.published_provider_id=?`), route, provider).Scan(&e.Deployment, &e.Revision, &e.Artifact, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return e, t, nil
	}
	if err != nil {
		return e, t, err
	}
	err = json.Unmarshal([]byte(raw), &t)
	e.Route = route
	return e, t, err
}

// IsPublishedManagedProvider reports whether providerID is published by a managed compute deployment.
func (s *Store) IsPublishedManagedProvider(ctx context.Context, providerID string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_deployments WHERE published_provider_id=?`), providerID).Scan(&count)
	return count > 0, err
}

const executionFields = `request_id,deployment_id,revision,artifact_id,route_id,owner_id,input_digest,deadline,phase,handle,heartbeat`

func scanExecution(row rowScanner) (Execution, error) {
	var e Execution
	err := row.Scan(&e.Request, &e.Deployment, &e.Revision, &e.Artifact, &e.Route, &e.Owner, &e.Digest, &e.Deadline, &e.Phase, &e.Handle, &e.Heartbeat)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	return e, err
}

func (s *Store) Execution(ctx context.Context, id string) (Execution, error) {
	return scanExecution(s.db.QueryRowContext(ctx, s.rebind("SELECT "+executionFields+" FROM compute_executions WHERE request_id=?"), id))
}

// Reserve the intent together with the task transition. An expired holder may
// observe the same key but can never create a second intent or resend it.
func (s *Store) ReserveExecution(ctx context.Context, e Execution, task domain.AsyncTask) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if task.LeaseUntil == nil || task.RequestID != e.Request || task.ID != e.Owner || task.RouteID != e.Route {
		return domain.ErrConflict
	}
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE async_tasks SET status='submitting',upstream_task_id=request_id WHERE id=? AND status='queued' AND lease_until=? AND timeout_at>?
 AND request_id=? AND route_id=? AND EXISTS (SELECT 1 FROM supplier_attempts a WHERE a.request_id=async_tasks.request_id
 AND a.route_id=async_tasks.route_id AND a.provider_id=async_tasks.provider_id AND a.status='pending' AND a.cost_snapshot_json<>'{}')`), task.ID, s.nowParam(*task.LeaseUntil), s.nowParam(time.Now()), e.Request, e.Route)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return domain.ErrConflict
	}
	if err = s.insertExecution(ctx, tx, e); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ClaimTrial(ctx context.Context, a domain.Actor, j domain.ComputeJob, d domain.ComputeDeployment, e Execution) error {
	if d.PublishedRouteID != nil || e.Owner != j.ID || e.Deployment != d.ID || e.Revision != d.Revision || e.Artifact != d.ArtifactID || e.Route != "" || j.IdempotencyKey != "trial-"+e.Request {
		return domain.ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.claimMutationTx(ctx, tx, j, d, time.Unix(e.Deadline, 0)); err != nil {
		return err
	}
	if err = s.audit(ctx, tx, a, "compute.deployment.trial", d.ID, nil); err != nil {
		return err
	}
	if err = s.insertExecution(ctx, tx, e); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) insertExecution(ctx context.Context, tx *sql.Tx, e Execution) error {
	_, err := tx.ExecContext(ctx, s.rebind("INSERT INTO compute_executions ("+executionFields+") VALUES(?,?,?,?,?,?,?,?,'dispatch','',?)"), e.Request, e.Deployment, e.Revision, e.Artifact, e.Route, e.Owner, e.Digest, e.Deadline, time.Now().Unix())
	if err != nil {
		return classifyDBErr(err)
	}
	return nil
}

func (s *Store) RecordExecution(ctx context.Context, e Execution, phase, handle string, at int64) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_executions SET
 phase=CASE WHEN phase='running' AND ? IN ('accepted','unknown') THEN phase ELSE ? END,
 handle=COALESCE(NULLIF(?,''),handle),heartbeat=CASE WHEN heartbeat<? THEN ? ELSE heartbeat END
 WHERE request_id=? AND input_digest=? AND phase NOT IN ('completed','failed')`), phase, phase, handle, at, at, e.Request, e.Digest)
	return err
}

func (s *Store) RenewDispatch(ctx context.Context, e Execution, old, next time.Time, finish bool) error {
	q := `UPDATE async_tasks SET lease_until=? WHERE id=? AND status='submitting' AND lease_until=? AND timeout_at>?`
	if finish {
		q = `UPDATE async_tasks SET next_poll_at=?,status='in_progress',lease_until=NULL WHERE id=? AND status='submitting' AND lease_until=? AND timeout_at>?`
	}
	res, err := s.db.ExecContext(ctx, s.rebind(q), s.nowParam(next), e.Owner, s.nowParam(old), s.nowParam(time.Now()))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); n != 1 || err != nil {
		return domain.ErrConflict
	}
	return nil
}

func (s *Store) DueExecutions(ctx context.Context, now time.Time) ([]Execution, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+executionFields+` FROM compute_executions x WHERE cleaned=0 AND
 ((deadline<? AND phase IN ('completed','failed')) OR (route_id<>'' AND phase NOT IN ('completed','failed')
 AND EXISTS(SELECT 1 FROM async_tasks a WHERE a.id=x.owner_id AND a.status IN ('cancelled','failed'))))
 ORDER BY heartbeat LIMIT 20`), now.Add(-24*time.Hour).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
func (s *Store) CleanExecution(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_executions SET cleaned=1 WHERE request_id=? AND phase IN ('completed','failed')`), id)
	return err
}

// Only opaque IDs and execution status are visible to deployment operators.
type PendingExecution struct {
	Owner     string `json:"owner"`
	Trial     bool   `json:"trial"`
	Phase     string `json:"phase"`
	Handle    string `json:"handle"`
	Heartbeat int64  `json:"heartbeat"`
	Deadline  int64  `json:"deadline"`
}

func (s *Store) PendingExecutions(ctx context.Context, id string) ([]PendingExecution, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT owner_id,route_id='',phase,handle,heartbeat,deadline FROM compute_executions x
 WHERE deployment_id=? AND (phase NOT IN ('completed','failed') OR EXISTS (SELECT 1 FROM compute_jobs j WHERE j.id=x.owner_id AND j.status IN ('running','needs_reconcile')))
 ORDER BY deadline LIMIT 100`), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PendingExecution{}
	for rows.Next() {
		var v PendingExecution
		if err = rows.Scan(&v.Owner, &v.Trial, &v.Phase, &v.Handle, &v.Heartbeat, &v.Deadline); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
