package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ListAsyncTasksFiltered lists async tasks with exact task_id, status, owner, and
// created_at range filters, reusing scanAsyncTask so every existing field is preserved.
func (s *Store) ListAsyncTasksFiltered(ctx context.Context, f domain.AsyncTaskFilter, now time.Time) ([]domain.AsyncTaskView, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	conds := make([]string, 0, 5)
	args := make([]any, 0, 6)
	if v := strings.TrimSpace(f.UserID); v != "" {
		conds = append(conds, "user_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Status); v != "" {
		conds = append(conds, "status = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.TaskID); v != "" {
		conds = append(conds, "id = ?")
		args = append(args, v)
	}
	if !f.Since.IsZero() {
		conds = append(conds, "created_at >= ?")
		args = append(args, s.nowParam(f.Since.UTC()))
	}
	if !f.Until.IsZero() {
		conds = append(conds, "created_at < ?")
		args = append(args, s.nowParam(f.Until.UTC()))
	}
	q := `
		SELECT id, request_id, user_id, api_key_id, model_id, provider_id, route_id, plugin_id,
		       modality, endpoint, status, request_json, upstream_task_id, result_json,
		       error_code, error_message, webhook_url, webhook_secret_enc,
		       poll_attempts, next_poll_at, lease_until, timeout_at, created_at, updated_at, completed_at
		FROM async_tasks
	`
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.AsyncTaskView{}
	for rows.Next() {
		t, err := s.scanAsyncTask(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, domain.AsyncTaskView{
			AsyncTask:  t,
			DurationMs: domain.TaskDurationMs(t, now),
		})
	}
	return out, rows.Err()
}

// ListUserAsyncTasksFiltered enforces owner scoping for portal task listings so a
// caller-supplied task_id can only ever match the current user's own rows.
func (s *Store) ListUserAsyncTasksFiltered(ctx context.Context, userID string, f domain.AsyncTaskFilter, now time.Time) ([]domain.AsyncTaskView, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("%w: user id is required", domain.ErrInvalidConfig)
	}
	f.UserID = userID
	return s.ListAsyncTasksFiltered(ctx, f, now)
}
