package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) getSubscriptionTx(ctx context.Context, tx *sql.Tx, id string) (domain.UserSubscription, error) {
	q := s.rebind(`
		SELECT id, user_id, plan_id, plan_revision, status, starts_at, expires_at, source, source_ref, wallet_opt_in
		FROM user_subscriptions WHERE id = ?
	`)
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE`
	}
	var (
		sub    domain.UserSubscription
		sa, ea any
	)
	err := tx.QueryRowContext(ctx, q, strings.TrimSpace(id)).Scan(
		&sub.ID, &sub.UserID, &sub.PlanID, &sub.PlanRevision, &sub.Status,
		&sa, &ea, &sub.Source, &sub.SourceRef, &sub.WalletOptIn,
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

func (s *Store) ListAdminSubscriptions(ctx context.Context, f domain.AdminSubscriptionFilter) ([]domain.AdminSubscriptionRow, int64, error) {
	limit, offset := normalizePage(f.Limit, f.Offset)
	conds := make([]string, 0, 3)
	args := make([]any, 0, 5)
	if v := strings.TrimSpace(f.UserID); v != "" {
		conds = append(conds, "us.user_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Status); v != "" {
		conds = append(conds, "us.status = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.PlanID); v != "" {
		conds = append(conds, "us.plan_id = ?")
		args = append(args, v)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM user_subscriptions us`+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT us.id, us.user_id, COALESCE(u.email, ''), us.plan_id, us.plan_revision,
		       COALESCE(p.name, ''), COALESCE(p.quota_unit, 'money'), COALESCE(p.stacking_mode, 'queue'),
		       us.status, us.starts_at, us.expires_at, us.source, us.source_ref, us.wallet_opt_in,
		       p.quota_total, p.quota_5h_micro, p.quota_7d_micro,
		       COALESCE(p.model_weights_json, '{}'), COALESCE(p.output_token_weight, 1)
		FROM user_subscriptions us
		LEFT JOIN users u ON u.id = us.user_id
		LEFT JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision`+
		where+` ORDER BY us.starts_at DESC, us.id DESC LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	type quotaSet struct {
		qTotal, q5, q7 sql.NullInt64
	}
	out := []domain.AdminSubscriptionRow{}
	quotas := make([]quotaSet, 0)
	for rows.Next() {
		var (
			row            domain.AdminSubscriptionRow
			sa, ea         any
			qTotal, q5, q7 sql.NullInt64
			weightsJSON    string
		)
		if err := rows.Scan(&row.ID, &row.UserID, &row.UserEmail, &row.PlanID, &row.PlanRevision,
			&row.PlanName, &row.QuotaUnit, &row.StackingMode, &row.Status, &sa, &ea, &row.Source, &row.SourceRef, &row.WalletOptIn,
			&qTotal, &q5, &q7, &weightsJSON, &row.OutputTokenWeight); err != nil {
			return nil, 0, err
		}
		row.QuotaUnit = domain.NormalizeQuotaUnit(row.QuotaUnit)
		row.StackingMode = domain.NormalizeStackingMode(row.StackingMode)
		row.ModelWeights = unmarshalModelWeights(weightsJSON)
		row.StartsAt = parseSQLTime(sa)
		row.ExpiresAt = parseSQLTime(ea)
		row.CreatedAt = row.StartsAt
		out = append(out, row)
		quotas = append(quotas, quotaSet{qTotal: qTotal, q5: q5, q7: q7})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	_ = rows.Close()

	now := time.Now().UTC()
	for i := range out {
		if out[i].Status != "active" {
			continue
		}
		if quotas[i].qTotal.Valid {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKindTotal, out[i].StartsAt, out[i].ExpiresAt, now, quotas[i].qTotal.Int64)
			if err != nil {
				return nil, 0, err
			}
			out[i].WindowTotal = &w
		}
		if quotas[i].q5.Valid {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKind5h, out[i].StartsAt, out[i].ExpiresAt, now, quotas[i].q5.Int64)
			if err != nil {
				return nil, 0, err
			}
			out[i].Window5h = &w
		}
		if quotas[i].q7.Valid {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKind7d, out[i].StartsAt, out[i].ExpiresAt, now, quotas[i].q7.Int64)
			if err != nil {
				return nil, 0, err
			}
			out[i].Window7d = &w
		}
	}
	return out, total, nil
}

func (s *Store) ExtendUserSubscription(ctx context.Context, actor domain.Actor, subID string, extendDays int) (domain.UserSubscription, error) {
	if extendDays < 1 || extendDays > 3650 {
		return domain.UserSubscription{}, fmt.Errorf("%w: extend_days must be between 1 and 3650", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	defer func() { _ = tx.Rollback() }()
	sub, err := s.getSubscriptionTx(ctx, tx, subID)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if sub.Status == "cancelled" {
		return domain.UserSubscription{}, fmt.Errorf("%w: cannot extend a cancelled subscription", domain.ErrConflict)
	}
	prev := sub.ExpiresAt
	sub.ExpiresAt = prev.Add(time.Duration(extendDays) * 24 * time.Hour)
	if sub.ExpiresAt.Year() > 9999 {
		return domain.UserSubscription{}, fmt.Errorf("%w: invalid subscription expiry", domain.ErrInvalidConfig)
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET expires_at = ? WHERE id = ?`),
		s.nowParam(sub.ExpiresAt), sub.ID); err != nil {
		return domain.UserSubscription{}, err
	}
	if err := s.audit(ctx, tx, actor, "subscription.extend", sub.ID, map[string]any{
		"extend_days":         extendDays,
		"previous_expires_at": prev,
		"expires_at":          sub.ExpiresAt,
	}); err != nil {
		return domain.UserSubscription{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserSubscription{}, err
	}
	return sub, nil
}

func (s *Store) RevokeUserSubscription(ctx context.Context, actor domain.Actor, subID, reason string) (domain.UserSubscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	defer func() { _ = tx.Rollback() }()
	sub, err := s.getSubscriptionTx(ctx, tx, subID)
	if err != nil {
		return domain.UserSubscription{}, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE user_subscriptions SET status = 'cancelled' WHERE id = ?`), sub.ID); err != nil {
		return domain.UserSubscription{}, err
	}
	if err := s.audit(ctx, tx, actor, "subscription.revoke", sub.ID, map[string]any{
		"reason": strings.TrimSpace(reason),
	}); err != nil {
		return domain.UserSubscription{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserSubscription{}, err
	}
	sub.Status = "cancelled"
	return sub, nil
}

// ResetSubscriptionQuota zeroes used_micro only on the active anchored 5h/7d windows.
// In-flight held_micro is intentionally untouched so concurrent holds settle cleanly.
func (s *Store) ResetSubscriptionQuota(ctx context.Context, actor domain.Actor, subID string, now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	sub, err := s.getSubscriptionTx(ctx, tx, subID)
	if err != nil {
		return 0, err
	}
	wTotalStart := sub.StartsAt.UTC()
	w5Start, _ := domain.AnchorWindow(sub.StartsAt, now, domain.Window5hDuration)
	w7Start, _ := domain.AnchorWindow(sub.StartsAt, now, domain.Window7dDuration)
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE subscription_window_usage
		SET used_micro = 0
		WHERE user_subscription_id = ?
		  AND ((window_kind = 'total' AND window_start = ?)
		    OR (window_kind = '5h' AND window_start = ?)
		    OR (window_kind = '7d' AND window_start = ?))
	`), sub.ID, s.nowParam(wTotalStart), s.nowParam(w5Start), s.nowParam(w7Start))
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := s.audit(ctx, tx, actor, "subscription.reset_quota", sub.ID, map[string]any{
		"rows_affected": affected,
		"window_total":  wTotalStart,
		"window_5h":     w5Start,
		"window_7d":     w7Start,
	}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return affected, nil
}

func (s *Store) ListAdminOrders(ctx context.Context, f domain.AdminOrderFilter) ([]domain.AdminOrderRow, int64, error) {
	limit, offset := normalizePage(f.Limit, f.Offset)
	conds := make([]string, 0, 3)
	args := make([]any, 0, 5)
	if v := strings.TrimSpace(f.UserID); v != "" {
		conds = append(conds, "o.user_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Status); v != "" {
		conds = append(conds, "o.status = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Kind); v != "" {
		conds = append(conds, "o.kind = ?")
		args = append(args, v)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM payment_orders o`+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT o.id, o.user_id, COALESCE(u.email, ''), o.kind, o.plan_id, o.plan_revision,
		       o.currency, o.amount_micro, o.status, COALESCE(o.provider_ref, ''),
		       COALESCE(o.checkout_url, ''), o.created_at, o.paid_at
		FROM payment_orders o
		LEFT JOIN users u ON u.id = o.user_id`+
		where+` ORDER BY o.created_at DESC, o.id DESC LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.AdminOrderRow{}
	for rows.Next() {
		var (
			row           domain.AdminOrderRow
			planID        sql.NullString
			planRev       sql.NullInt64
			currency      string
			created, paid any
		)
		if err := rows.Scan(&row.ID, &row.UserID, &row.UserEmail, &row.Kind, &planID, &planRev,
			&currency, &row.AmountMicro, &row.Status, &row.PaymuxOrderID, &row.CheckoutURL,
			&created, &paid); err != nil {
			return nil, 0, err
		}
		if planID.Valid {
			v := planID.String
			row.PlanID = &v
		}
		if planRev.Valid {
			v := planRev.Int64
			row.PlanRevision = &v
		}
		row.Currency = domain.Currency(currency)
		row.CreatedAt = parseSQLTime(created)
		row.PaidAt = parseNullableSQLTime(paid)
		out = append(out, row)
	}
	return out, total, rows.Err()
}
