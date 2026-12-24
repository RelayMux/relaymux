package store

import (
	"context"
	"encoding/json"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ReferenceReplayUsage reads successful historical model requests without
// returning the user, API key, provider, route or request identifier.
func (s *Store) ReferenceReplayUsage(ctx context.Context, model string, limit int) ([]domain.UsageRecord, error) {
	out := []domain.UsageRecord{}
	err := s.WalkReferenceReplayUsage(ctx, model, limit, func(u domain.UsageRecord) {
		out = append(out, u)
	})
	return out, err
}

// A zero limit streams all successful requests for this model. The visitor
// performs local arithmetic only, since SQLite uses a single connection.
func (s *Store) WalkReferenceReplayUsage(ctx context.Context, model string, limit int, visit func(domain.UsageRecord)) error {
	q := `SELECT protocol, input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
		replay_usage_json, COALESCE(estimated_fields_json,'[]')
		FROM usage_records WHERE model_id = ? AND status_code >= 200 AND status_code < 300 AND error_code = ''
		ORDER BY created_at DESC, request_id DESC`
	args := []any{model}
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var u domain.UsageRecord
		var recorded, estimates string
		if err := rows.Scan(&u.Protocol, &u.InputTokens, &u.OutputTokens, &u.CachedInputTokens, &u.CacheWriteTokens, &u.ReasoningTokens, &recorded, &estimates); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(estimates), &u.EstimatedFields); err != nil {
			return err
		}
		u.ReplayUsage = []byte(recorded)
		visit(u)
	}
	return rows.Err()
}
