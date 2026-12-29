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

// tryHoldSubscriptionTx checks all active plans covering req.ModelID & modality in deterministic priority order.
// Returns (hold, usedSubscription, walletFallbackNotice, err).
func (s *Store) tryHoldSubscriptionTx(ctx context.Context, tx *sql.Tx, req HoldRequest, now time.Time) (domain.Hold, bool, bool, error) {
	if req.ForceWallet || strings.TrimSpace(req.ModelID) == "" {
		return domain.Hold{}, false, false, nil
	}
	nowVal := s.nowParam(now)

	rows, err := tx.QueryContext(ctx, s.rebind(`
		SELECT us.id, us.user_id, us.plan_id, us.plan_revision, us.status, us.starts_at, us.expires_at,
		       us.source, us.source_ref, us.wallet_opt_in,
		       p.id, p.revision, p.name, p.price_micro, p.duration_days,
		       p.quota_unit, p.quota_total, p.quota_5h_micro, p.quota_7d_micro,
		       p.stacking_mode, p.model_scope_json, p.model_weights_json, p.output_token_weight,
		       p.enabled, p.sort_order
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ? AND us.status IN ('active','scheduled') AND us.starts_at <= ? AND us.expires_at > ?
	`), req.UserID, nowVal, nowVal)
	if err != nil {
		return domain.Hold{}, false, false, err
	}
	var candidates []activeSubCandidate
	for rows.Next() {
		var (
			c                      activeSubCandidate
			sa, ea                 any
			qTotal, q5, q7         sql.NullInt64
			scopeJSON, weightsJSON string
		)
		if err := rows.Scan(
			&c.sub.ID, &c.sub.UserID, &c.sub.PlanID, &c.sub.PlanRevision, &c.sub.Status, &sa, &ea,
			&c.sub.Source, &c.sub.SourceRef, &c.sub.WalletOptIn,
			&c.plan.ID, &c.plan.Revision, &c.plan.Name, &c.plan.PriceMicro, &c.plan.DurationDays,
			&c.plan.QuotaUnit, &qTotal, &q5, &q7,
			&c.plan.StackingMode, &scopeJSON, &weightsJSON, &c.plan.OutputTokenWeight,
			&c.plan.Enabled, &c.plan.SortOrder,
		); err != nil {
			_ = rows.Close()
			return domain.Hold{}, false, false, err
		}
		c.sub.StartsAt = parseSQLTime(sa)
		c.sub.ExpiresAt = parseSQLTime(ea)
		c.plan.QuotaUnit = domain.NormalizeQuotaUnit(c.plan.QuotaUnit)
		c.plan.StackingMode = domain.NormalizeStackingMode(c.plan.StackingMode)
		if qTotal.Valid {
			v := qTotal.Int64
			c.plan.QuotaTotal = &v
		}
		if q5.Valid {
			v := q5.Int64
			c.plan.Quota5hMicro = &v
		}
		if q7.Valid {
			v := q7.Int64
			c.plan.Quota7dMicro = &v
		}
		c.plan.ModelScope = unmarshalStrictStringSlice(scopeJSON)
		c.plan.ModelWeights = unmarshalModelWeights(weightsJSON)
		if planCoversModelAndModality(c.plan, req) {
			candidates = append(candidates, c)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return domain.Hold{}, false, false, err
	}
	// Close before writing windows: the SQLite pool permits only one connection.
	if err := rows.Close(); err != nil {
		return domain.Hold{}, false, false, err
	}
	if len(candidates) == 0 {
		return domain.Hold{}, false, false, nil
	}

	sortActiveSubCandidates(candidates)

	anyWalletOptIn := false
	var bestQuotaErr *domain.QuotaExceededError

	for _, cand := range candidates {
		if cand.sub.WalletOptIn {
			anyWalletOptIn = true
		}
		unit := cand.plan.NormalizedQuotaUnit()
		holdUnits := computeHoldQuotaUnits(cand.plan, req)

		// Lock enabled windows in deterministic order (total -> 5h -> 7d) to avoid PG deadlocks.
		var windows []pinnedWindow
		if cand.plan.QuotaTotal != nil {
			w, err := s.lockOrInitWindowTx(ctx, tx, cand.sub.ID, domain.WindowKindTotal, cand.sub.StartsAt, cand.sub.ExpiresAt, now, *cand.plan.QuotaTotal)
			if err != nil {
				return domain.Hold{}, false, false, err
			}
			windows = append(windows, w)
		}
		if cand.plan.Quota5hMicro != nil {
			w, err := s.lockOrInitWindowTx(ctx, tx, cand.sub.ID, domain.WindowKind5h, cand.sub.StartsAt, cand.sub.ExpiresAt, now, *cand.plan.Quota5hMicro)
			if err != nil {
				return domain.Hold{}, false, false, err
			}
			windows = append(windows, w)
		}
		if cand.plan.Quota7dMicro != nil {
			w, err := s.lockOrInitWindowTx(ctx, tx, cand.sub.ID, domain.WindowKind7d, cand.sub.StartsAt, cand.sub.ExpiresAt, now, *cand.plan.Quota7dMicro)
			if err != nil {
				return domain.Hold{}, false, false, err
			}
			windows = append(windows, w)
		}

		var limiting *pinnedWindow
		for i := range windows {
			w := &windows[i]
			if w.used+w.held+holdUnits > w.limit {
				if limiting == nil || w.remaining < limiting.remaining {
					limiting = w
				}
			}
		}
		if limiting != nil {
			bestQuotaErr = preferQuotaExceeded(bestQuotaErr, &domain.QuotaExceededError{
				QuotaUnit:           unit,
				LimitingWindow:      limiting.kind,
				ResetsAt:            limiting.resetsAt,
				RemainingMicro:      limiting.remaining,
				RequiredMicro:       holdUnits,
				WalletOptInRequired: true,
			})
			continue
		}

		var (
			wTotalID, w5ID, w7ID *string
			updatedIDs           []string
			blocked              *pinnedWindow
		)
		for i := range windows {
			w := &windows[i]
			res, err := tx.ExecContext(ctx, s.rebind(`
				UPDATE subscription_window_usage
				SET held_micro = held_micro + ?
				WHERE id = ? AND used_micro + held_micro + ? <= ?
			`), holdUnits, w.id, holdUnits, w.limit)
			if err != nil {
				return domain.Hold{}, false, false, err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				blocked = w
				break
			}
			updatedIDs = append(updatedIDs, w.id)
			idCopy := w.id
			switch w.kind {
			case domain.WindowKindTotal:
				wTotalID = &idCopy
			case domain.WindowKind5h:
				w5ID = &idCopy
			case domain.WindowKind7d:
				w7ID = &idCopy
			}
		}
		if blocked != nil {
			for _, uid := range updatedIDs {
				if _, err := tx.ExecContext(ctx, s.rebind(`
					UPDATE subscription_window_usage
					SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END
					WHERE id = ?
				`), holdUnits, holdUnits, uid); err != nil {
					return domain.Hold{}, false, false, err
				}
			}
			bestQuotaErr = preferQuotaExceeded(bestQuotaErr, &domain.QuotaExceededError{
				QuotaUnit:           unit,
				LimitingWindow:      blocked.kind,
				ResetsAt:            blocked.resetsAt,
				RemainingMicro:      blocked.remaining,
				RequiredMicro:       holdUnits,
				WalletOptInRequired: true,
			})
			continue
		}

		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO holds (
				request_id, user_id, api_key_id, model_id, endpoint, hold_micro, settled_micro,
				status, created_at, updated_at, funding_source, retail_snapshot_json, retail_revision,
				user_subscription_id, window_total_id, window_5h_id, window_7d_id,
				quota_unit, hold_units, settled_units, ledger_generation
			) VALUES (?, ?, ?, ?, ?, ?, 0, 'held', ?, ?, 'subscription', ?, ?, ?, ?, ?, ?, ?, ?, 0, (SELECT generation FROM ledger_maintenance WHERE id=1))
		`), req.RequestID, req.UserID, req.APIKeyID, req.ModelID, req.Endpoint, req.HoldMicro,
			nowVal, nowVal, req.RetailSnapshot, req.RetailRevision,
			cand.sub.ID, wTotalID, w5ID, w7ID, unit, holdUnits); err != nil {
			return domain.Hold{}, false, false, classifyDBErr(err)
		}

		subCopy := cand.sub.ID
		return domain.Hold{
			RequestID:          req.RequestID,
			UserID:             req.UserID,
			APIKeyID:           req.APIKeyID,
			ModelID:            req.ModelID,
			Endpoint:           req.Endpoint,
			FundingSource:      domain.FundingSubscription,
			UserSubscriptionID: &subCopy,
			WindowTotalID:      wTotalID,
			Window5hID:         w5ID,
			Window7dID:         w7ID,
			QuotaUnit:          unit,
			HoldUnits:          holdUnits,
			HoldMicro:          req.HoldMicro,
			Status:             "held",
			CreatedAt:          now,
			UpdatedAt:          now,
		}, true, false, nil
	}

	if anyWalletOptIn {
		return domain.Hold{}, false, true, nil
	}
	return domain.Hold{}, false, false, bestQuotaErr
}

func (s *Store) lockOrInitWindowTx(ctx context.Context, tx *sql.Tx, subID, kind string, startsAt, expiresAt, now time.Time, limit int64) (pinnedWindow, error) {
	wStart, wEnd := windowBounds(kind, startsAt, expiresAt, now)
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

func (s *Store) settleSubscriptionWindowsTx(ctx context.Context, tx *sql.Tx, wTotalID, w5ID, w7ID sql.NullString, holdUnits, actualUnits int64) error {
	for _, wid := range []sql.NullString{wTotalID, w5ID, w7ID} {
		if !wid.Valid || wid.String == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE subscription_window_usage
			SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END,
			    used_micro = used_micro + ?
			WHERE id = ?
		`), holdUnits, holdUnits, actualUnits, wid.String); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) releaseSubscriptionWindowsTx(ctx context.Context, tx *sql.Tx, wTotalID, w5ID, w7ID sql.NullString, holdUnits int64) error {
	for _, wid := range []sql.NullString{wTotalID, w5ID, w7ID} {
		if !wid.Valid || wid.String == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE subscription_window_usage
			SET held_micro = CASE WHEN held_micro >= ? THEN held_micro - ? ELSE 0 END
			WHERE id = ?
		`), holdUnits, holdUnits, wid.String); err != nil {
			return err
		}
	}
	return nil
}

// ExpireSubscriptions archives elapsed subscriptions and promotes due scheduled subscriptions in the background.
func (s *Store) ExpireSubscriptions(ctx context.Context, now time.Time) (int64, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if errors.Is(err, domain.ErrLedgerMaintenance) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	nowParam := s.nowParam(now.UTC())
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status = 'expired' WHERE status IN ('active','scheduled') AND expires_at <= ?`), nowParam)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status = 'active' WHERE status = 'scheduled' AND starts_at <= ? AND expires_at > ?`), nowParam, nowParam); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}
