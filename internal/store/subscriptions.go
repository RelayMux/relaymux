package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CreatePlan(ctx context.Context, actor domain.Actor, p domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	if err := p.Validate(); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if strings.TrimSpace(p.ID) == "" {
		p.ID = newID("pln")
	}
	p.Revision = 1
	if p.SortOrder == 0 {
		p.SortOrder = 100
	}
	scopeJSON := marshalStringSlice(p.ModelScope, []string{"*"})

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO subscription_plans
			(id, revision, name, price_micro, duration_days, quota_5h_micro, quota_7d_micro, model_scope_json, enabled, sort_order)
		VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, ?)
	`), p.ID, p.Name, p.PriceMicro, p.DurationDays, p.Quota5hMicro, p.Quota7dMicro, scopeJSON, p.Enabled, p.SortOrder)
	if err != nil {
		return domain.SubscriptionPlan{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "plan.create", p.ID, map[string]any{"revision": 1, "name": p.Name, "price_micro": p.PriceMicro}); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	return s.GetPlanRevision(ctx, p.ID, 1)
}

// UpdatePlan publishes a new immutable revision (revision + 1) so active subscriptions,
// pending orders, and issued redeem batches remain pinned to their exact original terms.
func (s *Store) UpdatePlan(ctx context.Context, actor domain.Actor, p domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	p.ID = strings.TrimSpace(p.ID)
	p.Name = strings.TrimSpace(p.Name)
	if p.ID == "" {
		return domain.SubscriptionPlan{}, fmt.Errorf("%w: plan id required", domain.ErrInvalidConfig)
	}
	if err := p.Validate(); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if p.SortOrder == 0 {
		p.SortOrder = 100
	}
	scopeJSON := marshalStringSlice(p.ModelScope, []string{"*"})

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var maxRev sql.NullInt64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT MAX(revision) FROM subscription_plans WHERE id = ?`), p.ID).Scan(&maxRev); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if !maxRev.Valid {
		return domain.SubscriptionPlan{}, domain.ErrNotFound
	}
	if p.Revision > 0 && p.Revision != maxRev.Int64 {
		return domain.SubscriptionPlan{}, domain.ErrConflict
	}
	nextRev := maxRev.Int64 + 1
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO subscription_plans
			(id, revision, name, price_micro, duration_days, quota_5h_micro, quota_7d_micro, model_scope_json, enabled, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), p.ID, nextRev, p.Name, p.PriceMicro, p.DurationDays, p.Quota5hMicro, p.Quota7dMicro, scopeJSON, p.Enabled, p.SortOrder)
	if err != nil {
		return domain.SubscriptionPlan{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "plan.update", p.ID, map[string]any{"revision": nextRev, "name": p.Name, "price_micro": p.PriceMicro, "enabled": p.Enabled}); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	return s.GetPlanRevision(ctx, p.ID, nextRev)
}

func (s *Store) GetPlanRevision(ctx context.Context, id string, rev int64) (domain.SubscriptionPlan, error) {
	q := s.rebind(`
		SELECT id, revision, name, price_micro, duration_days, quota_5h_micro, quota_7d_micro, model_scope_json, enabled, sort_order
		FROM subscription_plans WHERE id = ? AND revision = ?
	`)
	return scanPlan(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id), rev))
}

func (s *Store) GetLatestPlan(ctx context.Context, id string) (domain.SubscriptionPlan, error) {
	q := s.rebind(`
		SELECT id, revision, name, price_micro, duration_days, quota_5h_micro, quota_7d_micro, model_scope_json, enabled, sort_order
		FROM subscription_plans WHERE id = ? ORDER BY revision DESC LIMIT 1
	`)
	return scanPlan(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListLatestPlans(ctx context.Context, enabledOnly bool) ([]domain.SubscriptionPlan, error) {
	q := `
		SELECT p.id, p.revision, p.name, p.price_micro, p.duration_days,
		       p.quota_5h_micro, p.quota_7d_micro, p.model_scope_json, p.enabled, p.sort_order
		FROM subscription_plans p
		INNER JOIN (
			SELECT id, MAX(revision) AS max_rev FROM subscription_plans GROUP BY id
		) latest ON latest.id = p.id AND latest.max_rev = p.revision
	`
	if enabledOnly {
		if s.driver == DriverPostgres {
			q += ` WHERE p.enabled = TRUE`
		} else {
			q += ` WHERE p.enabled = 1`
		}
	}
	q += ` ORDER BY p.sort_order ASC, p.id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.SubscriptionPlan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanPlan(sc rowScanner) (domain.SubscriptionPlan, error) {
	var (
		p      domain.SubscriptionPlan
		q5, q7 sql.NullInt64
		scope  string
	)
	err := sc.Scan(&p.ID, &p.Revision, &p.Name, &p.PriceMicro, &p.DurationDays, &q5, &q7, &scope, &p.Enabled, &p.SortOrder)
	if err == sql.ErrNoRows {
		return domain.SubscriptionPlan{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if q5.Valid {
		v := q5.Int64
		p.Quota5hMicro = &v
	}
	if q7.Valid {
		v := q7.Int64
		p.Quota7dMicro = &v
	}
	p.ModelScope = unmarshalStrictStringSlice(scope)
	return p, nil
}

// AdminGrantSubscription grants the latest enabled revision of a plan to a user inside a single audited tx.
func (s *Store) AdminGrantSubscription(ctx context.Context, actor domain.Actor, userID, planID string, now time.Time) (domain.UserSubscription, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	plan, err := s.GetLatestPlan(ctx, planID)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if !plan.Enabled {
		return domain.UserSubscription{}, fmt.Errorf("%w: plan is disabled", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	defer func() { _ = tx.Rollback() }()

	ref := newID("grant")
	subID, err := s.grantPlanTx(ctx, tx, userID, plan.ID, plan.Revision, "admin", ref, now)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if err := s.audit(ctx, tx, actor, "subscription.grant", userID, map[string]any{
		"subscription_id": subID,
		"plan_id":         plan.ID,
		"plan_revision":   plan.Revision,
	}); err != nil {
		return domain.UserSubscription{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserSubscription{}, err
	}
	return s.GetSubscriptionByID(ctx, subID)
}

func (s *Store) GetSubscriptionByID(ctx context.Context, id string) (domain.UserSubscription, error) {
	q := s.rebind(`
		SELECT id, user_id, plan_id, plan_revision, status, starts_at, expires_at, source, source_ref, wallet_opt_in
		FROM user_subscriptions WHERE id = ?
	`)
	var (
		sub    domain.UserSubscription
		sa, ea any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)).Scan(
		&sub.ID, &sub.UserID, &sub.PlanID, &sub.PlanRevision, &sub.Status, &sa, &ea, &sub.Source, &sub.SourceRef, &sub.WalletOptIn,
	)
	if err == sql.ErrNoRows {
		return domain.UserSubscription{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.UserSubscription{}, err
	}
	sub.StartsAt = parseSQLTime(sa)
	sub.ExpiresAt = parseSQLTime(ea)
	return sub, nil
}

// GetActiveSubscription returns the user's active subscription along with anchored 5h/7d window usage.
func (s *Store) GetActiveSubscription(ctx context.Context, userID string, now time.Time) (*domain.ActiveSubscriptionSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	_, _ = s.db.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status='expired' WHERE user_id=? AND status='active' AND expires_at<=?`), userID, s.nowParam(now))

	q := s.rebind(`
		SELECT us.id, us.user_id, us.plan_id, us.plan_revision, us.status, us.starts_at, us.expires_at, us.source, us.source_ref, us.wallet_opt_in,
		       p.id, p.revision, p.name, p.price_micro, p.duration_days, p.quota_5h_micro, p.quota_7d_micro, p.model_scope_json, p.enabled, p.sort_order
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ? AND us.status = 'active' AND us.starts_at <= ? AND us.expires_at > ?
		LIMIT 1
	`)
	var (
		sub    domain.UserSubscription
		plan   domain.SubscriptionPlan
		sa, ea any
		q5, q7 sql.NullInt64
		scope  string
	)
	err := s.db.QueryRowContext(ctx, q, userID, s.nowParam(now), s.nowParam(now)).Scan(
		&sub.ID, &sub.UserID, &sub.PlanID, &sub.PlanRevision, &sub.Status, &sa, &ea, &sub.Source, &sub.SourceRef, &sub.WalletOptIn,
		&plan.ID, &plan.Revision, &plan.Name, &plan.PriceMicro, &plan.DurationDays, &q5, &q7, &scope, &plan.Enabled, &plan.SortOrder,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sub.StartsAt = parseSQLTime(sa)
	sub.ExpiresAt = parseSQLTime(ea)
	if q5.Valid {
		v := q5.Int64
		plan.Quota5hMicro = &v
	}
	if q7.Valid {
		v := q7.Int64
		plan.Quota7dMicro = &v
	}
	plan.ModelScope = unmarshalStrictStringSlice(scope)

	summary := &domain.ActiveSubscriptionSummary{Subscription: sub, Plan: plan}
	if plan.Quota5hMicro != nil {
		w, err := s.readWindowUsage(ctx, sub.ID, domain.WindowKind5h, sub.StartsAt, now, domain.Window5hDuration, *plan.Quota5hMicro)
		if err != nil {
			return nil, err
		}
		summary.Window5h = &w
	}
	if plan.Quota7dMicro != nil {
		w, err := s.readWindowUsage(ctx, sub.ID, domain.WindowKind7d, sub.StartsAt, now, domain.Window7dDuration, *plan.Quota7dMicro)
		if err != nil {
			return nil, err
		}
		summary.Window7d = &w
	}
	return summary, nil
}

func (s *Store) readWindowUsage(ctx context.Context, subID, kind string, startsAt, now time.Time, period time.Duration, limit int64) (domain.WindowUsage, error) {
	wStart, wEnd := domain.AnchorWindow(startsAt, now, period)
	out := domain.WindowUsage{
		UserSubscriptionID: subID,
		WindowKind:         kind,
		WindowStart:        wStart,
		WindowEnd:          wEnd,
		LimitMicro:         limit,
		RemainingMicro:     limit,
	}
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id, used_micro, held_micro
		FROM subscription_window_usage
		WHERE user_subscription_id = ? AND window_kind = ? AND window_start = ?
	`), subID, kind, s.nowParam(wStart)).Scan(&out.ID, &out.UsedMicro, &out.HeldMicro)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return domain.WindowUsage{}, err
	}
	rem := limit - out.UsedMicro - out.HeldMicro
	if rem < 0 {
		rem = 0
	}
	out.RemainingMicro = rem
	return out, nil
}

// SetSubscriptionWalletOptIn toggles explicit overage wallet billing consent on a user's active subscription.
func (s *Store) SetSubscriptionWalletOptIn(ctx context.Context, userID string, optIn bool) (domain.UserSubscription, error) {
	now := time.Now().UTC()
	_, _ = s.db.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status='expired' WHERE user_id=? AND status='active' AND expires_at<=?`), userID, s.nowParam(now))
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE user_subscriptions SET wallet_opt_in = ?
		WHERE user_id = ? AND status = 'active' AND expires_at > ?
	`), optIn, userID, s.nowParam(now))
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.UserSubscription{}, domain.ErrNotFound
	}
	sum, err := s.GetActiveSubscription(ctx, userID, now)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if sum == nil {
		return domain.UserSubscription{}, domain.ErrNotFound
	}
	return sum.Subscription, nil
}
