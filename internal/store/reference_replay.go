package store

import (
	"context"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ReferenceReplayUsage reads successful historical model requests without
// returning the user, API key, provider, route or request identifier.
func (s *Store) ReferenceReplayUsage(ctx context.Context, model string, limit int) ([]domain.UsageRecord, error) {
	q := s.rebind(`SELECT input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens
		FROM usage_records WHERE model_id = ? AND status_code >= 200 AND status_code < 300 AND error_code = ''
		ORDER BY created_at DESC, request_id DESC LIMIT ?`)
	rows, err := s.db.QueryContext(ctx, q, model, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.UsageRecord{}
	for rows.Next() {
		var u domain.UsageRecord
		if err := rows.Scan(&u.InputTokens, &u.OutputTokens, &u.CachedInputTokens, &u.CacheWriteTokens, &u.ReasoningTokens); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
