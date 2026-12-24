package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// A frozen backup is eligible for recovery only while the target ledger
// remains stopped and its entire verified financial snapshot is intact.
func (s *Store) CheckLedgerRestore(ctx context.Context, batch, backup string) error {
	return s.withReadSnapshot(ctx, func(db sqlQueryer) error {
		report, err := s.verifyLedger(ctx, db, batch)
		if err != nil {
			return err
		}
		if report.Approval.BackupID != backup || report.VerifiedAt != 0 {
			return domain.ErrConflict
		}
		return nil
	})
}

// A forward correction is tied to the original USD movement and a single
// correction reference. The original entry stays in the journal.
func (s *Store) CorrectLedgerEntry(ctx context.Context, actor domain.Actor, entry, reason string) (AdjustResult, error) {
	if actor.UserID == "" || entry == "" || strings.TrimSpace(reason) == "" {
		return AdjustResult{}, domain.ErrInvalidConfig
	}
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return AdjustResult{}, err
	}
	defer tx.Rollback()
	var user, event string
	var delta, generation int64
	err = tx.QueryRowContext(ctx, s.rebind("SELECT user_id,event_type,delta_micro,ledger_generation FROM ledger_entries WHERE id=?"), entry).Scan(&user, &event, &delta, &generation)
	if err != nil {
		return AdjustResult{}, err
	}
	if generation != 2 || event != "adjust" || delta == 0 {
		return AdjustResult{}, fmt.Errorf("%w: only a current adjustment can be corrected", domain.ErrConflict)
	}
	result, err := s.adjustBalanceTx(ctx, tx, actor, user, -delta, "correction", reason, "correction:"+entry)
	if err != nil {
		return result, err
	}
	if !result.Duplicate {
		if err := s.audit(ctx, tx, actor, "ledger.correction", entry, map[string]any{"reason": reason, "delta_micro": -delta}); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}
