package store

import (
	"context"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) InsertUsageRecord(ctx context.Context, rec domain.UsageRecord) error {
	now := rec.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	q := s.rebind(`
		INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model,
			protocol, endpoint, is_stream, input_tokens, output_tokens, cached_input_tokens,
			cache_write_tokens, reasoning_tokens, charge_micro, ttft_ms, duration_ms,
			status_code, error_code, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (request_id) DO NOTHING
	`)
	_, err := s.db.ExecContext(ctx, q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID, rec.ProviderID, rec.RouteID, rec.UpstreamModel,
		string(rec.Protocol), rec.Endpoint, rec.IsStream, rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens,
		rec.CacheWriteTokens, rec.ReasoningTokens, rec.ChargeMicro, rec.TTFTMs, rec.DurationMs,
		rec.StatusCode, rec.ErrorCode, s.nowParam(now),
	)
	return err
}

func (s *Store) ListUsageRecords(ctx context.Context, userID string, limit int) ([]domain.UsageRecord, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.rebind(`
		SELECT request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model,
		       protocol, endpoint, is_stream, input_tokens, output_tokens, cached_input_tokens,
		       cache_write_tokens, reasoning_tokens, charge_micro, ttft_ms, duration_ms,
		       status_code, error_code, created_at
		FROM usage_records
		WHERE user_id = ?
		ORDER BY created_at DESC
		LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(userID), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.UsageRecord{}
	for rows.Next() {
		var (
			r     domain.UsageRecord
			proto string
			ca    any
		)
		if err := rows.Scan(
			&r.RequestID, &r.UserID, &r.APIKeyID, &r.ModelID, &r.ProviderID, &r.RouteID, &r.UpstreamModel,
			&proto, &r.Endpoint, &r.IsStream, &r.InputTokens, &r.OutputTokens, &r.CachedInputTokens,
			&r.CacheWriteTokens, &r.ReasoningTokens, &r.ChargeMicro, &r.TTFTMs, &r.DurationMs,
			&r.StatusCode, &r.ErrorCode, &ca,
		); err != nil {
			return nil, err
		}
		r.Protocol = domain.ProtocolType(proto)
		r.CreatedAt = parseSQLTime(ca)
		out = append(out, r)
	}
	return out, rows.Err()
}
