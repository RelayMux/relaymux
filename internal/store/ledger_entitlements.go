package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/RelayMux/relaymux/internal/domain"
)

type planVersion struct {
	ID       string
	Revision int64
}

// Preserve the original order and batch. Only unfulfilled rights receive
// target-generation amounts, in the same transaction as the ledger switch.
func (s *Store) mapLegacyEntitlements(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, plans map[planVersion]int64) error {
	if epoch.Generation != 2 || epoch.Currency != domain.USD || epoch.RatePPM < domain.FXMinPPM || epoch.RatePPM > domain.FXMaxPPM {
		return domain.ErrInvalidConfig
	}
	type entitlement struct {
		id, kind string
		amount   int64
		plan     planVersion
	}
	for _, payment := range []bool{true, false} {
		query := `SELECT id,kind,COALESCE(amount_micro,0),COALESCE(plan_id,''),COALESCE(plan_revision,0)
 FROM redeem_batches b WHERE EXISTS(SELECT 1 FROM redeem_codes c WHERE c.batch_id=b.id AND c.status='unused')`
		if payment {
			query = `SELECT id,kind,amount_micro,COALESCE(plan_id,''),COALESCE(plan_revision,0)
 FROM payment_orders WHERE status='pending' AND currency='CNY'`
		}
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		var pending []entitlement
		for rows.Next() {
			var item entitlement
			if err := rows.Scan(&item.id, &item.kind, &item.amount, &item.plan.ID, &item.plan.Revision); err != nil {
				rows.Close()
				return err
			}
			pending = append(pending, item)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, item := range pending {
			var revision, amount any
			if item.kind == "plan" {
				rev := plans[item.plan]
				if rev <= 0 {
					return fmt.Errorf("%w: missing entitlement plan mapping", domain.ErrConflict)
				}
				revision = rev
			}
			if payment || item.kind == "wallet" {
				value, _, err := convertLedgerMicro(item.amount, epoch.RatePPM, item.kind != "plan")
				if item.kind == "plan" {
					value, err = nearestLedgerMicro(item.amount, epoch.RatePPM)
				}
				if err != nil || value <= 0 {
					return fmt.Errorf("%w: invalid entitlement value", domain.ErrInvalidConfig)
				}
				amount = value
			}
			stmt := "INSERT INTO migrated_redemptions(batch_id,ledger_generation,amount_micro,plan_revision) VALUES(?,?,?,?)"
			if payment {
				stmt = "INSERT INTO migrated_payments(order_id,ledger_generation,amount_micro,plan_revision) VALUES(?,?,?,?)"
			}
			if _, err := tx.ExecContext(ctx, s.rebind(stmt), item.id, epoch.Generation, amount, revision); err != nil {
				return err
			}
		}
	}
	return nil
}
