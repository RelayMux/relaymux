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

func (s *Store) insertUsage(ctx context.Context, tx *sql.Tx, p pendingUsage, fundingSource string, wallet, debt, allowance int64) error {
	rec := p.Record
	if rec.GenerationMS > 0 {
		if _, err := tx.ExecContext(ctx, s.rebind("UPDATE public_status_requests SET generation_ms=? WHERE request_id=?"), rec.GenerationMS, rec.RequestID); err != nil {
			return err
		}
	}
	if err := s.resolveAttempts(ctx, tx, rec, p.Cost); err != nil {
		return err
	}
	estimated, err := json.Marshal(rec.EstimatedFields)
	if err != nil {
		return err
	}
	now := rec.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if fundingSource == "" {
		fundingSource = domain.FundingWallet
	}
	q := s.rebind(`
		INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model,
			protocol, endpoint, is_stream, input_tokens, output_tokens, cached_input_tokens,
			cache_write_tokens, reasoning_tokens, charge_micro, ttft_ms, duration_ms,
			status_code, error_code, created_at, funding_source, estimated_fields_json,
			wallet_debit_micro, debt_micro, allowance_micro, line_items_json, session_source, replay_usage_json, ledger_generation
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
			(SELECT generation FROM ledger_maintenance WHERE id = 1))
	`)
	_, err = tx.ExecContext(ctx, q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID, rec.ProviderID, rec.RouteID, rec.UpstreamModel,
		string(rec.Protocol), rec.Endpoint, rec.IsStream, rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens,
		rec.CacheWriteTokens, rec.ReasoningTokens, rec.ChargeMicro, rec.TTFTMs, rec.DurationMs,
		rec.StatusCode, rec.ErrorCode, s.nowParam(now), fundingSource, string(estimated), wallet, debt, allowance, string(rec.LineItems), p.SessionSource, string(p.ReplayUsage),
	)
	return err
}

func (s *Store) ListUsageRecords(ctx context.Context, userID string, limit int) ([]domain.UsageRecord, error) {
	return s.ListUsageRecordsSince(ctx, userID, time.Time{}, limit)
}

func (s *Store) ListUsageRecordsSince(ctx context.Context, userID string, since time.Time, limit int) ([]domain.UsageRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var (
		rows *sql.Rows
		err  error
	)
	if !since.IsZero() {
		cond, cargs := s.usageTimeCond("created_at", since, false)
		q := s.rebind(`
			SELECT request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model,
			       protocol, endpoint, is_stream, input_tokens, output_tokens, cached_input_tokens,
			       cache_write_tokens, reasoning_tokens, charge_micro, ttft_ms, duration_ms,
			       status_code, error_code, created_at, funding_source,
			       COALESCE(wallet_debit_micro, charge_micro), COALESCE(debt_micro, 0), COALESCE(allowance_micro, 0),
			       COALESCE(estimated_fields_json,'[]'), COALESCE(line_items_json,''), session_source, ledger_generation
			FROM usage_records
			WHERE user_id = ? AND ` + cond + `
			ORDER BY created_at DESC
			LIMIT ?
		`)
		args := append([]any{strings.TrimSpace(userID)}, cargs...)
		args = append(args, limit)
		rows, err = s.db.QueryContext(ctx, q, args...)
	} else {
		q := s.rebind(`
			SELECT request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model,
			       protocol, endpoint, is_stream, input_tokens, output_tokens, cached_input_tokens,
			       cache_write_tokens, reasoning_tokens, charge_micro, ttft_ms, duration_ms,
			       status_code, error_code, created_at, funding_source,
			       COALESCE(wallet_debit_micro, charge_micro), COALESCE(debt_micro, 0), COALESCE(allowance_micro, 0),
			       COALESCE(estimated_fields_json,'[]'), COALESCE(line_items_json,''), session_source, ledger_generation
			FROM usage_records
			WHERE user_id = ?
			ORDER BY created_at DESC
			LIMIT ?
		`)
		rows, err = s.db.QueryContext(ctx, q, strings.TrimSpace(userID), limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.UsageRecord{}
	for rows.Next() {
		var (
			r                    domain.UsageRecord
			proto, fields, lines string
			ca                   any
		)
		if err := rows.Scan(
			&r.RequestID, &r.UserID, &r.APIKeyID, &r.ModelID, &r.ProviderID, &r.RouteID, &r.UpstreamModel,
			&proto, &r.Endpoint, &r.IsStream, &r.InputTokens, &r.OutputTokens, &r.CachedInputTokens,
			&r.CacheWriteTokens, &r.ReasoningTokens, &r.ChargeMicro, &r.TTFTMs, &r.DurationMs,
			&r.StatusCode, &r.ErrorCode, &ca, &r.FundingSource,
			&r.WalletDebitMicro, &r.DebtMicro, &r.AllowanceMicro, &fields, &lines, &r.SessionSource, &r.LedgerGeneration,
		); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(fields), &r.EstimatedFields); err != nil {
			return nil, fmt.Errorf("read usage field provenance: %w", err)
		}
		if lines != "" {
			if !json.Valid([]byte(lines)) {
				return nil, fmt.Errorf("invalid stored usage line items")
			}
			r.LineItems = json.RawMessage(lines)
		}
		r.Protocol = domain.ProtocolType(proto)
		r.CreatedAt = parseSQLTime(ca)
		out = append(out, r)
	}
	return out, rows.Err()
}
