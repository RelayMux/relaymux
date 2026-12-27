package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

var (
	publicAvailabilityExcludedErrorCodes = []string{
		"client_aborted",
		"client_canceled",
		"client_cancelled",
		"content_blocked",
		"upstream_client_error",
		"task_cancelled",
		"cancelled",
		"guardrail_blocked",
	}
	publicAvailabilityServerFailureErrorCodes = []string{
		"stream_error",
		"stream_interrupted",
		"upstream_stream_error",
		"upstream_error",
		"task_timeout",
	}
	publicAvailabilityExcludedErrorSet      = newStringSet(publicAvailabilityExcludedErrorCodes)
	publicAvailabilityServerFailureErrorSet = newStringSet(publicAvailabilityServerFailureErrorCodes)
)

func newStringSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

func sqlPlaceholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// classifyPublicAvailabilitySample is the single source of truth shared by
// /status (StatusSamples) and /api/v1/public/models/metrics
// (ListPublicModelMetrics). It excludes client-side errors, cancellations, and
// content/guardrail blocks so only real server outcomes affect public health.
func classifyPublicAvailabilitySample(statusCode int, errorCode string) (include bool, failed bool) {
	if _, excluded := publicAvailabilityExcludedErrorSet[errorCode]; excluded {
		return false, false
	}
	if statusCode >= 500 {
		return true, true
	}
	if _, serverFailure := publicAvailabilityServerFailureErrorSet[errorCode]; serverFailure {
		return true, true
	}
	if statusCode >= 200 && statusCode < 300 {
		if errorCode != "" {
			return true, true
		}
		return true, false
	}
	return false, false
}

// publicAvailabilitySQLFilter returns a parameterized SQL WHERE predicate
// mirroring classifyPublicAvailabilitySample for both SQLite and PostgreSQL.
func publicAvailabilitySQLFilter(alias string) (clause string, args []any) {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	statusCol := prefix + "status_code"
	errorCol := prefix + "error_code"

	args = make([]any, 0, len(publicAvailabilityExcludedErrorCodes)+len(publicAvailabilityServerFailureErrorCodes))
	for _, code := range publicAvailabilityExcludedErrorCodes {
		args = append(args, code)
	}
	for _, code := range publicAvailabilityServerFailureErrorCodes {
		args = append(args, code)
	}

	clause = fmt.Sprintf(
		"(%s NOT IN (%s) AND (%s >= 500 OR %s IN (%s) OR (%s >= 200 AND %s < 300)))",
		errorCol, sqlPlaceholders(len(publicAvailabilityExcludedErrorCodes)),
		statusCol,
		errorCol, sqlPlaceholders(len(publicAvailabilityServerFailureErrorCodes)),
		statusCol, statusCol,
	)
	return clause, args
}

// publicAvailabilitySuccessSQL returns the SQL boolean expression identifying
// successful samples within rows already filtered by publicAvailabilitySQLFilter.
func publicAvailabilitySuccessSQL(alias string) string {
	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}
	return fmt.Sprintf("(%sstatus_code >= 200 AND %sstatus_code < 300 AND %serror_code = '')", prefix, prefix, prefix)
}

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
	q := s.rebind(`SELECT m.id, m.modality, u.status_code, u.error_code, u.is_stream, u.ttft_ms, u.duration_ms, CASE WHEN u.estimated_fields_json LIKE '%output_tokens%' OR u.estimated_fields_json LIKE '%reasoning_tokens%' THEN 0 ELSE u.output_tokens + u.reasoning_tokens END, r.generation_ms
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
		include, failed := classifyPublicAvailabilitySample(code, failure)
		if !include {
			continue
		}
		sample.Failed = failed
		out = append(out, sample)
	}
	return out, rows.Err()
}
