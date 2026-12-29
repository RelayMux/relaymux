package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const portalUsageSelect = `
	SELECT u.request_id, u.user_id, u.api_key_id, u.model_id, u.provider_id, u.route_id, u.upstream_model,
	       u.protocol, u.endpoint, u.is_stream, u.input_tokens, u.output_tokens, u.cached_input_tokens,
	       u.cache_write_tokens, u.reasoning_tokens, u.charge_micro, u.ttft_ms, u.duration_ms,
	       u.status_code, u.error_code, u.created_at, u.funding_source,
	       COALESCE(u.wallet_debit_micro, u.charge_micro), COALESCE(u.debt_micro, 0), COALESCE(u.allowance_micro, 0),
	       COALESCE(u.estimated_fields_json, '[]'), COALESCE(u.line_items_json, ''), u.ledger_generation, COALESCE((SELECT currency FROM ledger_currency_epochs WHERE generation=u.ledger_generation),'')
	FROM usage_records u`

func scanPortalUsage(sc rowScanner) (domain.UsageRecord, error) {
	var (
		r                    domain.UsageRecord
		proto, fields, lines string
		created              any
	)
	err := sc.Scan(
		&r.RequestID, &r.UserID, &r.APIKeyID, &r.ModelID, &r.ProviderID, &r.RouteID, &r.UpstreamModel,
		&proto, &r.Endpoint, &r.IsStream, &r.InputTokens, &r.OutputTokens, &r.CachedInputTokens,
		&r.CacheWriteTokens, &r.ReasoningTokens, &r.ChargeMicro, &r.TTFTMs, &r.DurationMs,
		&r.StatusCode, &r.ErrorCode, &created, &r.FundingSource,
		&r.WalletDebitMicro, &r.DebtMicro, &r.AllowanceMicro, &fields, &lines, &r.LedgerGeneration, &r.AccountingCurrency,
	)
	if err != nil {
		return domain.UsageRecord{}, err
	}
	if err := json.Unmarshal([]byte(fields), &r.EstimatedFields); err != nil {
		return domain.UsageRecord{}, fmt.Errorf("read usage field provenance: %w", err)
	}
	if lines != "" {
		if !json.Valid([]byte(lines)) {
			return domain.UsageRecord{}, fmt.Errorf("invalid stored usage line items")
		}
		r.LineItems = json.RawMessage(lines)
	}
	r.ChargeExact = fmt.Sprint(r.ChargeMicro)
	r.Protocol = domain.ProtocolType(proto)
	r.CreatedAt = parseSQLTime(created)
	return r, nil
}

// ListPortalUsage returns owner-scoped usage rows, aggregate summary, and filtered total.
func (s *Store) ListPortalUsage(ctx context.Context, userID string, f domain.PortalUsageFilter) ([]domain.UsageRecord, domain.PortalUsageSummary, int64, error) {
	limit, offset := normalizePage(f.Limit, f.Offset)
	conds := []string{"u.user_id = ?"}
	args := []any{strings.TrimSpace(userID)}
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
	if v := strings.TrimSpace(f.ModelID); v != "" {
		conds = append(conds, "u.model_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.APIKeyID); v != "" {
		conds = append(conds, "u.api_key_id = ?")
		args = append(args, v)
	}
	switch strings.ToLower(strings.TrimSpace(f.Status)) {
	case "":
	case "ok":
		conds = append(conds, "(u.status_code < 400 AND u.error_code = '')")
	case "error":
		conds = append(conds, "(u.status_code >= 400 OR u.error_code <> '')")
	default:
		return nil, domain.PortalUsageSummary{}, 0, fmt.Errorf("%w: usage status must be ok or error", domain.ErrInvalidConfig)
	}
	where := " WHERE " + strings.Join(conds, " AND ")

	var summary domain.PortalUsageSummary
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*),
		       COALESCE(SUM(CASE WHEN u.status_code >= 400 OR u.error_code <> '' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.output_tokens), 0),
		       COALESCE(SUM(CASE WHEN u.ledger_generation=(SELECT generation FROM ledger_maintenance WHERE id=1) THEN u.charge_micro ELSE 0 END), 0)
		FROM usage_records u`+where), args...).Scan(
		&summary.Requests, &summary.Errors, &summary.InputTokens, &summary.OutputTokens, &summary.ChargeMicro,
	); err != nil {
		return nil, domain.PortalUsageSummary{}, 0, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(
		portalUsageSelect+where+` ORDER BY u.created_at DESC, u.request_id DESC LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, domain.PortalUsageSummary{}, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []domain.UsageRecord{}
	for rows.Next() {
		rec, err := scanPortalUsage(rows)
		if err != nil {
			return nil, domain.PortalUsageSummary{}, 0, err
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.PortalUsageSummary{}, 0, err
	}
	return items, summary, summary.Requests, nil
}

// ListMediaAssetsByTask returns owner-scoped ready, non-expired media assets for a task.
func (s *Store) ListMediaAssetsByTask(ctx context.Context, userID, taskID string, now time.Time) ([]domain.MediaAsset, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	q := s.rebind(`
		SELECT id, task_id, user_id, storage_key, content_type, size_bytes, sha256, status, expires_at, created_at, updated_at
		FROM media_assets
		WHERE user_id = ? AND task_id = ? AND status = 'ready' AND expires_at > ?
		ORDER BY created_at ASC
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(userID), strings.TrimSpace(taskID), s.nowParam(now.UTC()))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.MediaAsset{}
	for rows.Next() {
		asset, err := scanMediaAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, asset)
	}
	return out, rows.Err()
}

// TaskHasAnyMediaAsset reports whether any media_assets row (ready, staging, expired, or deleted)
// exists for the given owner and task, allowing callers to distinguish retention-expired media from text-only tasks.
func (s *Store) TaskHasAnyMediaAsset(ctx context.Context, userID, taskID string) (bool, error) {
	var exists bool
	q := s.rebind(`SELECT EXISTS(SELECT 1 FROM media_assets WHERE user_id = ? AND task_id = ?)`)
	if err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(userID), strings.TrimSpace(taskID)).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

// ListUserSubscriptions returns a user's subscriptions pinned to their plan revisions,
// with active rows carrying live anchored 5h/7d window usage.
func (s *Store) ListUserSubscriptions(ctx context.Context, userID string, now time.Time) ([]domain.PortalSubscriptionView, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	uid := strings.TrimSpace(userID)

	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT us.id, us.plan_id, us.plan_revision, COALESCE(p.name, ''), COALESCE(p.price_micro, 0),
		       COALESCE(p.duration_days, 0), COALESCE(p.quota_unit, 'money'), p.quota_total,
		       p.quota_5h_micro, p.quota_7d_micro, COALESCE(p.stacking_mode, 'queue'),
		       COALESCE(p.model_scope_json, '[]'), COALESCE(p.model_weights_json, '{}'),
		       COALESCE(p.output_token_weight, 1),
		       us.status, us.starts_at, us.expires_at, us.wallet_opt_in
		FROM user_subscriptions us
		LEFT JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.user_id = ?
		ORDER BY us.starts_at DESC, us.id DESC
	`), uid)
	if err != nil {
		return nil, err
	}
	out := []domain.PortalSubscriptionView{}
	for rows.Next() {
		var (
			v                  domain.PortalSubscriptionView
			qTotal, q5, q7     sql.NullInt64
			scope, weightsJSON string
			sa, ea             any
		)
		if err := rows.Scan(&v.ID, &v.PlanID, &v.PlanRevision, &v.PlanName, &v.PriceMicro,
			&v.DurationDays, &v.QuotaUnit, &qTotal, &q5, &q7, &v.StackingMode,
			&scope, &weightsJSON, &v.OutputTokenWeight,
			&v.Status, &sa, &ea, &v.WalletOptIn); err != nil {
			_ = rows.Close()
			return nil, err
		}
		v.QuotaUnit = domain.NormalizeQuotaUnit(v.QuotaUnit)
		v.StackingMode = domain.NormalizeStackingMode(v.StackingMode)
		if qTotal.Valid {
			val := qTotal.Int64
			v.QuotaTotal = &val
		}
		if q5.Valid {
			val := q5.Int64
			v.Quota5hMicro = &val
		}
		if q7.Valid {
			val := q7.Int64
			v.Quota7dMicro = &val
		}
		v.ModelScope = unmarshalStrictStringSlice(scope)
		v.ModelWeights = unmarshalModelWeights(weightsJSON)
		v.StartsAt = parseSQLTime(sa)
		v.ExpiresAt = parseSQLTime(ea)
		if v.Status == "active" || v.Status == "scheduled" {
			switch {
			case !v.ExpiresAt.After(now):
				v.Status = "expired"
			case !v.StartsAt.After(now):
				v.Status = "active"
			}
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	// Close before window queries: the SQLite pool permits only one connection.
	_ = rows.Close()

	for i := range out {
		if out[i].Status != "active" {
			continue
		}
		if out[i].QuotaTotal != nil {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKindTotal, out[i].StartsAt, out[i].ExpiresAt, now, *out[i].QuotaTotal)
			if err != nil {
				return nil, err
			}
			out[i].WindowTotal = &w
		}
		if out[i].Quota5hMicro != nil {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKind5h, out[i].StartsAt, out[i].ExpiresAt, now, *out[i].Quota5hMicro)
			if err != nil {
				return nil, err
			}
			out[i].Window5h = &w
		}
		if out[i].Quota7dMicro != nil {
			w, err := s.readWindowUsageWithUnit(ctx, out[i].ID, out[i].QuotaUnit, domain.WindowKind7d, out[i].StartsAt, out[i].ExpiresAt, now, *out[i].Quota7dMicro)
			if err != nil {
				return nil, err
			}
			out[i].Window7d = &w
		}
	}
	return out, nil
}

// ListStorefrontModelAvailability reports enabled storefront models and an anonymized
// boolean availability computed from enabled routes and providers (never counts or IDs).
func (s *Store) ListStorefrontModelAvailability(ctx context.Context) ([]domain.PublicModelStatus, error) {
	trueLit := "1"
	if s.driver == DriverPostgres {
		trueLit = "TRUE"
	}
	q := `
		SELECT m.id, m.display_name, m.modality,
		       EXISTS(SELECT 1 FROM model_routes r
		              JOIN providers p ON p.id = r.provider_id
		              WHERE r.model_id = m.id AND r.enabled = ` + trueLit + ` AND p.enabled = ` + trueLit + `)
		FROM models m
		WHERE m.enabled = ` + trueLit + ` AND m.visible_in_storefront = ` + trueLit + `
		ORDER BY m.sort_order ASC, m.id ASC
	`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.PublicModelStatus{}
	for rows.Next() {
		var (
			item     domain.PublicModelStatus
			modality string
		)
		if err := rows.Scan(&item.ID, &item.DisplayName, &modality, &item.Available); err != nil {
			return nil, err
		}
		item.Modality = domain.Modality(modality)
		out = append(out, item)
	}
	return out, rows.Err()
}
