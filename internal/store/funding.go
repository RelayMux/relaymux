package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type pinnedWindow struct {
	id        string
	kind      string
	limit     int64
	used      int64
	held      int64
	remaining int64
	resetsAt  time.Time
}

func planCoversModel(scope []string, modelID string) bool {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	for _, s := range scope {
		s = strings.TrimSpace(s)
		if s == "*" || (s != "" && s == modelID) {
			return true
		}
	}
	return false
}

func (s *Store) reserveKeyBudgetTx(ctx context.Context, tx *sql.Tx, keyID string, holdMicro int64, nowVal any) error {
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE api_keys
		SET held_micro = held_micro + ?, updated_at = ?
		WHERE id = ? AND status = 'active'
		  AND (budget_micro IS NULL OR spent_micro + held_micro + ? <= budget_micro)
	`), holdMicro, nowVal, keyID, holdMicro)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 1 {
		return nil
	}
	var status string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT status FROM api_keys WHERE id = ?`), keyID).Scan(&status)
	if err == sql.ErrNoRows {
		return domain.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "active" {
		return domain.ErrUnauthorized
	}
	return domain.ErrKeyBudgetExceeded
}

func (s *Store) settleKeyBudgetTx(ctx context.Context, tx *sql.Tx, keyID string, holdMicro, actualMicro int64, nowVal any) error {
	_, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE api_keys
		SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
		    spent_micro = spent_micro + ?,
		    updated_at = ?
		WHERE id = ?
	`), holdMicro, holdMicro, actualMicro, nowVal, keyID)
	return err
}

func (s *Store) releaseKeyBudgetTx(ctx context.Context, tx *sql.Tx, keyID string, holdMicro int64, nowVal any) error {
	_, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE api_keys
		SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
		    updated_at = ?
		WHERE id = ?
	`), holdMicro, holdMicro, nowVal, keyID)
	return err
}

// tryHoldSubscriptionTx checks for an active plan covering req.ModelID.
// Returns (hold, usedSubscription, walletFallbackNotice, err).
func (s *Store) tryHoldSubscriptionTx(ctx context.Context, tx *sql.Tx, req HoldRequest, now time.Time) (domain.Hold, bool, bool, error) {
	if req.ForceWallet || strings.TrimSpace(req.ModelID) == "" {
		return domain.Hold{}, false, false, nil
	}
	nowVal := s.nowParam(now)

	q := s.rebind(`
		SELECT us.id, us.starts_at, us.wallet_opt_in,
		       p.quota_5h_micro, p.quota_7d_micro, p.model_scope_json
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ? AND us.status IN ('active','scheduled') AND us.starts_at <= ? AND us.expires_at > ?
		ORDER BY us.starts_at DESC, us.id LIMIT 1
	`)
	var (
		subID       string
		startsRaw   any
		walletOptIn bool
		q5, q7      sql.NullInt64
		scopeJSON   string
	)
	err := tx.QueryRowContext(ctx, q, req.UserID, nowVal, nowVal).Scan(&subID, &startsRaw, &walletOptIn, &q5, &q7, &scopeJSON)
	if err == sql.ErrNoRows {
		return domain.Hold{}, false, false, nil
	}
	if err != nil {
		return domain.Hold{}, false, false, err
	}
	scope := unmarshalStrictStringSlice(scopeJSON)
	if !planCoversModel(scope, req.ModelID) {
		return domain.Hold{}, false, false, nil
	}
	startsAt := parseSQLTime(startsRaw)

	// Ensure and lock enabled windows in deterministic order (5h then 7d) to avoid PG deadlocks.
	var windows []pinnedWindow
	if q5.Valid {
		w, err := s.lockOrInitWindowTx(ctx, tx, subID, domain.WindowKind5h, startsAt, now, domain.Window5hDuration, q5.Int64)
		if err != nil {
			return domain.Hold{}, false, false, err
		}
		windows = append(windows, w)
	}
	if q7.Valid {
		w, err := s.lockOrInitWindowTx(ctx, tx, subID, domain.WindowKind7d, startsAt, now, domain.Window7dDuration, q7.Int64)
		if err != nil {
			return domain.Hold{}, false, false, err
		}
		windows = append(windows, w)
	}

	var limiting *pinnedWindow
	for i := range windows {
		w := &windows[i]
		if w.used+w.held+req.HoldMicro > w.limit {
			if limiting == nil || w.remaining < limiting.remaining {
				limiting = w
			}
		}
	}
	if limiting != nil {
		if walletOptIn {
			return domain.Hold{}, false, true, nil
		}
		return domain.Hold{}, false, false, &domain.QuotaExceededError{
			LimitingWindow:      limiting.kind,
			ResetsAt:            limiting.resetsAt,
			RemainingMicro:      limiting.remaining,
			RequiredMicro:       req.HoldMicro,
			WalletOptInRequired: true,
		}
	}

	var w5ID, w7ID *string
	for _, w := range windows {
		res, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE subscription_window_usage
			SET held_micro = held_micro + ?
			WHERE id = ? AND used_micro + held_micro + ? <= ?
		`), req.HoldMicro, w.id, req.HoldMicro, w.limit)
		if err != nil {
			return domain.Hold{}, false, false, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			if walletOptIn {
				return domain.Hold{}, false, true, nil
			}
			return domain.Hold{}, false, false, &domain.QuotaExceededError{
				LimitingWindow:      w.kind,
				ResetsAt:            w.resetsAt,
				RemainingMicro:      w.remaining,
				RequiredMicro:       req.HoldMicro,
				WalletOptInRequired: true,
			}
		}
		idCopy := w.id
		if w.kind == domain.WindowKind5h {
			w5ID = &idCopy
		} else {
			w7ID = &idCopy
		}
	}

	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO holds (
			request_id, user_id, api_key_id, model_id, endpoint, hold_micro, settled_micro,
			status, created_at, updated_at, funding_source, retail_snapshot_json, retail_revision,
			user_subscription_id, window_5h_id, window_7d_id, ledger_generation
		) VALUES (?, ?, ?, ?, ?, ?, 0, 'held', ?, ?, 'subscription', ?, ?, ?, ?, ?,(SELECT generation FROM ledger_maintenance WHERE id=1))
	`), req.RequestID, req.UserID, req.APIKeyID, req.ModelID, req.Endpoint, req.HoldMicro,
		nowVal, nowVal, req.RetailSnapshot, req.RetailRevision, subID, w5ID, w7ID); err != nil {
		return domain.Hold{}, false, false, classifyDBErr(err)
	}

	subCopy := subID
	return domain.Hold{
		RequestID:          req.RequestID,
		UserID:             req.UserID,
		APIKeyID:           req.APIKeyID,
		ModelID:            req.ModelID,
		Endpoint:           req.Endpoint,
		FundingSource:      domain.FundingSubscription,
		UserSubscriptionID: &subCopy,
		Window5hID:         w5ID,
		Window7dID:         w7ID,
		HoldMicro:          req.HoldMicro,
		Status:             "held",
		CreatedAt:          now,
		UpdatedAt:          now,
	}, true, false, nil
}

func (s *Store) lockOrInitWindowTx(ctx context.Context, tx *sql.Tx, subID, kind string, startsAt, now time.Time, period time.Duration, limit int64) (pinnedWindow, error) {
	wStart, wEnd := domain.AnchorWindow(startsAt, now, period)
	startParam := s.nowParam(wStart)
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO subscription_window_usage (id, user_subscription_id, window_kind, window_start, used_micro, held_micro)
		VALUES (?, ?, ?, ?, 0, 0)
		ON CONFLICT(user_subscription_id, window_kind, window_start) DO NOTHING
	`), newID("win"), subID, kind, startParam); err != nil {
		return pinnedWindow{}, err
	}
	q := s.rebind(`
		SELECT id, used_micro, held_micro
		FROM subscription_window_usage
		WHERE user_subscription_id = ? AND window_kind = ? AND window_start = ?
	`)
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE`
	}
	w := pinnedWindow{kind: kind, limit: limit, resetsAt: wEnd}
	if err := tx.QueryRowContext(ctx, q, subID, kind, startParam).Scan(&w.id, &w.used, &w.held); err != nil {
		return pinnedWindow{}, err
	}
	w.remaining = limit - w.used - w.held
	if w.remaining < 0 {
		w.remaining = 0
	}
	return w, nil
}

func (s *Store) settleSubscriptionWindowsTx(ctx context.Context, tx *sql.Tx, w5ID, w7ID sql.NullString, holdMicro, actualMicro int64) error {
	for _, wid := range []sql.NullString{w5ID, w7ID} {
		if !wid.Valid || wid.String == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE subscription_window_usage
			SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
			    used_micro = used_micro + ?
			WHERE id = ?
		`), holdMicro, holdMicro, actualMicro, wid.String); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) releaseSubscriptionWindowsTx(ctx context.Context, tx *sql.Tx, w5ID, w7ID sql.NullString, holdMicro int64) error {
	for _, wid := range []sql.NullString{w5ID, w7ID} {
		if !wid.Valid || wid.String == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE subscription_window_usage
			SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END
			WHERE id = ?
		`), holdMicro, holdMicro, wid.String); err != nil {
			return err
		}
	}
	return nil
}

// ExpireSubscriptions archives elapsed active subscriptions in the background so hot-path holds remain read-only for non-subscribers.
func (s *Store) ExpireSubscriptions(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if errors.Is(err, domain.ErrLedgerMaintenance) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status = 'expired' WHERE status = 'active' AND expires_at <= ?`), s.nowParam(now.UTC()))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
