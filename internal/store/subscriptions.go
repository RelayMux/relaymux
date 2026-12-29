package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const planSelectColumns = `id, revision, name, price_micro, duration_days, quota_unit, quota_total, quota_5h_micro, quota_7d_micro, stacking_mode, model_scope_json, model_weights_json, output_token_weight, enabled, sort_order`

type AdminGrantSubscriptionOptions struct {
	Queue     bool
	SourceRef string
}

func (s *Store) CreatePlan(ctx context.Context, actor domain.Actor, p domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.QuotaUnit = domain.NormalizeQuotaUnit(p.QuotaUnit)
	p.StackingMode = domain.NormalizeStackingMode(p.StackingMode)
	p.OutputTokenWeight = p.NormalizedOutputTokenWeight()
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
	weightsJSON := marshalModelWeights(p.ModelWeights)

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.validatePlanModelsTx(ctx, tx, p); err != nil {
		return domain.SubscriptionPlan{}, err
	}

	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO subscription_plans
			(id, revision, name, price_micro, duration_days, quota_unit, quota_total, quota_5h_micro, quota_7d_micro, stacking_mode, model_scope_json, model_weights_json, output_token_weight, enabled, sort_order)
		VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), p.ID, p.Name, p.PriceMicro, p.DurationDays, p.QuotaUnit, p.QuotaTotal, p.Quota5hMicro, p.Quota7dMicro, p.StackingMode, scopeJSON, weightsJSON, p.OutputTokenWeight, p.Enabled, p.SortOrder)
	if err != nil {
		return domain.SubscriptionPlan{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "plan.create", p.ID, map[string]any{
		"revision": 1, "name": p.Name, "price_micro": p.PriceMicro, "quota_unit": p.QuotaUnit, "stacking_mode": p.StackingMode,
	}); err != nil {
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
	p.QuotaUnit = domain.NormalizeQuotaUnit(p.QuotaUnit)
	p.StackingMode = domain.NormalizeStackingMode(p.StackingMode)
	p.OutputTokenWeight = p.NormalizedOutputTokenWeight()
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
	weightsJSON := marshalModelWeights(p.ModelWeights)

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := s.validatePlanModelsTx(ctx, tx, p); err != nil {
		return domain.SubscriptionPlan{}, err
	}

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
			(id, revision, name, price_micro, duration_days, quota_unit, quota_total, quota_5h_micro, quota_7d_micro, stacking_mode, model_scope_json, model_weights_json, output_token_weight, enabled, sort_order)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), p.ID, nextRev, p.Name, p.PriceMicro, p.DurationDays, p.QuotaUnit, p.QuotaTotal, p.Quota5hMicro, p.Quota7dMicro, p.StackingMode, scopeJSON, weightsJSON, p.OutputTokenWeight, p.Enabled, p.SortOrder)
	if err != nil {
		return domain.SubscriptionPlan{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "plan.update", p.ID, map[string]any{
		"revision": nextRev, "name": p.Name, "price_micro": p.PriceMicro, "quota_unit": p.QuotaUnit, "stacking_mode": p.StackingMode, "enabled": p.Enabled,
	}); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.SubscriptionPlan{}, err
	}
	return s.GetPlanRevision(ctx, p.ID, nextRev)
}

func (s *Store) GetPlanRevision(ctx context.Context, id string, rev int64) (domain.SubscriptionPlan, error) {
	q := s.rebind(`SELECT ` + planSelectColumns + ` FROM subscription_plans WHERE id = ? AND revision = ?`)
	return scanPlan(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id), rev))
}

func (s *Store) GetLatestPlan(ctx context.Context, id string) (domain.SubscriptionPlan, error) {
	q := s.rebind(`SELECT ` + planSelectColumns + ` FROM subscription_plans WHERE id = ? ORDER BY revision DESC LIMIT 1`)
	return scanPlan(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListLatestPlans(ctx context.Context, enabledOnly bool) ([]domain.SubscriptionPlan, error) {
	q := `
		SELECT p.id, p.revision, p.name, p.price_micro, p.duration_days,
		       p.quota_unit, p.quota_total, p.quota_5h_micro, p.quota_7d_micro,
		       p.stacking_mode, p.model_scope_json, p.model_weights_json, p.output_token_weight,
		       p.enabled, p.sort_order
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
		p                  domain.SubscriptionPlan
		qTotal, q5, q7     sql.NullInt64
		scope, weightsJSON string
	)
	err := sc.Scan(
		&p.ID, &p.Revision, &p.Name, &p.PriceMicro, &p.DurationDays,
		&p.QuotaUnit, &qTotal, &q5, &q7,
		&p.StackingMode, &scope, &weightsJSON, &p.OutputTokenWeight,
		&p.Enabled, &p.SortOrder,
	)
	if err == sql.ErrNoRows {
		return domain.SubscriptionPlan{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	p.QuotaUnit = domain.NormalizeQuotaUnit(p.QuotaUnit)
	p.StackingMode = domain.NormalizeStackingMode(p.StackingMode)
	p.OutputTokenWeight = p.NormalizedOutputTokenWeight()
	if qTotal.Valid {
		v := qTotal.Int64
		p.QuotaTotal = &v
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
	p.ModelWeights = unmarshalModelWeights(weightsJSON)
	return p, nil
}

// AdminGrantSubscription grants the latest enabled revision of a plan to a user inside a single audited tx.
func (s *Store) AdminGrantSubscription(ctx context.Context, actor domain.Actor, userID, planID string, now time.Time) (domain.UserSubscription, error) {
	sub, _, err := s.AdminGrantSubscriptionWithOptions(ctx, actor, userID, planID, now, AdminGrantSubscriptionOptions{})
	return sub, err
}

// AdminGrantSubscriptionWithOptions grants a plan with optional queue chaining and source_ref idempotency.
// Returns (sub, idempotentReplay, err).
func (s *Store) AdminGrantSubscriptionWithOptions(ctx context.Context, actor domain.Actor, userID, planID string, now time.Time, opts AdminGrantSubscriptionOptions) (domain.UserSubscription, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	userID = strings.TrimSpace(userID)
	planID = strings.TrimSpace(planID)
	ref := strings.TrimSpace(opts.SourceRef)
	hasCustomRef := ref != ""
	if !hasCustomRef {
		ref = newID("grant")
	}

	plan, err := s.GetLatestPlan(ctx, planID)
	if err != nil {
		return domain.UserSubscription{}, false, err
	}
	if !plan.Enabled {
		return domain.UserSubscription{}, false, fmt.Errorf("%w: plan is disabled", domain.ErrInvalidConfig)
	}
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.UserSubscription{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	if hasCustomRef {
		var existingID, existingUserID, existingPlanID string
		err := tx.QueryRowContext(ctx, s.rebind(`
			SELECT id, user_id, plan_id FROM user_subscriptions WHERE source = 'admin' AND source_ref = ?
		`), ref).Scan(&existingID, &existingUserID, &existingPlanID)
		if err == nil {
			if existingUserID != userID || existingPlanID != plan.ID {
				return domain.UserSubscription{}, false, domain.ErrConflict
			}
			_ = tx.Rollback()
			sub, err := s.GetSubscriptionByID(ctx, existingID)
			return sub, true, err
		}
		if err != sql.ErrNoRows {
			return domain.UserSubscription{}, false, err
		}
	}

	subID, err := s.fulfilPlanTx(ctx, tx, userID, plan.ID, plan.Revision, "admin", ref, now, opts.Queue)
	if err != nil {
		return domain.UserSubscription{}, false, err
	}
	if err := s.audit(ctx, tx, actor, "subscription.grant", userID, map[string]any{
		"subscription_id": subID,
		"plan_id":         plan.ID,
		"plan_revision":   plan.Revision,
		"source_ref":      ref,
		"queue":           opts.Queue,
	}); err != nil {
		return domain.UserSubscription{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserSubscription{}, false, err
	}
	sub, err := s.GetSubscriptionByID(ctx, subID)
	return sub, false, err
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

// ListActiveSubscriptions returns all currently active subscriptions ordered by deterministic deduction priority,
// populated with live total/5h/7d window usage.
func (s *Store) ListActiveSubscriptions(ctx context.Context, userID string, now time.Time) ([]domain.ActiveSubscriptionSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	q := s.rebind(`
		SELECT us.id, us.user_id, us.plan_id, us.plan_revision, us.status, us.starts_at, us.expires_at, us.source, us.source_ref, us.wallet_opt_in,
		       p.id, p.revision, p.name, p.price_micro, p.duration_days,
		       p.quota_unit, p.quota_total, p.quota_5h_micro, p.quota_7d_micro,
		       p.stacking_mode, p.model_scope_json, p.model_weights_json, p.output_token_weight,
		       p.enabled, p.sort_order
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ? AND us.status IN ('active','scheduled') AND us.starts_at <= ? AND us.expires_at > ?
	`)
	rows, err := s.db.QueryContext(ctx, q, userID, s.nowParam(now), s.nowParam(now))
	if err != nil {
		return nil, err
	}
	var candidates []activeSubCandidate
	for rows.Next() {
		var (
			c                  activeSubCandidate
			sa, ea             any
			qTotal, q5, q7     sql.NullInt64
			scope, weightsJSON string
		)
		if err := rows.Scan(
			&c.sub.ID, &c.sub.UserID, &c.sub.PlanID, &c.sub.PlanRevision, &c.sub.Status, &sa, &ea, &c.sub.Source, &c.sub.SourceRef, &c.sub.WalletOptIn,
			&c.plan.ID, &c.plan.Revision, &c.plan.Name, &c.plan.PriceMicro, &c.plan.DurationDays,
			&c.plan.QuotaUnit, &qTotal, &q5, &q7,
			&c.plan.StackingMode, &scope, &weightsJSON, &c.plan.OutputTokenWeight,
			&c.plan.Enabled, &c.plan.SortOrder,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		c.sub.StartsAt = parseSQLTime(sa)
		c.sub.ExpiresAt = parseSQLTime(ea)
		c.sub.Status = "active"
		c.plan.QuotaUnit = domain.NormalizeQuotaUnit(c.plan.QuotaUnit)
		c.plan.StackingMode = domain.NormalizeStackingMode(c.plan.StackingMode)
		c.plan.OutputTokenWeight = c.plan.NormalizedOutputTokenWeight()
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
		c.plan.ModelScope = unmarshalStrictStringSlice(scope)
		c.plan.ModelWeights = unmarshalModelWeights(weightsJSON)
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	sortActiveSubCandidates(candidates)

	out := make([]domain.ActiveSubscriptionSummary, 0, len(candidates))
	for _, c := range candidates {
		summary := domain.ActiveSubscriptionSummary{Subscription: c.sub, Plan: c.plan}
		if c.plan.QuotaTotal != nil {
			w, err := s.readWindowUsageWithUnit(ctx, c.sub.ID, c.plan.QuotaUnit, domain.WindowKindTotal, c.sub.StartsAt, c.sub.ExpiresAt, now, *c.plan.QuotaTotal)
			if err != nil {
				return nil, err
			}
			summary.WindowTotal = &w
		}
		if c.plan.Quota5hMicro != nil {
			w, err := s.readWindowUsageWithUnit(ctx, c.sub.ID, c.plan.QuotaUnit, domain.WindowKind5h, c.sub.StartsAt, c.sub.ExpiresAt, now, *c.plan.Quota5hMicro)
			if err != nil {
				return nil, err
			}
			summary.Window5h = &w
		}
		if c.plan.Quota7dMicro != nil {
			w, err := s.readWindowUsageWithUnit(ctx, c.sub.ID, c.plan.QuotaUnit, domain.WindowKind7d, c.sub.StartsAt, c.sub.ExpiresAt, now, *c.plan.Quota7dMicro)
			if err != nil {
				return nil, err
			}
			summary.Window7d = &w
		}
		out = append(out, summary)
	}
	return out, nil
}

// ListScheduledSubscriptions returns upcoming queued subscriptions (starts_at > now).
func (s *Store) ListScheduledSubscriptions(ctx context.Context, userID string, now time.Time) ([]domain.ScheduledEntitlementSummary, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	q := s.rebind(`
		SELECT us.id, us.user_id, us.plan_id, us.plan_revision, us.status, us.starts_at, us.expires_at, us.source, us.source_ref, us.wallet_opt_in,
		       p.id, p.revision, p.name, p.price_micro, p.duration_days,
		       p.quota_unit, p.quota_total, p.quota_5h_micro, p.quota_7d_micro,
		       p.stacking_mode, p.model_scope_json, p.model_weights_json, p.output_token_weight,
		       p.enabled, p.sort_order
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ? AND us.status = 'scheduled' AND us.starts_at > ? AND us.expires_at > ?
		ORDER BY us.starts_at ASC, us.id ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, userID, s.nowParam(now), s.nowParam(now))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ScheduledEntitlementSummary{}
	for rows.Next() {
		var (
			item               domain.ScheduledEntitlementSummary
			sa, ea             any
			qTotal, q5, q7     sql.NullInt64
			scope, weightsJSON string
		)
		if err := rows.Scan(
			&item.Subscription.ID, &item.Subscription.UserID, &item.Subscription.PlanID, &item.Subscription.PlanRevision,
			&item.Subscription.Status, &sa, &ea, &item.Subscription.Source, &item.Subscription.SourceRef, &item.Subscription.WalletOptIn,
			&item.Plan.ID, &item.Plan.Revision, &item.Plan.Name, &item.Plan.PriceMicro, &item.Plan.DurationDays,
			&item.Plan.QuotaUnit, &qTotal, &q5, &q7,
			&item.Plan.StackingMode, &scope, &weightsJSON, &item.Plan.OutputTokenWeight,
			&item.Plan.Enabled, &item.Plan.SortOrder,
		); err != nil {
			return nil, err
		}
		item.Subscription.StartsAt = parseSQLTime(sa)
		item.Subscription.ExpiresAt = parseSQLTime(ea)
		item.Plan.QuotaUnit = domain.NormalizeQuotaUnit(item.Plan.QuotaUnit)
		item.Plan.StackingMode = domain.NormalizeStackingMode(item.Plan.StackingMode)
		item.Plan.OutputTokenWeight = item.Plan.NormalizedOutputTokenWeight()
		if qTotal.Valid {
			v := qTotal.Int64
			item.Plan.QuotaTotal = &v
		}
		if q5.Valid {
			v := q5.Int64
			item.Plan.Quota5hMicro = &v
		}
		if q7.Valid {
			v := q7.Int64
			item.Plan.Quota7dMicro = &v
		}
		item.Plan.ModelScope = unmarshalStrictStringSlice(scope)
		item.Plan.ModelWeights = unmarshalModelWeights(weightsJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetActiveSubscription returns the highest-priority active subscription along with total/5h/7d window usage.
func (s *Store) GetActiveSubscription(ctx context.Context, userID string, now time.Time) (*domain.ActiveSubscriptionSummary, error) {
	items, err := s.ListActiveSubscriptions(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	primary := items[0]
	return &primary, nil
}

func (s *Store) readWindowUsage(ctx context.Context, subID, kind string, startsAt, now time.Time, period time.Duration, limit int64) (domain.WindowUsage, error) {
	return s.readWindowUsageWithUnit(ctx, subID, domain.QuotaUnitMoney, kind, startsAt, startsAt.Add(period), now, limit)
}

func (s *Store) readWindowUsageWithUnit(ctx context.Context, subID, unit, kind string, startsAt, expiresAt, now time.Time, limit int64) (domain.WindowUsage, error) {
	wStart, wEnd := windowBounds(kind, startsAt, expiresAt, now)
	out := domain.WindowUsage{
		UserSubscriptionID: subID,
		QuotaUnit:          domain.NormalizeQuotaUnit(unit),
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

// SetSubscriptionWalletOptIn toggles explicit overage wallet billing consent on a user's active subscription(s).
func (s *Store) SetSubscriptionWalletOptIn(ctx context.Context, userID string, optIn bool) (domain.UserSubscription, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE user_subscriptions SET wallet_opt_in = ?
		WHERE user_id = ? AND status IN ('active','scheduled') AND starts_at <= ? AND expires_at > ?
	`), optIn, userID, s.nowParam(now), s.nowParam(now))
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
