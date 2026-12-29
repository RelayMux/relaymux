package store

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func nearestLedgerMicro(amount, rate int64) (int64, error) {
	value, rem, err := convertLedgerMicro(amount, rate, false)
	if err != nil {
		return 0, err
	}
	if 2*rem > rate {
		value++
	}
	if amount > 0 && value == 0 {
		return 0, domain.ErrInvalidConfig
	}
	return value, nil
}

func (s *Store) convertPlans(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, now time.Time) (map[planVersion]int64, error) {
	query := `SELECT ` + planSelectColumns + ` FROM subscription_plans ORDER BY id,revision`
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	var plans []domain.SubscriptionPlan
	latest := map[string]int64{}
	for rows.Next() {
		plan, err := scanPlan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		plans = append(plans, plan)
		latest[plan.ID] = plan.Revision
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mapped := map[planVersion]int64{}
	for _, p := range plans {
		if latest[p.ID] == math.MaxInt64 {
			return nil, domain.ErrInvalidConfig
		}
		rev := latest[p.ID] + 1
		latest[p.ID] = rev
		price, err := nearestLedgerMicro(p.PriceMicro, epoch.RatePPM)
		if err != nil {
			return nil, err
		}
		// Only money-denominated quota caps convert across FX; physical tokens and requests remain invariant.
		if p.NormalizedQuotaUnit() == domain.QuotaUnitMoney {
			for _, limit := range []*int64{p.QuotaTotal, p.Quota5hMicro, p.Quota7dMicro} {
				if limit == nil {
					continue
				}
				*limit, _, err = convertLedgerMicro(*limit, epoch.RatePPM, true)
				if err != nil {
					return nil, err
				}
			}
		}
		stmt := `INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,quota_unit,quota_total,quota_5h_micro,quota_7d_micro,stacking_mode,model_scope_json,model_weights_json,output_token_weight,enabled,sort_order)
 SELECT id,?,name,?,duration_days,quota_unit,?,?,?,stacking_mode,model_scope_json,model_weights_json,output_token_weight,enabled,sort_order FROM subscription_plans WHERE id=? AND revision=?`
		if _, err := tx.ExecContext(ctx, s.rebind(stmt), rev, price, p.QuotaTotal, p.Quota5hMicro, p.Quota7dMicro, p.ID, p.Revision); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_plan_versions(batch_id,plan_id,old_revision,new_revision) VALUES(?,?,?,?)"), epoch.BatchID, p.ID, p.Revision, rev); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, s.rebind("UPDATE user_subscriptions SET plan_revision=? WHERE plan_id=? AND plan_revision=? AND status IN ('active','scheduled') AND expires_at>?"), rev, p.ID, p.Revision, s.nowParam(now)); err != nil {
			return nil, err
		}
		mapped[planVersion{p.ID, p.Revision}] = rev
	}
	return mapped, nil
}

func (s *Store) convertAllowances(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, now time.Time) error {
	for _, kind := range []string{"key", "window"} {
		query := "SELECT id,budget_micro,spent_micro,NULL,'',NULL FROM api_keys ORDER BY id"
		if kind == "window" {
			query = `SELECT w.id,
 CASE WHEN w.window_kind='total' THEN p.quota_total WHEN w.window_kind='5h' THEN p.quota_5h_micro ELSE p.quota_7d_micro END,
 w.used_micro,w.window_start,w.window_kind,u.expires_at
 FROM subscription_window_usage w JOIN user_subscriptions u ON u.id=w.user_subscription_id
 JOIN subscription_plans p ON p.id=u.plan_id AND p.revision=u.plan_revision
 WHERE u.status IN ('active','scheduled') AND u.expires_at>? AND p.quota_unit='money' ORDER BY w.id`
		}
		var args []any
		if kind == "window" {
			args = append(args, s.nowParam(now))
		}
		rows, err := tx.QueryContext(ctx, s.rebind(query), args...)
		if err != nil {
			return err
		}
		type item struct {
			id    string
			limit *int64
			used  int64
		}
		var pending []item
		for rows.Next() {
			var v item
			var start, expires any
			var window string
			if err := rows.Scan(&v.id, &v.limit, &v.used, &start, &window, &expires); err != nil {
				rows.Close()
				return err
			}
			if kind == "window" {
				switch window {
				case domain.WindowKindTotal:
					if !parseSQLTime(expires).After(now) {
						continue
					}
				case domain.WindowKind5h:
					if !parseSQLTime(start).Add(domain.Window5hDuration).After(now) {
						continue
					}
				case domain.WindowKind7d:
					if !parseSQLTime(start).Add(domain.Window7dDuration).After(now) {
						continue
					}
				default:
					rows.Close()
					return domain.ErrInvalidConfig
				}
				if v.limit == nil {
					rows.Close()
					return domain.ErrInvalidConfig
				}
			}
			pending = append(pending, v)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, v := range pending {
			target, err := convertLedgerAllowance(v.limit, v.used, epoch.RatePPM, kind == "window")
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_allowance_versions(batch_id,kind,subject_id,old_limit,old_used,new_limit,new_used) VALUES(?,?,?,?,?,?,?)"), epoch.BatchID, kind, v.id, v.limit, v.used, target.Limit, target.Used); err != nil {
				return err
			}
			if kind == "key" {
				_, err = tx.ExecContext(ctx, s.rebind("UPDATE api_keys SET budget_micro=?,spent_micro=?,updated_at=? WHERE id=?"), target.Limit, target.Used, s.nowParam(now), v.id)
			} else {
				_, err = tx.ExecContext(ctx, s.rebind("UPDATE subscription_window_usage SET used_micro=? WHERE id=?"), target.Used, v.id)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}
