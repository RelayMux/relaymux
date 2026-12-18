package store

import (
	"context"
	"encoding/json"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) ResourceLeases(ctx context.Context) ([]domain.ResourceLease, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,connection_id,target_json,COALESCE(remote_id,''),COALESCE(volume_id,''),state,pending_action,cost_micro FROM compute_leases ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []domain.ResourceLease{}
	for rows.Next() {
		var l domain.ResourceLease
		var raw string
		if err = rows.Scan(&l.ID, &l.ConnectionID, &raw, &l.RemoteID, &l.VolumeID, &l.State, &l.PendingAction, &l.CostMicro); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &l.Target); err != nil {
			return nil, err
		}
		result = append(result, l)
	}
	return result, rows.Err()
}

func (s *Store) RecordLeaseBill(ctx context.Context, a domain.Actor, l domain.ResourceLease) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, s.rebind(`UPDATE compute_leases SET cost_micro=? WHERE id=? AND remote_id=? AND cost_micro<=?`), l.CostMicro, l.ID, l.RemoteID, l.CostMicro)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return domain.ErrConflict
	}
	if err = s.audit(ctx, tx, a, "compute.lease.billing", l.ID, map[string]int64{"cost_micro": l.CostMicro}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AuditTrial(ctx context.Context, a domain.Actor, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.audit(ctx, tx, a, "compute.deployment.trial", id, nil); err != nil {
		return err
	}
	return tx.Commit()
}
