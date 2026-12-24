package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func normalizePage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func scanUsageWithCost(sc rowScanner) (domain.AdminUsageItem, error) {
	var (
		item                 domain.AdminUsageItem
		r                    = &item.UsageRecord
		proto, fields, lines string
		created              any
		settled              int64
	)
	err := sc.Scan(
		&r.RequestID, &r.UserID, &r.APIKeyID, &r.ModelID, &r.ProviderID, &r.RouteID, &r.UpstreamModel,
		&proto, &r.Endpoint, &r.IsStream, &r.InputTokens, &r.OutputTokens, &r.CachedInputTokens,
		&r.CacheWriteTokens, &r.ReasoningTokens, &r.ChargeMicro, &r.TTFTMs, &r.DurationMs,
		&r.StatusCode, &r.ErrorCode, &created, &r.FundingSource,
		&r.WalletDebitMicro, &r.DebtMicro, &r.AllowanceMicro, &fields, &lines, &r.LedgerGeneration, &r.AccountingCurrency, &r.SessionSource, &settled,
	)
	if err != nil {
		return domain.AdminUsageItem{}, err
	}
	if err := json.Unmarshal([]byte(fields), &r.EstimatedFields); err != nil {
		return domain.AdminUsageItem{}, fmt.Errorf("read usage field provenance: %w", err)
	}
	if lines != "" {
		if !json.Valid([]byte(lines)) {
			return domain.AdminUsageItem{}, fmt.Errorf("invalid stored usage line items")
		}
		r.LineItems = json.RawMessage(lines)
	}
	r.ChargeExact = fmt.Sprint(r.ChargeMicro)
	r.Protocol = domain.ProtocolType(proto)
	r.CreatedAt = parseSQLTime(created)
	item.SessionSource = r.SessionSource
	item.SettledCostMicro = settled
	item.ProfitMicro = r.ChargeMicro - settled
	return item, nil
}

const adminUsageSelect = `
	SELECT u.request_id, u.user_id, u.api_key_id, u.model_id, u.provider_id, u.route_id, u.upstream_model,
	       u.protocol, u.endpoint, u.is_stream, u.input_tokens, u.output_tokens, u.cached_input_tokens,
	       u.cache_write_tokens, u.reasoning_tokens, u.charge_micro, u.ttft_ms, u.duration_ms,
	       u.status_code, u.error_code, u.created_at, u.funding_source,
	       COALESCE(u.wallet_debit_micro, u.charge_micro), COALESCE(u.debt_micro, 0), COALESCE(u.allowance_micro, 0),
	       COALESCE(u.estimated_fields_json, '[]'), COALESCE(u.line_items_json, ''), u.ledger_generation, COALESCE((SELECT currency FROM ledger_currency_epochs WHERE generation=u.ledger_generation),''), u.session_source,
	       COALESCE((SELECT SUM(CASE WHEN sa.status = 'settled' THEN sa.cost_micro ELSE 0 END)
	                 FROM supplier_attempts sa WHERE sa.request_id = u.request_id), 0)
	FROM usage_records u`

// Group before pagination. All totals and per-source ratios reflect the same rows.
func (s *Store) summarizeAdminUsage(ctx context.Context, where string, args []any) (domain.UsageSummary, error) {
	summary := domain.UsageSummary{BySessionSource: []domain.SessionUsageSummary{}}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT u.session_source, COUNT(*),
		       SUM(CASE WHEN u.status_code >= 400 OR u.error_code <> '' THEN 1 ELSE 0 END),
		       SUM(u.input_tokens), SUM(u.cached_input_tokens), SUM(u.cache_write_tokens),
		       SUM(u.output_tokens), SUM(CASE WHEN u.ledger_generation=(SELECT generation FROM ledger_maintenance WHERE id=1) THEN u.charge_micro ELSE 0 END), SUM(u.duration_ms)
		FROM usage_records u`+where+` GROUP BY u.session_source ORDER BY u.session_source`), args...)
	if err != nil {
		return summary, err
	}
	defer rows.Close()
	var durationSum int64
	for rows.Next() {
		var g domain.SessionUsageSummary
		var failures, write, output, charge, duration int64
		if err := rows.Scan(&g.SessionSource, &g.Requests, &failures, &g.InputTokens, &g.CachedInputTokens, &write, &output, &charge, &duration); err != nil {
			return summary, err
		}
		g.CacheHitBPS = analyticsBPSTotal(g.CachedInputTokens, g.InputTokens, g.CachedInputTokens, write)
		summary.BySessionSource = append(summary.BySessionSource, g)
		summary.Requests += g.Requests
		summary.Errors += failures
		summary.InputTokens += g.InputTokens
		summary.OutputTokens += output
		summary.ChargeMicro += charge
		durationSum += duration
	}
	if summary.Requests > 0 {
		summary.AvgDurationMs = durationSum / summary.Requests
	}
	return summary, rows.Err()
}

func (s *Store) ListAdminUsage(ctx context.Context, f domain.UsageFilter) ([]domain.AdminUsageItem, domain.UsageSummary, int64, error) {
	limit, offset := normalizePage(f.Limit, f.Offset)
	conds := make([]string, 0, 6)
	args := make([]any, 0, 6)
	if !f.Since.IsZero() {
		cond, cargs := s.usageTimeCond("u.created_at", f.Since, false)
		conds = append(conds, cond)
		args = append(args, cargs...)
	}
	if !f.Until.IsZero() {
		cond, cargs := s.usageTimeCond("u.created_at", f.Until, true)
		conds = append(conds, cond)
		args = append(args, cargs...)
	}
	if v := strings.TrimSpace(f.UserID); v != "" {
		conds = append(conds, "u.user_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.ModelID); v != "" {
		conds = append(conds, "u.model_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.ProviderID); v != "" {
		conds = append(conds, "u.provider_id = ?")
		args = append(args, v)
	}
	switch strings.ToLower(strings.TrimSpace(f.Status)) {
	case "":
	case "ok":
		conds = append(conds, "(u.status_code < 400 AND u.error_code = '')")
	case "error":
		conds = append(conds, "(u.status_code >= 400 OR u.error_code <> '')")
	default:
		return nil, domain.UsageSummary{}, 0, fmt.Errorf("%w: usage status must be ok or error", domain.ErrInvalidConfig)
	}
	if v := strings.TrimSpace(f.ErrorCode); v != "" {
		conds = append(conds, "u.error_code = ?")
		args = append(args, v)
	}
	if f.SessionSource != nil {
		if !domain.ValidSessionSource(*f.SessionSource) {
			return nil, domain.UsageSummary{}, 0, fmt.Errorf("%w: invalid session source", domain.ErrInvalidConfig)
		}
		conds = append(conds, "u.session_source = ?")
		args = append(args, *f.SessionSource)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	summary, err := s.summarizeAdminUsage(ctx, where, args)
	if err != nil {
		return nil, domain.UsageSummary{}, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(adminUsageSelect+where+` ORDER BY u.created_at DESC, u.request_id DESC LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, domain.UsageSummary{}, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []domain.AdminUsageItem{}
	for rows.Next() {
		item, err := scanUsageWithCost(rows)
		if err != nil {
			return nil, domain.UsageSummary{}, 0, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.UsageSummary{}, 0, err
	}
	return items, summary, summary.Requests, nil
}

func (s *Store) GetUsageByRequestID(ctx context.Context, requestID string) (domain.UsageRecord, []domain.AdminSupplierAttemptView, error) {
	requestID = strings.TrimSpace(requestID)
	item, err := scanUsageWithCost(s.db.QueryRowContext(ctx,
		s.rebind(adminUsageSelect+` WHERE u.request_id = ?`), requestID))
	if err == sql.ErrNoRows {
		return domain.UsageRecord{}, nil, domain.ErrNotFound
	}
	if err != nil {
		return domain.UsageRecord{}, nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT sa.attempt, sa.route_id, sa.provider_id, COALESCE(p.name, ''),
		       sa.cost_revision, COALESCE(sa.currency, ''), COALESCE(sa.original_micro, 0),
		       COALESCE(sa.cost_micro, 0), sa.status, sa.created_at
		FROM supplier_attempts sa
		LEFT JOIN providers p ON p.id = sa.provider_id
		WHERE sa.request_id = ?
		ORDER BY sa.attempt ASC
	`), requestID)
	if err != nil {
		return domain.UsageRecord{}, nil, err
	}
	defer func() { _ = rows.Close() }()
	attempts := []domain.AdminSupplierAttemptView{}
	for rows.Next() {
		var (
			a        domain.AdminSupplierAttemptView
			currency string
			created  any
		)
		if err := rows.Scan(&a.Attempt, &a.RouteID, &a.ProviderID, &a.ProviderName, &a.CostRevision,
			&currency, &a.OriginalMicro, &a.CostMicro, &a.Status, &created); err != nil {
			return domain.UsageRecord{}, nil, err
		}
		a.Currency = domain.Currency(currency)
		a.CreatedAt = parseSQLTime(created)
		attempts = append(attempts, a)
	}
	if err := rows.Err(); err != nil {
		return domain.UsageRecord{}, nil, err
	}
	return item.UsageRecord, attempts, nil
}

func (s *Store) ListUserLedgerEntries(ctx context.Context, userID string, limit int) ([]domain.LedgerEntryView, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, event_type, delta_micro, balance_after_micro, note, created_at,COALESCE((SELECT currency FROM ledger_currency_epochs WHERE generation=ledger_entries.ledger_generation),'')
		FROM ledger_entries WHERE user_id = ?
		ORDER BY created_at DESC, id DESC LIMIT ?
	`), strings.TrimSpace(userID), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.LedgerEntryView{}
	for rows.Next() {
		var e domain.LedgerEntryView
		var created any
		if err := rows.Scan(&e.ID, &e.EntryType, &e.AmountMicro, &e.BalanceAfterMicro, &e.Note, &created, &e.Currency); err != nil {
			return nil, err
		}
		e.AmountExact = fmt.Sprint(e.AmountMicro)
		e.BalanceExact = fmt.Sprint(e.BalanceAfterMicro)
		e.CreatedAt = parseSQLTime(created)
		out = append(out, e)
	}
	return out, rows.Err()
}

func likeContains(raw string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(strings.TrimSpace(raw)))
	return "%" + escaped + "%"
}

func (s *Store) ListAuditLogsFiltered(ctx context.Context, f domain.AuditLogFilter) ([]domain.AuditEntry, int64, error) {
	if f.Limit < 1 || f.Limit > 200 {
		return nil, 0, fmt.Errorf("%w: limit must be between 1 and 200", domain.ErrInvalidConfig)
	}
	if f.Offset < 0 {
		return nil, 0, fmt.Errorf("%w: offset cannot be negative", domain.ErrInvalidConfig)
	}
	conds := make([]string, 0, 2)
	args := make([]any, 0, 4)
	if v := strings.TrimSpace(f.Action); v != "" {
		conds = append(conds, `LOWER(action) LIKE ? ESCAPE '\'`)
		args = append(args, likeContains(v))
	}
	if v := strings.TrimSpace(f.ActorUserID); v != "" {
		conds = append(conds, "actor_user_id = ?")
		args = append(args, v)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int64
	if err := s.db.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM admin_audit_logs`+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, actor_user_id, action, target, detail_json, ip, created_at
		FROM admin_audit_logs`+where+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.AuditEntry{}
	for rows.Next() {
		var e domain.AuditEntry
		var created any
		var detail string
		if err := rows.Scan(&e.ID, &e.ActorID, &e.Action, &e.Target, &detail, &e.IP, &created); err != nil {
			return nil, 0, err
		}
		e.CreatedAt = parseSQLTime(created)
		e.Detail = json.RawMessage(detail)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

func marginBPS(revenue, cost int64) int64 {
	if revenue <= 0 {
		return 0
	}
	v := new(big.Int).Mul(big.NewInt(revenue-cost), big.NewInt(10_000))
	v.Quo(v, big.NewInt(revenue))
	return v.Int64()
}

func (s *Store) dashboardWindow(ctx context.Context, since time.Time) (domain.DashboardWindow, error) {
	sinceParam := s.nowParam(since.UTC())
	var w domain.DashboardWindow
	epoch, err := s.LedgerCurrency(ctx)
	if err != nil {
		return w, err
	}
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN status_code >= 400 OR error_code <> '' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN funding_source = 'subscription' THEN 0
		                         ELSE COALESCE(wallet_debit_micro, charge_micro) + COALESCE(debt_micro, 0) END), 0)
		FROM usage_records WHERE created_at >= ? AND ledger_generation = ?
	`), sinceParam, epoch.Generation).Scan(&w.Requests, &w.Errors, &w.RevenueMicro); err != nil {
		return domain.DashboardWindow{}, err
	}
	var planRevenue int64
	cfg, err := s.CommerceSettings(ctx)
	if err != nil {
		return domain.DashboardWindow{}, err
	}
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		WITH paid AS (
			SELECT COALESCE(f.amount_micro, o.amount_micro) AS amount, COALESCE(f.currency, o.currency) AS currency
			FROM payment_orders o LEFT JOIN payment_settlement_facts f ON f.order_id = o.id
			WHERE o.kind = 'plan' AND o.status = 'paid' AND COALESCE(o.paid_at, o.created_at) >= ?
		)
		SELECT COALESCE(SUM(amount),0) FROM paid
		WHERE currency = COALESCE(NULLIF(?, ''),
			(SELECT CASE WHEN COUNT(DISTINCT currency) = 1 THEN MIN(currency) END FROM paid))
	`), sinceParam, cfg.BaseCurrency).Scan(&planRevenue); err != nil {
		return domain.DashboardWindow{}, err
	}
	w.RevenueMicro += planRevenue
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COALESCE(SUM(cost_micro), 0) FROM supplier_attempts
		WHERE status = 'settled' AND created_at >= ? AND ledger_generation = ?
	`), sinceParam, epoch.Generation).Scan(&w.SettledCostMicro); err != nil {
		return domain.DashboardWindow{}, err
	}
	w.CostMicro = w.SettledCostMicro
	charges, err := s.MonthlyCharges(ctx, since, time.Now().UTC())
	if err != nil {
		return w, err
	}
	for _, charge := range charges {
		if charge.Currency == epoch.Currency {
			w.CostMicro += charge.AmountMicro
		}
	}
	w.ProfitMicro = w.RevenueMicro - w.CostMicro
	w.MarginBPS = marginBPS(w.RevenueMicro, w.CostMicro)
	return w, nil
}

func (s *Store) DashboardStats(ctx context.Context, since24h, since7d time.Time) (domain.DashboardStats, error) {
	var stats domain.DashboardStats
	var err error
	if stats.Last24h, err = s.dashboardWindow(ctx, since24h); err != nil {
		return domain.DashboardStats{}, err
	}
	if stats.Last7d, err = s.dashboardWindow(ctx, since7d); err != nil {
		return domain.DashboardStats{}, err
	}
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*) FROM usage_records WHERE error_code = 'margin_guard_blocked' AND created_at >= ?
	`), s.nowParam(since24h.UTC())).Scan(&stats.MarginGuardBlocks24h); err != nil {
		return domain.DashboardStats{}, err
	}
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM async_tasks WHERE status IN ('queued', 'submitting', 'in_progress')
	`).Scan(&stats.ActiveAsyncTasks); err != nil {
		return domain.DashboardStats{}, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE status = 'active'`).Scan(&stats.ActiveUsersCount); err != nil {
		return domain.DashboardStats{}, err
	}
	now := s.nowParam(time.Now().UTC())
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*) FROM user_subscriptions WHERE status IN ('active','scheduled') AND starts_at <= ? AND expires_at > ?
	`), now, now).Scan(&stats.ActiveSubscriptionsCount); err != nil {
		return domain.DashboardStats{}, err
	}
	return stats, nil
}
