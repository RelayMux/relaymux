package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type statusSiteContextKey struct{}

func WithStatusSite(ctx context.Context, site string) context.Context {
	return context.WithValue(ctx, statusSiteContextKey{}, site)
}

type statusExecer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) writeStatusRequest(ctx context.Context, db statusExecer, req, model string, at time.Time, unavailable bool) error {
	site, _ := ctx.Value(statusSiteContextKey{}).(string)
	if site == "" {
		return nil
	}
	q := s.rebind(`INSERT INTO public_status_requests (request_id, site, model_id, admitted_at, unavailable)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (request_id) DO NOTHING`)
	_, err := db.ExecContext(ctx, q, req, site, model, at.Unix(), unavailable)
	return err
}

func (s *Store) RecordStatusUnavailable(ctx context.Context, req, model string, at time.Time) error {
	return s.writeStatusRequest(ctx, s.db, req, model, at, true)
}

type StatusSample struct {
	ModelID      string
	Modality     domain.Modality
	Failed       bool
	Streaming    bool
	TTFT         int64
	Duration     int64
	GenerationMS int64
	Output       int64
}

// StatusSamples keeps one final outcome per admitted request. The second
// branch covers route-selection failures which never created a ledger hold.
func (s *Store) StatusBaseline(ctx context.Context, site string, at time.Time) ([]StatusSample, error) {
	cutoff := at.Add(-5 * time.Minute)
	q := s.rebind(`SELECT m.id,m.modality,u.ttft_ms FROM public_status_requests r
 JOIN usage_records u ON u.request_id=r.request_id JOIN models m ON m.id=r.model_id
 WHERE r.site=? AND m.enabled AND m.visible_in_storefront AND m.modality='llm' AND u.is_stream
 AND u.status_code>=200 AND u.status_code<300 AND u.error_code='' AND u.ttft_ms>0 AND u.created_at>=? AND u.created_at<?`)
	rows, err := s.db.QueryContext(ctx, q, site, s.nowParam(cutoff.Add(-24*time.Hour)), s.nowParam(cutoff))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StatusSample
	for rows.Next() {
		var v StatusSample
		if err := rows.Scan(&v.ModelID, &v.Modality, &v.TTFT); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) StatusSamples(ctx context.Context, site string, at time.Time) ([]StatusSample, error) {
	from := at.Add(-5 * time.Minute)
	q := s.rebind(`SELECT m.id, m.modality, u.status_code, u.error_code, u.is_stream, u.ttft_ms, u.duration_ms, CASE WHEN u.estimated_fields_json LIKE '%output_tokens%' THEN 0 ELSE u.output_tokens END, r.generation_ms
		FROM usage_records u JOIN public_status_requests r ON r.request_id = u.request_id
		JOIN models m ON m.id = r.model_id
		WHERE r.site = ? AND m.enabled AND m.visible_in_storefront AND u.created_at >= ? AND u.created_at < ?
		UNION ALL
		SELECT m.id, m.modality, 503, 'route_unavailable', FALSE, 0, 0, 0, 0
		FROM public_status_requests r JOIN models m ON m.id = r.model_id
		WHERE r.site = ? AND r.unavailable AND NOT EXISTS (SELECT 1 FROM usage_records u WHERE u.request_id=r.request_id) AND m.enabled AND m.visible_in_storefront AND r.admitted_at >= ? AND r.admitted_at < ?`)
	rows, err := s.db.QueryContext(ctx, q, site, s.nowParam(from), s.nowParam(at), site, from.Unix(), at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StatusSample{}
	for rows.Next() {
		var sample StatusSample
		var code int
		var failure string
		if err := rows.Scan(&sample.ModelID, &sample.Modality, &code, &failure, &sample.Streaming, &sample.TTFT, &sample.Duration, &sample.Output, &sample.GenerationMS); err != nil {
			return nil, err
		}
		switch failure {
		case "client_aborted", "content_blocked", "client_canceled", "upstream_client_error", "task_cancelled", "cancelled", "guardrail_blocked":
			continue
		}
		sample.Failed = code >= 500 || failure == "stream_error" || failure == "stream_interrupted" || failure == "upstream_stream_error" || failure == "task_timeout"
		if sample.Failed || code >= 200 && code < 300 && failure == "" {
			out = append(out, sample)
		}
	}
	return out, rows.Err()
}
