package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/RelayMux/relaymux/internal/domain"
)

type LedgerMaintenance struct {
	Mode       string `json:"mode"`
	BatchID    string `json:"batch_id,omitempty"`
	Generation int64  `json:"generation"`
}

func (s *Store) LedgerMaintenance(ctx context.Context) (LedgerMaintenance, error) {
	return readLedgerMaintenance(ctx, s.db)
}

func readLedgerMaintenance(ctx context.Context, db rowReader) (LedgerMaintenance, error) {
	var m LedgerMaintenance
	err := db.QueryRowContext(ctx, `SELECT mode, batch_id, generation FROM ledger_maintenance WHERE id = 1`).Scan(&m.Mode, &m.BatchID, &m.Generation)
	return m, err
}

// SetLedgerMaintenance coordinates a reversible maintenance window. It leaves
// the ledger generation intact and has no operation that changes currency.
func (s *Store) SetLedgerMaintenance(ctx context.Context, actor domain.Actor, from LedgerMaintenance, to, batch string) error {
	if from.Generation != 1 || !validMaintenanceTransition(from.Mode, to) || len(batch) == 0 || len(batch) > 128 ||
		(from.Mode != "normal" && batch != from.BatchID) {
		return domain.ErrInvalidConfig
	}
	nextBatch := batch
	if to == "normal" {
		nextBatch = ""
	}
	if from.Mode == "normal" && to == "draining" {
		_ = s.FlushKeyLastUsed(ctx)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.rebind(`UPDATE ledger_maintenance SET mode = ?, batch_id = ?
		WHERE id = 1 AND mode = ? AND batch_id = ? AND generation = ?`)
	res, err := tx.ExecContext(ctx, q, to, nextBatch, from.Mode, from.BatchID, from.Generation)
	if err := referenceAffected(res, err, domain.ErrConflict); err != nil {
		return err
	}
	if to == "frozen" {
		if err := checkLedgerQuiescent(ctx, tx); err != nil {
			return err
		}
	}
	if err := s.audit(ctx, tx, actor, "ledger.maintenance", batch,
		map[string]any{"previous": from.Mode, "current": to, "generation": from.Generation}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotLedgerCurrency)
	if to != "normal" || from.Mode != "normal" {
		s.clearKeyLastUsed()
	}
	return nil
}

func validMaintenanceTransition(from, to string) bool {
	switch from {
	case "normal":
		return to == "draining"
	case "draining":
		return to == "frozen" || to == "normal"
	case "frozen":
		return to == "verifying" || to == "normal"
	case "verifying":
		return to == "normal"
	}
	return false
}

func checkLedgerQuiescent(ctx context.Context, tx sqlQueryer) error {
	queries := map[string]string{
		"wallet holds":  `SELECT EXISTS(SELECT 1 FROM users WHERE held_micro <> 0)`,
		"key holds":     `SELECT EXISTS(SELECT 1 FROM api_keys WHERE held_micro <> 0)`,
		"window holds":  `SELECT EXISTS(SELECT 1 FROM subscription_window_usage WHERE held_micro <> 0)`,
		"settlements":   `SELECT EXISTS(SELECT 1 FROM holds WHERE status = 'held' OR COALESCE(pending_usage_json,'') <> '')`,
		"provider work": `SELECT EXISTS(SELECT 1 FROM supplier_attempts WHERE status = 'pending')`,
		"async tasks":   `SELECT EXISTS(SELECT 1 FROM async_tasks WHERE status IN ('queued','submitting','in_progress'))`,
	}
	for name, query := range queries {
		var active bool
		if err := tx.QueryRowContext(ctx, query).Scan(&active); err != nil {
			return err
		}
		if active {
			return fmt.Errorf("%w: outstanding %s", domain.ErrConflict, name)
		}
	}
	return nil
}

func (s *Store) allowLedgerAdmission(ctx context.Context, tx *sql.Tx) error {
	q := `SELECT mode FROM ledger_maintenance WHERE id = 1`
	if s.driver == DriverPostgres {
		q += ` FOR SHARE`
	}
	var mode string
	err := tx.QueryRowContext(ctx, q).Scan(&mode)
	if err != nil {
		return err
	}
	if mode != "normal" {
		return domain.ErrLedgerMaintenance
	}
	return s.checkLedgerExpectation(ctx, tx)
}
