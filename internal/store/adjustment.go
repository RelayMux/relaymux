package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// AdjustUserBalance applies an idempotent topup or admin adjustment, repaying user_debts first on inflow.
func (s *Store) AdjustUserBalance(ctx context.Context, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (AdjustResult, error) {
	return s.AdjustBalanceAs(ctx, domain.Actor{UserID: "system"}, userID, deltaMicro, eventType, note, idempotencyKey)
}

func (s *Store) AdjustBalanceAs(ctx context.Context, actor domain.Actor, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (AdjustResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdjustResult{}, err
	}
	defer tx.Rollback()
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return AdjustResult{}, err
	}
	result, err := s.adjustBalanceTx(ctx, tx, actor, userID, deltaMicro, eventType, note, idempotencyKey)
	if err != nil {
		return AdjustResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return AdjustResult{}, err
	}
	return result, nil
}

// The caller owns the transaction so a payment or redemption and the corresponding
// wallet and debt movements always commit together.
func (s *Store) adjustBalanceTx(ctx context.Context, tx *sql.Tx, actor domain.Actor, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (AdjustResult, error) {
	if userID == "" || deltaMicro == 0 {
		return AdjustResult{}, fmt.Errorf("%w: user_id and non-zero delta_micro required", domain.ErrInvalidConfig)
	}
	if eventType == "" {
		eventType = "adjust"
	}
	if idempotencyKey == "" {
		idempotencyKey = newID("adj")
	}
	now := time.Now().UTC()
	nowVal := s.nowParam(now)

	var curBal int64
	balQ := s.rebind(`SELECT balance_micro FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		balQ += ` FOR UPDATE`
	}
	if err := tx.QueryRowContext(ctx, balQ, userID).Scan(&curBal); err != nil {
		if err == sql.ErrNoRows {
			return AdjustResult{}, domain.ErrNotFound
		}
		return AdjustResult{}, err
	}

	var curDebt int64
	err := tx.QueryRowContext(ctx, s.rebind("SELECT debt_micro FROM user_debts WHERE user_id = ?"), userID).Scan(&curDebt)
	if err != nil && err != sql.ErrNoRows {
		return AdjustResult{}, err
	}
	var priorUser, priorType string
	var credited, repaidBefore int64
	err = tx.QueryRowContext(ctx, s.rebind(`
 SELECT e.user_id,e.event_type,e.delta_micro,COALESCE(d.delta_micro,0)
 FROM ledger_entries e LEFT JOIN ledger_entries d
 ON d.idempotency_key=? AND d.user_id=e.user_id AND d.event_type='debt_repay'
 WHERE e.idempotency_key=?`), "debt_repay:"+idempotencyKey, idempotencyKey).Scan(&priorUser, &priorType, &credited, &repaidBefore)
	if err == nil {
		if priorUser != userID || priorType != eventType || credited != deltaMicro-repaidBefore {
			return AdjustResult{}, domain.ErrConflict
		}
		return AdjustResult{Duplicate: true, BalanceAfterMicro: curBal, RemainingDebt: curDebt}, nil
	}
	if err != sql.ErrNoRows {
		return AdjustResult{}, err
	}
	remainingDebt := curDebt

	if err := s.audit(ctx, tx, actor, "balance.adjust", userID, map[string]any{"event_type": eventType, "delta_micro": deltaMicro, "idempotency_key": idempotencyKey}); err != nil {
		return AdjustResult{}, err
	}

	var repaid, netCredit int64
	if deltaMicro > 0 {
		if curDebt > 0 {
			if deltaMicro >= curDebt {
				repaid = curDebt
				remainingDebt = 0
				if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM user_debts WHERE user_id = ?`), userID); err != nil {
					return AdjustResult{}, err
				}
			} else {
				repaid = deltaMicro
				remainingDebt = curDebt - repaid
				if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_debts SET debt_micro = ?, updated_at = ? WHERE user_id = ?`), remainingDebt, nowVal, userID); err != nil {
					return AdjustResult{}, err
				}
			}
			if _, err := tx.ExecContext(ctx, s.rebind(`
				INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
				VALUES (?, '', ?, NULL, 'debt_repay', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
			`), newID("ldg"), userID, repaid, -remainingDebt, "auto-repay outstanding debt", "debt_repay:"+idempotencyKey, nowVal); err != nil {
				return AdjustResult{}, classifyDBErr(err)
			}
		}
		netCredit = deltaMicro - repaid
		if netCredit > domain.MaxSafeInt64-curBal {
			return AdjustResult{}, fmt.Errorf("%w: balance overflow", domain.ErrInvalidConfig)
		}
		nextBal := curBal + netCredit
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE users SET balance_micro = ?, version = version + 1, updated_at = ? WHERE id = ?
		`), nextBal, nowVal, userID); err != nil {
			return AdjustResult{}, err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
			VALUES (?, '', ?, NULL, ?, ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
		`), newID("ldg"), userID, eventType, netCredit, nextBal, note, idempotencyKey, nowVal); err != nil {
			return AdjustResult{}, classifyDBErr(err)
		}
		return AdjustResult{
			RepaidDebtMicro:   repaid,
			NetCreditedMicro:  netCredit,
			BalanceAfterMicro: nextBal,
			RemainingDebt:     remainingDebt,
		}, nil
	}

	if deltaMicro < -curBal {
		return AdjustResult{}, domain.ErrInsufficientBalance
	}
	debit := -deltaMicro
	nextBal := curBal - debit
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE users SET balance_micro = ?, version = version + 1, updated_at = ? WHERE id = ? AND balance_micro >= ?
	`), nextBal, nowVal, userID, debit); err != nil {
		return AdjustResult{}, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
		VALUES (?, '', ?, NULL, ?, ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
	`), newID("ldg"), userID, eventType, deltaMicro, nextBal, note, idempotencyKey, nowVal); err != nil {
		return AdjustResult{}, classifyDBErr(err)
	}
	return AdjustResult{BalanceAfterMicro: nextBal, RemainingDebt: curDebt}, nil
}
