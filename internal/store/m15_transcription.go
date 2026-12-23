package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// LookupIdempotencyTask checks whether an Idempotency-Key claim already exists.
// Returns (task, true, nil) on identical payload replay, (zero, false, nil) if unused,
// or (zero, false, domain.ErrConflict) when the key was already used with a different payload.
func (s *Store) LookupIdempotencyTask(ctx context.Context, c RequestClaim) (domain.AsyncTask, bool, error) {
	if c.Key == "" {
		return domain.AsyncTask{}, false, nil
	}
	var payloadHash, reqID string
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT payload_hash, request_id FROM compute_requests WHERE key_hash = ?
	`), c.Key).Scan(&payloadHash, &reqID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AsyncTask{}, false, nil
	}
	if err != nil {
		return domain.AsyncTask{}, false, err
	}
	if payloadHash != c.Payload {
		return domain.AsyncTask{}, false, domain.ErrConflict
	}
	var taskID string
	err = s.db.QueryRowContext(ctx, s.rebind(`
		SELECT id FROM async_tasks WHERE request_id = ?
	`), reqID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AsyncTask{}, false, domain.ErrConflict
	}
	if err != nil {
		return domain.AsyncTask{}, false, err
	}
	task, err := s.GetAsyncTask(ctx, taskID, false)
	if err != nil {
		return domain.AsyncTask{}, false, err
	}
	return task, true, nil
}

// ListStaleTranscriptionInputTasks returns music transcription tasks that are already terminal
// or older than cutoff and still carry a transient upload storage key in request_json.
func (s *Store) ListStaleTranscriptionInputTasks(ctx context.Context, cutoff time.Time, limit int) ([]domain.AsyncTask, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := s.rebind(`
		SELECT id, request_id, user_id, api_key_id, model_id, provider_id, route_id, plugin_id,
		       modality, endpoint, status, request_json, upstream_task_id, result_json,
		       error_code, error_message, webhook_url, webhook_secret_enc,
		       poll_attempts, next_poll_at, lease_until, timeout_at, created_at, updated_at, completed_at
		FROM async_tasks
		WHERE endpoint = '/v1/audio/music/transcriptions'
		  AND request_json LIKE '%"input_storage_key"%'
		  AND (status IN ('completed', 'failed', 'cancelled') OR created_at <= ?)
		ORDER BY created_at ASC
		LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(cutoff.UTC()), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.AsyncTask
	for rows.Next() {
		t, err := s.scanAsyncTask(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ClearTaskTransientInputKey removes input_storage_key from a task's request_json once its
// transient S3 upload has been deleted, preventing redundant S3 deletes across restarts.
func (s *Store) ClearTaskTransientInputKey(ctx context.Context, taskID string) error {
	task, err := s.GetAsyncTask(ctx, taskID, false)
	if err != nil {
		return err
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(task.RequestJSON), &payload); err != nil || payload == nil {
		return nil
	}
	if _, exists := payload["input_storage_key"]; !exists {
		return nil
	}
	delete(payload, "input_storage_key")
	cleaned, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, s.rebind(`
		UPDATE async_tasks SET request_json = ? WHERE id = ?
	`), string(cleaned), strings.TrimSpace(taskID))
	return err
}
