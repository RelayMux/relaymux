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
	ModelID   string
	Modality  domain.Modality
	Failed    bool
	Streaming bool
	TTFT      int64
	Duration  int64
	Output    int64
}

// StatusSamples keeps one final outcome per admitted request. The second
// branch covers route-selection failures which never created a ledger hold.
func (s *Store) StatusSamples(ctx context.Context, site string, at time.Time) ([]StatusSample, error) {
	from := at.Add(-5 * time.Minute)
	q := s.rebind(`SELECT m.id, m.modality, u.status_code, u.error_code, u.is_stream, u.ttft_ms, u.duration_ms, u.output_tokens
		FROM usage_records u JOIN public_status_requests r ON r.request_id = u.request_id
		JOIN models m ON m.id = r.model_id
		WHERE r.site = ? AND m.enabled AND m.visible_in_storefront AND u.created_at >= ? AND u.created_at < ?
		UNION ALL
		SELECT m.id, m.modality, 503, 'route_unavailable', FALSE, 0, 0, 0
		FROM public_status_requests r JOIN models m ON m.id = r.model_id
		WHERE r.site = ? AND r.unavailable AND m.enabled AND m.visible_in_storefront AND r.admitted_at >= ? AND r.admitted_at < ?`)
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
		if err := rows.Scan(&sample.ModelID, &sample.Modality, &code, &failure, &sample.Streaming, &sample.TTFT, &sample.Duration, &sample.Output); err != nil {
			return nil, err
		}
		switch failure {
		case "client_aborted", "content_blocked", "client_canceled", "upstream_client_error":
			continue
		}
		sample.Failed = code >= 500 || failure == "stream_error" || failure == "stream_interrupted"
		if sample.Failed || code >= 200 && code < 300 && failure == "" {
			out = append(out, sample)
		}
	}
	return out, rows.Err()
}
