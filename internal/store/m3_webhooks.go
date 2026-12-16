package store

import (
	"context"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) ListDueWebhookDeliveries(ctx context.Context, now time.Time, limit int) ([]domain.TaskWebhookDelivery, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	q := s.rebind(`
		SELECT event_id, task_id, url, payload_json, status, attempts, next_retry_at,
		       last_http_status, last_error, created_at, updated_at
		FROM task_webhook_deliveries
		WHERE status = 'pending' AND next_retry_at <= ?
		ORDER BY next_retry_at ASC, event_id ASC
		LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(now.UTC()), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.TaskWebhookDelivery{}
	for rows.Next() {
		d, err := scanWebhookDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListTaskWebhooks(ctx context.Context, taskID string) ([]domain.TaskWebhookDelivery, error) {
	q := s.rebind(`
		SELECT event_id, task_id, url, payload_json, status, attempts, next_retry_at,
		       last_http_status, last_error, created_at, updated_at
		FROM task_webhook_deliveries
		WHERE task_id = ?
		ORDER BY created_at DESC
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(taskID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.TaskWebhookDelivery{}
	for rows.Next() {
		d, err := scanWebhookDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) MarkWebhookDelivered(ctx context.Context, eventID string, httpStatus int) error {
	now := s.nowParam(time.Now().UTC())
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE task_webhook_deliveries
		SET status = 'delivered', attempts = attempts + 1, last_http_status = ?, last_error = '', updated_at = ?
		WHERE event_id = ?
	`), httpStatus, now, strings.TrimSpace(eventID))
	return err
}

func (s *Store) MarkWebhookRetryOrFailed(ctx context.Context, eventID string, httpStatus int, lastErr string, nextRetryAt time.Time, maxAttempts int) error {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if len(lastErr) > 500 {
		lastErr = lastErr[:500]
	}
	now := s.nowParam(time.Now().UTC())
	_, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE task_webhook_deliveries
		SET attempts = attempts + 1,
		    status = CASE WHEN attempts + 1 >= ? THEN 'failed' ELSE 'pending' END,
		    next_retry_at = ?,
		    last_http_status = ?,
		    last_error = ?,
		    updated_at = ?
		WHERE event_id = ?
	`), maxAttempts, s.nowParam(nextRetryAt.UTC()), httpStatus, lastErr, now, strings.TrimSpace(eventID))
	return err
}

func scanWebhookDelivery(sc rowScanner) (domain.TaskWebhookDelivery, error) {
	var (
		d          domain.TaskWebhookDelivery
		nr, ca, ua any
	)
	if err := sc.Scan(
		&d.EventID, &d.TaskID, &d.URL, &d.PayloadJSON, &d.Status, &d.Attempts,
		&nr, &d.LastHTTPStatus, &d.LastError, &ca, &ua,
	); err != nil {
		return domain.TaskWebhookDelivery{}, err
	}
	d.NextRetryAt = parseSQLTime(nr)
	d.CreatedAt = parseSQLTime(ca)
	d.UpdatedAt = parseSQLTime(ua)
	return d, nil
}
