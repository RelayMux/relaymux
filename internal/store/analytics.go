package store

import (
	"context"
	"time"
)

// AnalyticsUsageRow captures settled usage facts for margin & settlement aggregation.
type AnalyticsUsageRow struct {
	ProviderID       string
	FundingSource    string
	ChargeMicro      int64
	WalletDebitMicro int64
	DebtMicro        int64
	ErrorCode        string
	CreatedAt        time.Time
}

// AnalyticsAttemptRow captures supplier attempt settlement facts.
type AnalyticsAttemptRow struct {
	ProviderID string
	RouteID    string
	CostMicro  int64
	Status     string
	CreatedAt  time.Time
}

// AnalyticsPlanOrderRow captures paid subscription plan order revenue.
type AnalyticsPlanOrderRow struct {
	AmountMicro int64
	PaidAt      time.Time
}

// ListAnalyticsUsage returns usage records since the cutoff timestamp.
func (s *Store) ListAnalyticsUsage(ctx context.Context, since time.Time) ([]AnalyticsUsageRow, error) {
	cond, args := s.usageTimeCond("created_at", since, false)
	q := s.rebind(`
		SELECT provider_id, funding_source, charge_micro,
		       COALESCE(wallet_debit_micro, charge_micro), COALESCE(debt_micro, 0),
		       error_code, created_at
		FROM usage_records
		WHERE ` + cond + `
		ORDER BY created_at ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AnalyticsUsageRow{}
	for rows.Next() {
		var r AnalyticsUsageRow
		var ca any
		if err := rows.Scan(&r.ProviderID, &r.FundingSource, &r.ChargeMicro, &r.WalletDebitMicro, &r.DebtMicro, &r.ErrorCode, &ca); err != nil {
			return nil, err
		}
		r.CreatedAt = parseSQLTime(ca)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListAnalyticsAttempts returns supplier attempts since the cutoff timestamp.
func (s *Store) ListAnalyticsAttempts(ctx context.Context, since time.Time) ([]AnalyticsAttemptRow, error) {
	q := s.rebind(`
		SELECT provider_id, route_id, COALESCE(cost_micro, 0), status, created_at
		FROM supplier_attempts
		WHERE created_at >= ?
		ORDER BY created_at ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(since.UTC()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AnalyticsAttemptRow{}
	for rows.Next() {
		var r AnalyticsAttemptRow
		var ca any
		if err := rows.Scan(&r.ProviderID, &r.RouteID, &r.CostMicro, &r.Status, &ca); err != nil {
			return nil, err
		}
		r.CreatedAt = parseSQLTime(ca)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListPaidPlanOrders returns paid subscription plan orders since the cutoff timestamp.
func (s *Store) ListPaidPlanOrders(ctx context.Context, since time.Time) ([]AnalyticsPlanOrderRow, error) {
	q := s.rebind(`
		SELECT amount_micro, COALESCE(paid_at, created_at)
		FROM payment_orders
		WHERE kind = 'plan' AND status = 'paid' AND COALESCE(paid_at, created_at) >= ?
		ORDER BY COALESCE(paid_at, created_at) ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(since.UTC()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AnalyticsPlanOrderRow{}
	for rows.Next() {
		var r AnalyticsPlanOrderRow
		var pa any
		if err := rows.Scan(&r.AmountMicro, &pa); err != nil {
			return nil, err
		}
		r.PaidAt = parseSQLTime(pa)
		out = append(out, r)
	}
	return out, rows.Err()
}
