package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type fulfilledPlan struct {
	Sub  domain.UserSubscription
	Plan domain.SubscriptionPlan
}

// Fulfil the exact revision reserved by an order, code or admin grant. Callers
// validate availability at issuance and commit the source event in the same tx.
func (s *Store) grantPlanTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time) (string, error) {
	return s.fulfilPlanTx(ctx, tx, userID, planID, revision, source, ref, now, false)
}

func (s *Store) fulfilPlanTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time, queue bool) (string, error) {
	res, err := s.fulfilPlanDetailsTx(ctx, tx, userID, planID, revision, source, ref, now, queue)
	if err != nil {
		return "", err
	}
	return res.Sub.ID, nil
}

func (s *Store) fulfilPlanDetailsTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time, queue bool) (fulfilledPlan, error) {
	if userID == "" || planID == "" || revision <= 0 || ref == "" || now.IsZero() || (source != "admin" && source != "redeem" && source != "payment") {
		return fulfilledPlan{}, domain.ErrInvalidConfig
	}
	now = now.UTC()
	var user string
	lock := "SELECT id FROM users WHERE id=?"
	if s.driver == DriverPostgres {
		lock += " FOR UPDATE"
	}
	if err := tx.QueryRowContext(ctx, s.rebind(lock), userID).Scan(&user); err != nil {
		if err == sql.ErrNoRows {
			return fulfilledPlan{}, domain.ErrNotFound
		}
		return fulfilledPlan{}, err
	}
	var (
		plan           domain.SubscriptionPlan
		qTotal, q5, q7 sql.NullInt64
	)
	plan.ID = planID
	plan.Revision = revision
	err := tx.QueryRowContext(ctx, s.rebind(`
		SELECT name, duration_days, quota_unit, quota_total, quota_5h_micro, quota_7d_micro, stacking_mode
		FROM subscription_plans WHERE id=? AND revision=?
	`), planID, revision).Scan(&plan.Name, &plan.DurationDays, &plan.QuotaUnit, &qTotal, &q5, &q7, &plan.StackingMode)
	if err == sql.ErrNoRows {
		return fulfilledPlan{}, domain.ErrNotFound
	}
	if err != nil {
		return fulfilledPlan{}, err
	}
	if plan.DurationDays < 1 || plan.DurationDays > 365*10000 {
		return fulfilledPlan{}, fmt.Errorf("%w: invalid duration", domain.ErrInvalidConfig)
	}
	plan.QuotaUnit = domain.NormalizeQuotaUnit(plan.QuotaUnit)
	plan.StackingMode = domain.NormalizeStackingMode(plan.StackingMode)
	if qTotal.Valid {
		v := qTotal.Int64
		plan.QuotaTotal = &v
	}
	if q5.Valid {
		v := q5.Int64
		plan.Quota5hMicro = &v
	}
	if q7.Valid {
		v := q7.Int64
		plan.Quota7dMicro = &v
	}
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE user_subscriptions SET status='expired' WHERE user_id=? AND status IN ('active','scheduled') AND expires_at<=?"), userID, s.nowParam(now)); err != nil {
		return fulfilledPlan{}, err
	}
	start, status := now, "active"
	normStacking := plan.StackingMode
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
				return fulfilledPlan{}, domain.ErrConflict
			}
			start, status = parseSQLTime(prior), "scheduled"
			if !start.After(now) {
				return fulfilledPlan{}, domain.ErrInvalidConfig
			}
		} else if err != sql.ErrNoRows {
			return fulfilledPlan{}, err
		}
	}
	end := start.AddDate(0, 0, int(plan.DurationDays))
	if end.Year() > 9999 {
		return fulfilledPlan{}, fmt.Errorf("%w: invalid subscription expiry", domain.ErrInvalidConfig)
	}
	id := newID("sub")
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO user_subscriptions
  (id,user_id,plan_id,plan_revision,status,starts_at,expires_at,source,source_ref,stacking_mode)
  VALUES(?,?,?,?,?,?,?,?,?,?)`), id, userID, planID, revision, status, s.nowParam(start), s.nowParam(end), source, ref, normStacking)
	if err != nil {
		return fulfilledPlan{}, classifyDBErr(err)
	}
	return fulfilledPlan{
		Sub: domain.UserSubscription{
			ID:           id,
			UserID:       userID,
			PlanID:       planID,
			PlanRevision: revision,
			Status:       status,
			StartsAt:     start,
			ExpiresAt:    end,
			Source:       source,
			SourceRef:    ref,
		},
		Plan: plan,
	}, nil
}
