package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Fulfil the exact revision reserved by an order, code or admin grant. Callers
// validate availability at issuance and commit the source event in the same tx.
func (s *Store) grantPlanTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time) (string, error) {
	return s.fulfilPlanTx(ctx, tx, userID, planID, revision, source, ref, now, false)
}

func (s *Store) fulfilPlanTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time, queue bool) (string, error) {
	if userID == "" || planID == "" || revision <= 0 || ref == "" || now.IsZero() || (source != "admin" && source != "redeem" && source != "payment") {
		return "", domain.ErrInvalidConfig
	}
	now = now.UTC()
	var user string
	lock := "SELECT id FROM users WHERE id=?"
	if s.driver == DriverPostgres {
		lock += " FOR UPDATE"
	}
	if err := tx.QueryRowContext(ctx, s.rebind(lock), userID).Scan(&user); err != nil {
		if err == sql.ErrNoRows {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	var (
		days         int64
		stackingMode string
	)
	err := tx.QueryRowContext(ctx, s.rebind("SELECT duration_days, stacking_mode FROM subscription_plans WHERE id=? AND revision=?"), planID, revision).Scan(&days, &stackingMode)
	if err == sql.ErrNoRows {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if days < 1 || days > 365*10000 {
		return "", fmt.Errorf("%w: invalid duration", domain.ErrInvalidConfig)
	}
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE user_subscriptions SET status='expired' WHERE user_id=? AND status IN ('active','scheduled') AND expires_at<=?"), userID, s.nowParam(now)); err != nil {
		return "", err
	}
	start, status := now, "active"
	normStacking := domain.NormalizeStackingMode(stackingMode)
	if normStacking != domain.StackingModeParallel {
		var prior any
		q := s.rebind(`SELECT us.expires_at
			FROM user_subscriptions us
			WHERE us.user_id = ?
			  AND us.status IN ('active','scheduled')
			  AND us.expires_at > ?
			  AND us.stacking_mode = 'queue'
			ORDER BY us.expires_at DESC LIMIT 1`)
		err = tx.QueryRowContext(ctx, q, userID, s.nowParam(now)).Scan(&prior)
		if err == nil {
			if !queue {
				return "", domain.ErrConflict
			}
			start, status = parseSQLTime(prior), "scheduled"
			if !start.After(now) {
				return "", domain.ErrInvalidConfig
			}
		} else if err != sql.ErrNoRows {
			return "", err
		}
	}
	end := start.AddDate(0, 0, int(days))
	if end.Year() > 9999 {
		return "", fmt.Errorf("%w: invalid subscription expiry", domain.ErrInvalidConfig)
	}
	id := newID("sub")
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO user_subscriptions
  (id,user_id,plan_id,plan_revision,status,starts_at,expires_at,source,source_ref,stacking_mode)
  VALUES(?,?,?,?,?,?,?,?,?,?)`), id, userID, planID, revision, status, s.nowParam(start), s.nowParam(end), source, ref, normStacking)
	if err != nil {
		return "", classifyDBErr(err)
	}
	return id, nil
}
