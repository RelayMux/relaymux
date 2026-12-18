package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) bindRevision(ctx context.Context, tx *sql.Tx, d domain.ComputeDeployment) error {
	var target sql.NullString
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT b.target_json FROM compute_artifacts a LEFT JOIN compute_builds b ON b.artifact_id=a.id WHERE a.id=? AND a.driver=?`), d.ArtifactID, d.Driver).Scan(&target)
	if err != nil {
		return err
	}
	var t domain.DeploymentTarget
	if target.Valid && (json.Unmarshal([]byte(target.String), &t) != nil || t.ConnectionID != d.ConnectionID || t.Driver != d.Driver) {
		return domain.ErrInvalidConfig
	}
	if (t.Mode == domain.Dedicated) != (d.LeaseID != "") {
		return domain.ErrInvalidConfig
	}
	if d.LeaseID != "" {
		// Taking the lease row lock serializes new users against release.
		result, err := tx.ExecContext(ctx, s.rebind(`UPDATE compute_leases SET state=state WHERE id=? AND state='active' AND connection_id=? AND target_json=?`), d.LeaseID, d.ConnectionID, target.String)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errors.Join(domain.ErrConflict, err)
		}
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_revision_plans(deployment_id,series,revision,artifact_id,lease_id) VALUES(?,?,?,?,NULLIF(?,''))`), d.ID, d.Series, d.Revision, d.ArtifactID, d.LeaseID)
	if err != nil {
		return classifyDBErr(err)
	}
	return nil
}

func (s *Store) GetResourceLease(ctx context.Context, id string) (domain.ResourceLease, error) {
	var l domain.ResourceLease
	var target string
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT id,connection_id,target_json,COALESCE(remote_id,''),COALESCE(volume_id,''),state,pending_action,cost_micro FROM compute_leases WHERE id=?`), id).Scan(&l.ID, &l.ConnectionID, &target, &l.RemoteID, &l.VolumeID, &l.State, &l.PendingAction, &l.CostMicro)
	if errors.Is(err, sql.ErrNoRows) {
		return l, domain.ErrNotFound
	}
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal([]byte(target), &l.Target)
}

// ClaimLeaseAction records the intent before issuing any remote mutation.
// A lost response leaves an observable intent which only observation may resolve.
func (s *Store) ClaimLeaseAction(ctx context.Context, a domain.Actor, l domain.ResourceLease, action string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var result sql.Result
	switch action {
	case "acquire":
		target, err := json.Marshal(l.Target)
		if err != nil {
			return false, err
		}
		result, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_leases(id,connection_id,target_json,state,pending_action) VALUES(?,?,?,'acquiring','acquire') ON CONFLICT(id) DO NOTHING`), l.ID, l.ConnectionID, string(target))
		if err != nil {
			return false, err
		}
	case "release":
		result, err = tx.ExecContext(ctx, s.rebind(`UPDATE compute_leases SET state='releasing',pending_action='release' WHERE id=? AND state='active'`), l.ID)
		if err != nil {
			return false, err
		}
		var n int
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM compute_revision_plans p JOIN compute_deployments d ON d.id=p.deployment_id WHERE p.lease_id=? AND d.lifecycle_state<>'stopped'`), l.ID).Scan(&n)
		if err != nil {
			return false, err
		}
		if n != 0 {
			return false, domain.ErrConflict
		}
	case "delete_volume":
		result, err = tx.ExecContext(ctx, s.rebind(`UPDATE compute_leases SET state='deleting_volume',pending_action='delete_volume' WHERE id=? AND state='released' AND volume_id IS NOT NULL`), l.ID)
		if err != nil {
			return false, err
		}
	default:
		return false, domain.ErrUnsupportedAction
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err = s.audit(ctx, tx, a, "compute.lease."+action, l.ID, nil); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) ConfirmLeaseAction(ctx context.Context, a domain.Actor, l domain.ResourceLease) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE compute_leases SET state=?,remote_id=NULLIF(?,''),volume_id=NULLIF(?,''),cost_micro=?,pending_action='' WHERE id=? AND pending_action=? AND pending_action<>''`), l.State, l.RemoteID, l.VolumeID, l.CostMicro, l.ID, l.PendingAction)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(domain.ErrConflict, err)
	}
	if err = s.audit(ctx, tx, a, "compute.lease.confirm", l.ID, map[string]string{"state": l.State}); err != nil {
		return err
	}
	return tx.Commit()
}
