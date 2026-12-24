package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Record before dispatch so failover cannot erase an earlier purchase whose
// eventual invoice is still unknown. The caller supplies only a price snapshot.
func (s *Store) StartAttempt(ctx context.Context, a domain.SupplierAttempt) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.lockReferenceSourceForAttempt(ctx, tx, a.RouteID); err != nil {
		return err
	}
	if err := s.startAttemptTx(ctx, tx, a); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) lockReferenceSourceForAttempt(ctx context.Context, tx *sql.Tx, routeID string) error {
	if s.driver != DriverPostgres {
		return nil
	}
	q := s.rebind(`SELECT id FROM price_reference_sources WHERE id = ? AND EXISTS (
		SELECT 1 FROM active_price_references WHERE purpose = 'procurement' AND target_id = ?) FOR SHARE`)
	var id string
	err := tx.QueryRowContext(ctx, q, domain.PriceSourceOpenAIStandard, routeID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (s *Store) startAttemptTx(ctx context.Context, tx *sql.Tx, a domain.SupplierAttempt) error {
	_, err := tx.ExecContext(ctx, s.rebind(`
  INSERT INTO supplier_attempts(request_id,attempt,route_id,provider_id,cost_revision,
    cost_snapshot_json,currency,fx_id,rate_ppm,status,created_at,ledger_generation)
  VALUES(?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),NULLIF(?,0),'pending',?,(SELECT generation FROM ledger_maintenance WHERE id=1))`),
		a.RequestID, a.Attempt, a.RouteID, a.ProviderID, a.Revision, a.Snapshot, string(a.Currency), a.FXID, a.RatePPM, s.nowParam(time.Now()))
	if err != nil {
		return err
	}
	// SQLite takes its writer lock on insertion. PostgreSQL callers acquire
	// the source lock before taking any route lock.
	return s.checkReferenceDispatch(ctx, tx, a.RouteID, a.Revision, time.Now().Unix())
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
