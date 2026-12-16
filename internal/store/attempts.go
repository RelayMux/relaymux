package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Record before dispatch so failover cannot erase an earlier purchase whose
// eventual invoice is still unknown. The caller supplies only a price snapshot.
func (s *Store) StartAttempt(ctx context.Context, a domain.SupplierAttempt) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`
  INSERT INTO supplier_attempts(request_id,attempt,route_id,provider_id,cost_revision,
    cost_snapshot_json,currency,fx_id,rate_ppm,status,created_at)
  VALUES(?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),NULLIF(?,0),'pending',?)`),
		a.RequestID, a.Attempt, a.RouteID, a.ProviderID, a.Revision, a.Snapshot, string(a.Currency), a.FXID, a.RatePPM, s.nowParam(time.Now()))
	return err
}

func (s *Store) resolveAttempts(ctx context.Context, tx *sql.Tx, rec domain.UsageRecord, cost *domain.SupplierCost) error {
	if cost != nil {
		result, err := tx.ExecContext(ctx, s.rebind(`
    UPDATE supplier_attempts SET status='settled',original_micro=?,cost_micro=?
    WHERE request_id=? AND attempt=? AND route_id=? AND status='pending'`),
			cost.OriginalMicro, cost.CostMicro, rec.RequestID, cost.Attempt, rec.RouteID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrConflict
		}
	}
	_, err := tx.ExecContext(ctx, s.rebind("UPDATE supplier_attempts SET status='unknown' WHERE request_id=? AND status='pending'"), rec.RequestID)
	return err
}
