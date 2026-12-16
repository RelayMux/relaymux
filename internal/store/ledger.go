package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type HoldRequest struct {
	RequestID      string
	UserID         string
	APIKeyID       string
	ModelID        string
	Endpoint       string
	HoldMicro      int64
	RetailSnapshot string
	RetailRevision int64
}

type SettleResult struct {
	AlreadyFinalized bool
	ChargedMicro     int64
	RefundedMicro    int64
	DebtRecorded     int64
	TotalDebtMicro   int64
	BalanceAfter     int64
}

type AdjustResult struct {
	Duplicate         bool
	RepaidDebtMicro   int64
	NetCreditedMicro  int64
	BalanceAfterMicro int64
	RemainingDebt     int64
}

func (s *Store) GetUserDebt(ctx context.Context, userID string) (int64, error) {
	q := s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`)
	var d int64
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(userID)).Scan(&d)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return d, nil
}

func (s *Store) GetHold(ctx context.Context, requestID string) (domain.Hold, error) {
	q := s.rebind(`SELECT request_id, user_id, api_key_id, model_id, endpoint, hold_micro, settled_micro, status, created_at, updated_at FROM holds WHERE request_id = ?`)
	var (
		h      domain.Hold
		ca, ua any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(requestID)).Scan(
		&h.RequestID, &h.UserID, &h.APIKeyID, &h.ModelID, &h.Endpoint, &h.HoldMicro, &h.SettledMicro, &h.Status, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		return domain.Hold{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Hold{}, err
	}
	h.CreatedAt = parseSQLTime(ca)
	h.UpdatedAt = parseSQLTime(ua)
	return h, nil
}

// HoldBalance atomically reserves balance_micro into held_micro via SQL CAS and blocks users with debt.
func (s *Store) HoldBalance(ctx context.Context, req HoldRequest) (domain.Hold, error) {
	if req.RequestID == "" || req.UserID == "" || req.APIKeyID == "" || req.HoldMicro < 0 {
		return domain.Hold{}, fmt.Errorf("%w: invalid hold parameters", domain.ErrInvalidConfig)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Hold{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var debt int64
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`), req.UserID).Scan(&debt)
	if err != nil && err != sql.ErrNoRows {
		return domain.Hold{}, err
	}
	if debt > 0 {
		return domain.Hold{}, domain.ErrOutstandingDebt
	}

	now := time.Now().UTC()
	nowVal := s.nowParam(now)

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE users
		SET balance_micro = balance_micro - ?, held_micro = held_micro + ?, version = version + 1, updated_at = ?
		WHERE id = ? AND status = 'active' AND balance_micro >= ?
	`), req.HoldMicro, req.HoldMicro, nowVal, req.UserID, req.HoldMicro)
	if err != nil {
		return domain.Hold{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.Hold{}, err
	}
	if affected == 0 {
		var status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT status FROM users WHERE id = ?`), req.UserID).Scan(&status)
		if err == sql.ErrNoRows {
			return domain.Hold{}, domain.ErrNotFound
		}
		if err != nil {
			return domain.Hold{}, err
		}
		if status != "active" {
			return domain.Hold{}, domain.ErrAccountDisabled
		}
		return domain.Hold{}, domain.ErrInsufficientBalance
	}

	var balanceAfter int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT balance_micro FROM users WHERE id = ?`), req.UserID).Scan(&balanceAfter); err != nil {
		return domain.Hold{}, err
	}

	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO holds (request_id, user_id, api_key_id, model_id, endpoint, hold_micro, settled_micro, status, created_at, updated_at,retail_snapshot_json,retail_revision)
		VALUES (?, ?, ?, ?, ?, ?, 0, 'held', ?, ?,?,?)
	`), req.RequestID, req.UserID, req.APIKeyID, req.ModelID, req.Endpoint, req.HoldMicro, nowVal, nowVal, req.RetailSnapshot, req.RetailRevision); err != nil {
		return domain.Hold{}, classifyDBErr(err)
	}

	apiKeyID := req.APIKeyID
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
		VALUES (?, ?, ?, ?, 'hold', ?, ?, ?, ?, ?)
	`), newID("ldg"), req.RequestID, req.UserID, &apiKeyID, -req.HoldMicro, balanceAfter, "pre-auth hold "+req.ModelID, "hold:"+req.RequestID, nowVal); err != nil {
		return domain.Hold{}, classifyDBErr(err)
	}

	if err := tx.Commit(); err != nil {
		return domain.Hold{}, err
	}
	return domain.Hold{
		RequestID: req.RequestID,
		UserID:    req.UserID,
		APIKeyID:  req.APIKeyID,
		ModelID:   req.ModelID,
		Endpoint:  req.Endpoint,
		HoldMicro: req.HoldMicro,
		Status:    "held",
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// SettleHold atomically finalizes a held request, refunding surplus or recording unpaid excess into user_debts.
func (s *Store) SettleHold(ctx context.Context, requestID string, actualMicro int64, note string) (SettleResult, error) {
	return s.settle(ctx, requestID, actualMicro, note, nil)
}

func (s *Store) settle(ctx context.Context, requestID string, actualMicro int64, note string, pending *pendingUsage) (SettleResult, error) {
	if actualMicro < 0 {
		return SettleResult{}, fmt.Errorf("%w: negative charge", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SettleResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		userID, apiKeyID, modelID, status string
		holdMicro                         int64
	)
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT user_id, api_key_id, model_id, hold_micro, status FROM holds WHERE request_id = ?
	`), requestID).Scan(&userID, &apiKeyID, &modelID, &holdMicro, &status)
	if err == sql.ErrNoRows {
		return SettleResult{}, domain.ErrNotFound
	}
	if err != nil {
		return SettleResult{}, err
	}
	if status != "held" {
		return SettleResult{AlreadyFinalized: true}, nil
	}

	now := time.Now().UTC()
	nowVal := s.nowParam(now)
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE holds SET status = 'settled', pending_usage_json = NULL, settled_micro = ?, updated_at = ?
		WHERE request_id = ? AND status = 'held' AND (pending_usage_json IS NULL OR ?)
	`), actualMicro, nowVal, requestID, pending != nil)
	if err != nil {
		return SettleResult{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return SettleResult{}, err
	} else if n == 0 {
		return SettleResult{AlreadyFinalized: true}, nil
	}

	var curBalance int64
	balQuery := s.rebind(`SELECT balance_micro FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		balQuery += ` FOR UPDATE`
	}
	if err := tx.QueryRowContext(ctx, balQuery, userID).Scan(&curBalance); err != nil {
		return SettleResult{}, err
	}

	var (
		refunded     int64
		extraDeduct  int64
		debtRecorded int64
		totalDebt    int64
		balanceDelta int64
	)
	if actualMicro <= holdMicro {
		refunded = holdMicro - actualMicro
		balanceDelta = refunded
	} else {
		extra := actualMicro - holdMicro
		if curBalance >= extra {
			extraDeduct = extra
		} else {
			extraDeduct = curBalance
			debtRecorded = extra - curBalance
		}
		balanceDelta = -extraDeduct
	}

	nextBalance := curBalance + balanceDelta
	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE users
		SET balance_micro = ?, held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
		    version = version + 1, updated_at = ?
		WHERE id = ?
	`), nextBalance, holdMicro, holdMicro, nowVal, userID); err != nil {
		return SettleResult{}, err
	}

	if note == "" {
		note = "settle " + modelID
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
		VALUES (?, ?, ?, ?, 'settle', ?, ?, ?, ?, ?)
	`), newID("ldg"), requestID, userID, &apiKeyID, balanceDelta, nextBalance, note, "settle:"+requestID, nowVal); err != nil {
		return SettleResult{}, classifyDBErr(err)
	}

	if debtRecorded > 0 {
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO user_debts (user_id, debt_micro, last_request_id, updated_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET
				debt_micro = user_debts.debt_micro + excluded.debt_micro,
				last_request_id = excluded.last_request_id,
				updated_at = excluded.updated_at
		`), userID, debtRecorded, requestID, nowVal); err != nil {
			return SettleResult{}, err
		}
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`), userID).Scan(&totalDebt); err != nil {
			return SettleResult{}, err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
			VALUES (?, ?, ?, ?, 'debt_incurred', ?, ?, ?, ?, ?)
		`), newID("ldg"), requestID, userID, &apiKeyID, -debtRecorded, -totalDebt, "settle shortfall recorded to user_debts", "debt_incurred:"+requestID, nowVal); err != nil {
			return SettleResult{}, classifyDBErr(err)
		}
	}

	if pending != nil {
		rec := pending.Record
		if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
			return SettleResult{}, domain.ErrConflict
		}
		if err := s.insertUsage(ctx, tx, *pending, actualMicro-debtRecorded, debtRecorded); err != nil {
			return SettleResult{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return SettleResult{}, err
	}
	return SettleResult{
		ChargedMicro:   actualMicro - debtRecorded,
		RefundedMicro:  refunded,
		DebtRecorded:   debtRecorded,
		TotalDebtMicro: totalDebt,
		BalanceAfter:   nextBalance,
	}, nil
}

// ReleaseHold atomically releases a held balance on non-billable upstream failure.
func (s *Store) ReleaseHold(ctx context.Context, requestID, note string) (bool, error) {
	return s.release(ctx, requestID, note, nil)
}

func (s *Store) release(ctx context.Context, requestID, note string, pending *pendingUsage) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		userID, apiKeyID, modelID, status string
		holdMicro                         int64
	)
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT user_id, api_key_id, model_id, hold_micro, status FROM holds WHERE request_id = ?`), requestID).
		Scan(&userID, &apiKeyID, &modelID, &holdMicro, &status)
	if err == sql.ErrNoRows {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if status != "held" {
		return false, nil
	}

	now := time.Now().UTC()
	nowVal := s.nowParam(now)
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE holds SET status = 'released', pending_usage_json = NULL, settled_micro = 0, updated_at = ? WHERE request_id = ? AND status = 'held' AND (pending_usage_json IS NULL OR ?)`), nowVal, requestID, pending != nil)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n == 0 {
		return false, nil
	}

	if _, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE users
		SET balance_micro = balance_micro + ?, held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
		    version = version + 1, updated_at = ?
		WHERE id = ?
	`), holdMicro, holdMicro, holdMicro, nowVal, userID); err != nil {
		return false, err
	}
	var balanceAfter int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT balance_micro FROM users WHERE id = ?`), userID).Scan(&balanceAfter); err != nil {
		return false, err
	}
	if note == "" {
		note = "release failed hold"
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
		VALUES (?, ?, ?, ?, 'release', ?, ?, ?, ?, ?)
	`), newID("ldg"), requestID, userID, &apiKeyID, holdMicro, balanceAfter, note, "release:"+requestID, nowVal); err != nil {
		return false, classifyDBErr(err)
	}

	if pending != nil {
		rec := pending.Record
		if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
			return false, domain.ErrConflict
		}
		if err := s.insertUsage(ctx, tx, *pending, 0, 0); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// AdjustUserBalance applies an idempotent topup or admin adjustment, repaying user_debts first on inflow.
func (s *Store) AdjustUserBalance(ctx context.Context, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (AdjustResult, error) {
	return s.AdjustBalanceAs(ctx, domain.Actor{UserID: "system"}, userID, deltaMicro, eventType, note, idempotencyKey)
}

func (s *Store) AdjustBalanceAs(ctx context.Context, actor domain.Actor, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (AdjustResult, error) {
	if userID == "" || deltaMicro == 0 {
		return AdjustResult{}, fmt.Errorf("%w: user_id and non-zero delta_micro required", domain.ErrInvalidConfig)
	}
	if eventType == "" {
		eventType = "adjust"
	}
	if idempotencyKey == "" {
		idempotencyKey = newID("adj")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdjustResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var existingID string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM ledger_entries WHERE idempotency_key = ?`), idempotencyKey).Scan(&existingID)
	if err == nil {
		var bal, debt int64
		_ = tx.QueryRowContext(ctx, s.rebind(`SELECT balance_micro FROM users WHERE id = ?`), userID).Scan(&bal)
		_ = tx.QueryRowContext(ctx, s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`), userID).Scan(&debt)
		return AdjustResult{Duplicate: true, BalanceAfterMicro: bal, RemainingDebt: debt}, nil
	}
	if err != sql.ErrNoRows {
		return AdjustResult{}, err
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

	if err := s.audit(ctx, tx, actor, "balance.adjust", userID, map[string]any{"event_type": eventType, "delta_micro": deltaMicro, "idempotency_key": idempotencyKey}); err != nil {
		return AdjustResult{}, err
	}

	var repaid, remainingDebt, netCredit int64
	if deltaMicro > 0 {
		var curDebt int64
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`), userID).Scan(&curDebt)
		if err != nil && err != sql.ErrNoRows {
			return AdjustResult{}, err
		}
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
				INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
				VALUES (?, '', ?, NULL, 'debt_repay', ?, ?, ?, ?, ?)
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
			INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
			VALUES (?, '', ?, NULL, ?, ?, ?, ?, ?, ?)
		`), newID("ldg"), userID, eventType, netCredit, nextBal, note, idempotencyKey, nowVal); err != nil {
			return AdjustResult{}, classifyDBErr(err)
		}
		if err := tx.Commit(); err != nil {
			return AdjustResult{}, err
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
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at)
		VALUES (?, '', ?, NULL, ?, ?, ?, ?, ?, ?)
	`), newID("ldg"), userID, eventType, deltaMicro, nextBal, note, idempotencyKey, nowVal); err != nil {
		return AdjustResult{}, classifyDBErr(err)
	}
	if err := tx.Commit(); err != nil {
		return AdjustResult{}, err
	}
	curDebt, _ := s.GetUserDebt(ctx, userID)
	return AdjustResult{BalanceAfterMicro: nextBal, RemainingDebt: curDebt}, nil
}

func (s *Store) ListLedgerEntries(ctx context.Context, userID string, limit int) ([]domain.LedgerEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.rebind(`
		SELECT id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at
		FROM ledger_entries WHERE user_id = ? ORDER BY created_at DESC LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(userID), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.LedgerEntry{}
	for rows.Next() {
		var (
			e     domain.LedgerEntry
			keyID sql.NullString
			ca    any
		)
		if err := rows.Scan(&e.ID, &e.RequestID, &e.UserID, &keyID, &e.EventType, &e.DeltaMicro, &e.BalanceAfterMicro, &e.Note, &e.IdempotencyKey, &ca); err != nil {
			return nil, err
		}
		if keyID.Valid {
			v := keyID.String
			e.APIKeyID = &v
		}
		e.CreatedAt = parseSQLTime(ca)
		out = append(out, e)
	}
	return out, rows.Err()
}
