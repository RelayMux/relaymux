package store

import (
	"context"
	"database/sql"
	"fmt"
	"math/big"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) VerifyLedgerCutover(ctx context.Context, batch string) (CutoverReport, error) {
	var report CutoverReport
	err := s.withReadSnapshot(ctx, func(db sqlQueryer) error {
		var err error
		report, err = s.verifyLedger(ctx, db, batch)
		return err
	})
	return report, err
}

func (s *Store) verifyLedger(ctx context.Context, db sqlQueryer, batch string) (CutoverReport, error) {
	report, err := s.cutoverReport(ctx, db, batch)
	if err != nil {
		return report, err
	}
	state, err := readLedgerMaintenance(ctx, db)
	if err != nil {
		return report, err
	}
	epoch, err := s.ledgerCurrencyFrom(ctx, db)
	if err != nil {
		return report, err
	}
	if state.Mode != "verifying" || state.BatchID != batch || epoch.Generation != report.Generation || epoch.BatchID != batch || epoch.RatePPM != report.Approval.RatePPM || epoch.RateSource != report.Approval.RateSource {
		return report, domain.ErrLedgerMaintenance
	}
	if err := checkLedgerQuiescent(ctx, db); err != nil {
		return report, err
	}
	digest, err := targetLedgerDigest(ctx, db)
	if err != nil {
		return report, err
	}
	if digest != report.TargetDigest {
		return report, fmt.Errorf("%w: target snapshot changed", domain.ErrConflict)
	}
	if err := s.verifyBalances(ctx, db, report); err != nil {
		return report, err
	}
	checks := map[string]string{
		"payment":    "SELECT COUNT(*) FROM payment_orders o LEFT JOIN migrated_payments m ON m.order_id=o.id WHERE o.status='pending' AND (m.order_id IS NULL OR m.ledger_generation<>2)",
		"redemption": "SELECT COUNT(*) FROM redeem_codes c LEFT JOIN migrated_redemptions m ON m.batch_id=c.batch_id WHERE c.status='unused' AND (m.batch_id IS NULL OR m.ledger_generation<>2)",
		"plan":       "SELECT COUNT(*) FROM user_subscriptions u LEFT JOIN ledger_plan_versions m ON m.plan_id=u.plan_id AND m.new_revision=u.plan_revision WHERE u.status IN ('active','scheduled') AND u.expires_at>? AND m.plan_id IS NULL",
		"model":      "SELECT COUNT(*) FROM models m LEFT JOIN ledger_retail_versions v ON v.model_id=m.id AND v.target_revision=m.retail_revision AND v.usd_book=m.retail_spec_json WHERE v.model_id IS NULL",
		"key":        "SELECT COUNT(*) FROM api_keys k LEFT JOIN ledger_allowance_versions v ON v.kind='key' AND v.subject_id=k.id WHERE v.subject_id IS NULL OR v.new_used<>k.spent_micro OR COALESCE(v.new_limit,-1)<>COALESCE(k.budget_micro,-1)",
	}
	for name, query := range checks {
		var missing int64
		var args []any
		if name == "plan" {
			args = append(args, s.nowParam(time.Now().UTC()))
		}
		if err := db.QueryRowContext(ctx, s.rebind(query), args...).Scan(&missing); err != nil {
			return report, err
		}
		if missing != 0 {
			return report, fmt.Errorf("%w: %s mapping mismatch", domain.ErrConflict, name)
		}
	}
	return report, nil
}

func (s *Store) verifyBalances(ctx context.Context, db sqlQueryer, report CutoverReport) error {
	for _, name := range []string{"wallet", "debt"} {
		account := report.Source.Totals[name]
		query := `SELECT r.cny_micro,r.usd_micro,r.remainder,u.balance_micro,
 COALESCE(d.debt_micro,0),d.user_id IS NOT NULL,
 c.delta_micro,c.balance_after_micro,c.ledger_generation,
 o.delta_micro,o.balance_after_micro,o.ledger_generation
 FROM ledger_conversion_receipts r JOIN users u ON u.id=r.subject_id
 LEFT JOIN user_debts d ON d.user_id=u.id
 LEFT JOIN ledger_entries c ON c.idempotency_key='cutover:' || r.batch_id || ':' || r.subject_id || ':' || r.account || ':close'
 LEFT JOIN ledger_entries o ON o.idempotency_key='cutover:' || r.batch_id || ':' || r.subject_id || ':' || r.account || ':open'
 WHERE r.batch_id=? AND r.account=?`
		rows, err := db.QueryContext(ctx, s.rebind(query), report.Approval.BatchID, name)
		if err != nil {
			return err
		}
		var count, nonzero int64
		var cny, usd, rem big.Int
		rate := report.Approval.RatePPM
		for rows.Next() {
			var x, y, d, wallet, debt int64
			var debtRow bool
			var closeDelta, closeAfter, closeGeneration, openDelta, openAfter, openGeneration sql.NullInt64
			if err := rows.Scan(&x, &y, &d, &wallet, &debt, &debtRow, &closeDelta, &closeAfter, &closeGeneration, &openDelta, &openAfter, &openGeneration); err != nil {
				rows.Close()
				return err
			}
			balance, sign := wallet, int64(1)
			if name == "debt" {
				balance, sign = debt, -1
			}
			left := new(big.Int).Mul(big.NewInt(x), big.NewInt(domain.FXScale))
			right := new(big.Int).Mul(big.NewInt(y), big.NewInt(rate))
			right.Add(right, big.NewInt(d))
			if balance != y || left.Cmp(right) != 0 || d <= -rate || d >= rate || d*sign > 0 {
				rows.Close()
				return domain.ErrConflict
			}
			if x != 0 {
				nonzero++
				if closeDelta.Int64 != -sign*x || closeAfter.Int64 != 0 || closeGeneration.Int64 != 1 || openDelta.Int64 != sign*y || openAfter.Int64 != sign*y || openGeneration.Int64 != 2 {
					rows.Close()
					return domain.ErrConflict
				}
			} else if closeDelta.Valid || openDelta.Valid {
				rows.Close()
				return domain.ErrConflict
			}
			if name == "debt" && !debtRow {
				continue
			}
			count++
			cny.Add(&cny, big.NewInt(x))
			usd.Add(&usd, big.NewInt(y))
			rem.Add(&rem, big.NewInt(d))
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if count != account.Count || cny.String() != account.CNYMicro || usd.String() != account.USDMicro || rem.String() != account.Remainder {
			return domain.ErrConflict
		}
		var entries int64
		if err := db.QueryRowContext(ctx, s.rebind("SELECT COUNT(*) FROM ledger_entries WHERE note=? AND event_type IN (?,?)"), report.Approval.BatchID, "migration_"+name+"_close", "migration_"+name+"_open").Scan(&entries); err != nil {
			return err
		}
		if entries != 2*nonzero {
			return domain.ErrConflict
		}
	}
	return nil
}

func (s *Store) ReleaseVerifiedLedger(ctx context.Context, batch, reviewer string) (CutoverReport, error) {
	var report CutoverReport
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE ledger_maintenance SET generation=generation WHERE id=1"); err != nil {
		return report, err
	}
	report, err = s.verifyLedger(ctx, tx, batch)
	if err != nil {
		return report, err
	}
	if reviewer != report.Approval.Reviewer {
		return report, domain.ErrUnauthorized
	}
	report.VerifiedAt = time.Now().UTC().Unix()
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE ledger_cutovers SET verified_at=? WHERE batch_id=?"), report.VerifiedAt, batch); err != nil {
		return report, err
	}
	if err = s.audit(ctx, tx, domain.Actor{UserID: reviewer}, "ledger.release", batch, report); err != nil {
		return report, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE ledger_maintenance SET mode='normal',batch_id='' WHERE id=1"); err != nil {
		return report, err
	}
	if err = tx.Commit(); err != nil {
		return report, err
	}
	s.invalidateHot(hotCommerce, hotLedgerCurrency, hotModel, hotRoutes, hotFX, hotTierTrafficCeilings)
	return report, nil
}
