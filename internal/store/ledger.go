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
	Claim             RequestClaim
	RequestID         string
	UserID            string
	APIKeyID          string
	ModelID           string
	ModelBillingMode  domain.BillingMode
	Endpoint          string
	HoldMicro         int64
	EstInputTokens    int64
	EstOutputTokens   int64
	RequestedUnits    int64
	RetailSnapshot    string
	RetailRevision    int64
	PricePlanRevision *int64
	LedgerGeneration  int64
	ForceWallet       bool
	Now               time.Time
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
	q := s.rebind(`SELECT request_id, user_id, api_key_id, model_id, endpoint, funding_source, user_subscription_id, window_total_id, window_5h_id, window_7d_id, quota_unit, hold_units, settled_units, hold_micro, settled_micro, status, created_at, updated_at FROM holds WHERE request_id = ?`)
	var (
		h               domain.Hold
		sub, wt, w5, w7 sql.NullString
		ca, ua          any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(requestID)).Scan(
		&h.RequestID, &h.UserID, &h.APIKeyID, &h.ModelID, &h.Endpoint, &h.FundingSource, &sub, &wt, &w5, &w7, &h.QuotaUnit, &h.HoldUnits, &h.SettledUnits, &h.HoldMicro, &h.SettledMicro, &h.Status, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		return domain.Hold{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Hold{}, err
	}
	if sub.Valid {
		v := sub.String
		h.UserSubscriptionID = &v
	}
	if wt.Valid {
		v := wt.String
		h.WindowTotalID = &v
	}
	if w5.Valid {
		v := w5.String
		h.Window5hID = &v
	}
	if w7.Valid {
		v := w7.String
		h.Window7dID = &v
	}
	h.CreatedAt = parseSQLTime(ca)
	h.UpdatedAt = parseSQLTime(ua)
	return h, nil
}

// HoldBalance atomically reserves funds against either an active subscription's anchored windows
// or the user's wallet balance, enforcing optional API key budget caps across both funding sources.
func (s *Store) HoldBalance(ctx context.Context, req HoldRequest) (domain.Hold, error) {
	if req.RequestID == "" || req.UserID == "" || req.APIKeyID == "" || req.HoldMicro < 0 {
		return domain.Hold{}, fmt.Errorf("%w: invalid hold parameters", domain.ErrInvalidConfig)
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Hold{}, err
	}
	defer func() { _ = tx.Rollback() }()

	h, err := s.holdBalanceTx(ctx, tx, req, now)
	if err != nil {
		return domain.Hold{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Hold{}, err
	}
	return h, nil
}

func (s *Store) holdBalanceTx(ctx context.Context, tx *sql.Tx, req HoldRequest, now time.Time) (domain.Hold, error) {
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return domain.Hold{}, err
	}
	if req.LedgerGeneration != 0 {
		var actual, revision int64
		stmt := s.rebind("SELECT generation,COALESCE((SELECT retail_revision FROM models WHERE id=?),-1) FROM ledger_maintenance WHERE id=1")
		if err := tx.QueryRowContext(ctx, stmt, req.ModelID).Scan(&actual, &revision); err != nil {
			return domain.Hold{}, err
		}
		if actual != req.LedgerGeneration || revision != req.RetailRevision {
			return domain.Hold{}, domain.ErrConflict
		}
	}
	if req.PricePlanRevision != nil {
		if err := s.checkReferencePlanRevision(ctx, tx, req.ModelID, *req.PricePlanRevision); err != nil {
			return domain.Hold{}, err
		}
	}
	if err := s.claimRequest(ctx, tx, req.Claim, req.RequestID); err != nil {
		return domain.Hold{}, err
	}
	if err := s.writeStatusRequest(ctx, tx, req.RequestID, req.ModelID, now, false); err != nil {
		return domain.Hold{}, err
	}
	nowVal := s.nowParam(now)
	if err := s.reserveKeyBudgetTx(ctx, tx, req.APIKeyID, req.HoldMicro, nowVal); err != nil {
		return domain.Hold{}, err
	}

	subHold, usedSub, walletFallback, err := s.tryHoldSubscriptionTx(ctx, tx, req, now)
	if err != nil {
		return domain.Hold{}, err
	}
	if usedSub {
		return subHold, nil
	}

	var debt int64
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT debt_micro FROM user_debts WHERE user_id = ?`), req.UserID).Scan(&debt)
	if err != nil && err != sql.ErrNoRows {
		return domain.Hold{}, err
	}
	if debt > 0 {
		return domain.Hold{}, domain.ErrOutstandingDebt
	}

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
		INSERT INTO holds (request_id, user_id, api_key_id, model_id, endpoint, hold_micro, settled_micro, status, created_at, updated_at, funding_source, retail_snapshot_json, retail_revision, ledger_generation)
		VALUES (?, ?, ?, ?, ?, ?, 0, 'held', ?, ?, 'wallet', ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
	`), req.RequestID, req.UserID, req.APIKeyID, req.ModelID, req.Endpoint, req.HoldMicro, nowVal, nowVal, req.RetailSnapshot, req.RetailRevision); err != nil {
		return domain.Hold{}, classifyDBErr(err)
	}

	apiKeyID := req.APIKeyID
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
		VALUES (?, ?, ?, ?, 'hold', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
	`), newID("ldg"), req.RequestID, req.UserID, &apiKeyID, -req.HoldMicro, balanceAfter, "pre-auth hold "+req.ModelID, "hold:"+req.RequestID, nowVal); err != nil {
		return domain.Hold{}, classifyDBErr(err)
	}

	return domain.Hold{
		RequestID:            req.RequestID,
		UserID:               req.UserID,
		APIKeyID:             req.APIKeyID,
		ModelID:              req.ModelID,
		Endpoint:             req.Endpoint,
		FundingSource:        domain.FundingWallet,
		WalletFallbackNotice: walletFallback,
		HoldMicro:            req.HoldMicro,
		Status:               "held",
		CreatedAt:            now,
		UpdatedAt:            now,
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
		userID, apiKeyID, modelID, status, fundingSource, quotaUnit string
		subID, wTotalID, w5ID, w7ID                                 sql.NullString
		holdMicro, holdUnits                                        int64
	)
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT user_id, api_key_id, model_id, hold_micro, status, funding_source,
		       user_subscription_id, window_total_id, window_5h_id, window_7d_id, quota_unit, hold_units
		FROM holds WHERE request_id = ?
	`), requestID).Scan(&userID, &apiKeyID, &modelID, &holdMicro, &status, &fundingSource,
		&subID, &wTotalID, &w5ID, &w7ID, &quotaUnit, &holdUnits)
	if err == sql.ErrNoRows {
		return SettleResult{}, domain.ErrNotFound
	}
	if err != nil {
		return SettleResult{}, err
	}
	if status != "held" {
		return SettleResult{AlreadyFinalized: true}, nil
	}

	effectiveHoldUnits := holdUnits
	if domain.NormalizeQuotaUnit(quotaUnit) == domain.QuotaUnitMoney && effectiveHoldUnits == 0 {
		effectiveHoldUnits = holdMicro
	}
	settledUnits := actualMicro
	if fundingSource == domain.FundingSubscription && domain.NormalizeQuotaUnit(quotaUnit) != domain.QuotaUnitMoney {
		plan := domain.SubscriptionPlan{QuotaUnit: quotaUnit}
		if subID.Valid && subID.String != "" {
			loaded, err := s.loadPlanMeteringForSubTx(ctx, tx, subID.String)
			if err != nil {
				return SettleResult{}, err
			}
			plan = loaded
		}
		settledUnits = computeSettleQuotaUnits(plan, modelID, effectiveHoldUnits, actualMicro, pending)
	}

	now := time.Now().UTC()
	nowVal := s.nowParam(now)
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE holds SET status = 'settled', pending_usage_json = NULL, settled_micro = ?, settled_units = ?, updated_at = ?
		WHERE request_id = ? AND status = 'held' AND (pending_usage_json IS NULL OR ?)
	`), actualMicro, settledUnits, nowVal, requestID, pending != nil)
	if err != nil {
		return SettleResult{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return SettleResult{}, err
	} else if n == 0 {
		return SettleResult{AlreadyFinalized: true}, nil
	}

	if err := s.settleKeyBudgetTx(ctx, tx, apiKeyID, holdMicro, actualMicro, nowVal); err != nil {
		return SettleResult{}, err
	}

	if fundingSource == domain.FundingSubscription {
		if err := s.settleSubscriptionWindowsTx(ctx, tx, wTotalID, w5ID, w7ID, effectiveHoldUnits, settledUnits); err != nil {
			return SettleResult{}, err
		}
		if pending != nil {
			rec := pending.Record
			if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
				return SettleResult{}, domain.ErrConflict
			}
			if err := s.insertUsage(ctx, tx, *pending, domain.FundingSubscription, 0, 0, actualMicro); err != nil {
				return SettleResult{}, err
			}
		}
		if err := tx.Commit(); err != nil {
			return SettleResult{}, err
		}
		return SettleResult{}, nil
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
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
		VALUES (?, ?, ?, ?, 'settle', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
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
			INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
			VALUES (?, ?, ?, ?, 'debt_incurred', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
		`), newID("ldg"), requestID, userID, &apiKeyID, -debtRecorded, -totalDebt, "settle shortfall recorded to user_debts", "debt_incurred:"+requestID, nowVal); err != nil {
			return SettleResult{}, classifyDBErr(err)
		}
	}

	if pending != nil {
		rec := pending.Record
		if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
			return SettleResult{}, domain.ErrConflict
		}
		if err := s.insertUsage(ctx, tx, *pending, domain.FundingWallet, actualMicro-debtRecorded, debtRecorded, 0); err != nil {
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
		userID, apiKeyID, modelID, status, fundingSource, quotaUnit string
		wTotalID, w5ID, w7ID                                        sql.NullString
		holdMicro, holdUnits                                        int64
	)
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT user_id, api_key_id, model_id, hold_micro, status, funding_source, window_total_id, window_5h_id, window_7d_id, quota_unit, hold_units FROM holds WHERE request_id = ?`), requestID).
		Scan(&userID, &apiKeyID, &modelID, &holdMicro, &status, &fundingSource, &wTotalID, &w5ID, &w7ID, &quotaUnit, &holdUnits)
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
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE holds SET status = 'released', pending_usage_json = NULL, settled_micro = 0, settled_units = 0, updated_at = ? WHERE request_id = ? AND status = 'held' AND (pending_usage_json IS NULL OR ?)`), nowVal, requestID, pending != nil)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, err
	} else if n == 0 {
		return false, nil
	}

	if err := s.releaseKeyBudgetTx(ctx, tx, apiKeyID, holdMicro, nowVal); err != nil {
		return false, err
	}

	if fundingSource == domain.FundingSubscription {
		effectiveHoldUnits := holdUnits
		if domain.NormalizeQuotaUnit(quotaUnit) == domain.QuotaUnitMoney && effectiveHoldUnits == 0 {
			effectiveHoldUnits = holdMicro
		}
		if err := s.releaseSubscriptionWindowsTx(ctx, tx, wTotalID, w5ID, w7ID, effectiveHoldUnits); err != nil {
			return false, err
		}
		if pending != nil {
			rec := pending.Record
			if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
				return false, domain.ErrConflict
			}
			if err := s.insertUsage(ctx, tx, *pending, domain.FundingSubscription, 0, 0, 0); err != nil {
				return false, err
			}
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return true, nil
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
		INSERT INTO ledger_entries (id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation)
		VALUES (?, ?, ?, ?, 'release', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
	`), newID("ldg"), requestID, userID, &apiKeyID, holdMicro, balanceAfter, note, "release:"+requestID, nowVal); err != nil {
		return false, classifyDBErr(err)
	}

	if pending != nil {
		rec := pending.Record
		if rec.UserID != userID || rec.APIKeyID != apiKeyID || rec.ModelID != modelID {
			return false, domain.ErrConflict
		}
		if err := s.insertUsage(ctx, tx, *pending, domain.FundingWallet, 0, 0, 0); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) ListLedgerEntries(ctx context.Context, userID string, limit int) ([]domain.LedgerEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.rebind(`
		SELECT id, request_id, user_id, api_key_id, event_type, delta_micro, balance_after_micro, note, idempotency_key, created_at, ledger_generation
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
		if err := rows.Scan(&e.ID, &e.RequestID, &e.UserID, &keyID, &e.EventType, &e.DeltaMicro, &e.BalanceAfterMicro, &e.Note, &e.IdempotencyKey, &ca, &e.LedgerGeneration); err != nil {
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
