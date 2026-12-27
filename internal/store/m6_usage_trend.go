package store

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type usageTrendAgg struct {
	requests, errors, inputTokens, outputTokens, chargeMicro, cacheRead, cacheWrite int64
	asyncRequests, asyncErrors, tpsTokens, tpsElapsedMs, tpsSamples                 int64
}

type usageTrendPct struct {
	count    int64
	p50, p95 *int64
}

type usageTrendSpan struct {
	start, end time.Time
	key        string
}

const usageTrendAsyncExpr = `(substr(u.protocol, 1, 11) = 'multimodal_' OR u.endpoint = '/v1/videos' OR EXISTS (SELECT 1 FROM async_tasks atsk WHERE atsk.request_id = u.request_id))`
const usageTrendErrorExpr = `(u.status_code >= 400 OR u.error_code <> '')`
const usageTrendLatencySuccessExpr = `(u.status_code >= 200 AND u.status_code < 300 AND u.error_code = '')`
const usageTrendSyncExpr = `NOT ` + usageTrendAsyncExpr
const usageTrendDurationElig = `(` + usageTrendLatencySuccessExpr + ` AND ` + usageTrendSyncExpr + ` AND u.duration_ms > 0)`
const usageTrendTTFTElig = `(` + usageTrendLatencySuccessExpr + ` AND ` + usageTrendSyncExpr + ` AND u.is_stream AND u.ttft_ms > 0)`
const usageTrendTPSElig = `(` + usageTrendLatencySuccessExpr + ` AND ` + usageTrendSyncExpr + ` AND u.is_stream AND u.ttft_ms > 0 AND u.duration_ms > u.ttft_ms AND (u.output_tokens + u.reasoning_tokens) > 0)`
const usageTrendAsyncDurElig = `(` + usageTrendAsyncExpr + ` AND u.duration_ms > 0)`

const usageTrendAggColumns = `COUNT(*),
	COALESCE(SUM(CASE WHEN ` + usageTrendErrorExpr + ` THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(u.input_tokens), 0),
	COALESCE(SUM(u.output_tokens), 0),
	COALESCE(SUM(CASE WHEN u.ledger_generation=(SELECT generation FROM ledger_maintenance WHERE id=1) THEN u.charge_micro ELSE 0 END), 0),
	COALESCE(SUM(u.cached_input_tokens), 0),
	COALESCE(SUM(u.cache_write_tokens), 0),
	COALESCE(SUM(CASE WHEN ` + usageTrendAsyncExpr + ` THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN ` + usageTrendAsyncExpr + ` AND ` + usageTrendErrorExpr + ` THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN ` + usageTrendTPSElig + ` THEN u.output_tokens + u.reasoning_tokens ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN ` + usageTrendTPSElig + ` THEN u.duration_ms - u.ttft_ms ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN ` + usageTrendTPSElig + ` THEN 1 ELSE 0 END), 0)`

func normalizeUsageTrendQuery(q domain.UsageTrendQuery) (domain.UsageTrendQuery, error) {
	bucket := strings.ToLower(strings.TrimSpace(q.Bucket))
	if bucket == "" {
		bucket = domain.UsageTrendBucketHour
	}
	if bucket != domain.UsageTrendBucketHour && bucket != domain.UsageTrendBucketDay {
		return q, fmt.Errorf("%w: bucket must be hour or day", domain.ErrInvalidConfig)
	}
	q.Bucket = bucket
	if q.Until.IsZero() {
		q.Until = time.Now().UTC()
	}
	if q.From.IsZero() {
		q.From = q.Until.Add(-24 * time.Hour)
	}
	q.From = q.From.UTC()
	q.Until = q.Until.UTC()
	if !q.Until.After(q.From) {
		return q, fmt.Errorf("%w: from must be before until", domain.ErrInvalidConfig)
	}
	switch bucket {
	case domain.UsageTrendBucketHour:
		if q.Until.Sub(q.From) > time.Duration(domain.UsageTrendMaxHours)*time.Hour {
			return q, fmt.Errorf("%w: hourly trend range must be 7 days or fewer", domain.ErrInvalidConfig)
		}
	case domain.UsageTrendBucketDay:
		if q.Until.Sub(q.From) > time.Duration(domain.UsageTrendMaxDays)*24*time.Hour {
			return q, fmt.Errorf("%w: daily trend range must be 365 days or fewer", domain.ErrInvalidConfig)
		}
	}
	return q, nil
}

func (s *Store) usageTrendWhere(q domain.UsageTrendQuery) (string, []any, error) {
	conds := make([]string, 0, 6)
	args := make([]any, 0, 6)
	if uid := strings.TrimSpace(q.UserID); uid != "" {
		conds = append(conds, "u.user_id = ?")
		args = append(args, uid)
	}
	if v := strings.TrimSpace(q.ModelID); v != "" {
		conds = append(conds, "u.model_id = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(q.APIKeyID); v != "" {
		conds = append(conds, "u.api_key_id = ?")
		args = append(args, v)
	}
	switch strings.ToLower(strings.TrimSpace(q.Status)) {
	case "":
	case "ok":
		conds = append(conds, "(u.status_code < 400 AND u.error_code = '')")
	case "error":
		conds = append(conds, "(u.status_code >= 400 OR u.error_code <> '')")
	default:
		return "", nil, fmt.Errorf("%w: usage status must be ok or error", domain.ErrInvalidConfig)
	}
	cond, cargs := s.usageTimeCond("u.created_at", q.From, false)
	conds = append(conds, cond)
	args = append(args, cargs...)
	cond, cargs = s.usageTimeCond("u.created_at", q.Until, true)
	conds = append(conds, cond)
	args = append(args, cargs...)
	return " WHERE " + strings.Join(conds, " AND "), args, nil
}

func (s *Store) usageTrendBucketExpr(bucket string) string {
	if bucket == domain.UsageTrendBucketDay {
		if s.driver == DriverPostgres {
			return "to_char(u.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')"
		}
		return "substr(u.created_at, 1, 10)"
	}
	if s.driver == DriverPostgres {
		return `to_char(u.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24')`
	}
	return "substr(u.created_at, 1, 13)"
}

func usageTrendBucketKey(t time.Time, bucket string) string {
	if bucket == domain.UsageTrendBucketDay {
		return t.UTC().Format("2006-01-02")
	}
	return t.UTC().Format("2006-01-02T15")
}

func usageTrendBucketFloor(t time.Time, bucket string) time.Time {
	t = t.UTC()
	if bucket == domain.UsageTrendBucketDay {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return t.Truncate(time.Hour)
}

func usageTrendSpans(q domain.UsageTrendQuery) []usageTrendSpan {
	spans := []usageTrendSpan{}
	cursor := usageTrendBucketFloor(q.From, q.Bucket)
	for cursor.Before(q.Until) {
		next := cursor.Add(time.Hour)
		if q.Bucket == domain.UsageTrendBucketDay {
			next = cursor.AddDate(0, 0, 1)
		}
		start, end := cursor, next
		if start.Before(q.From) {
			start = q.From
		}
		if end.After(q.Until) {
			end = q.Until
		}
		if start.Before(end) {
			spans = append(spans, usageTrendSpan{start: start, end: end, key: usageTrendBucketKey(cursor, q.Bucket)})
		}
		cursor = next
	}
	return spans
}

func appendUsageTrendElig(where, elig string) string {
	if strings.TrimSpace(where) == "" {
		return " WHERE (" + elig + ")"
	}
	return where + " AND (" + elig + ")"
}

func scanUsageTrendAgg(sc interface{ Scan(...any) error }, key *string) (usageTrendAgg, error) {
	var a usageTrendAgg
	dest := make([]any, 0, 13)
	if key != nil {
		dest = append(dest, key)
	}
	dest = append(dest, &a.requests, &a.errors, &a.inputTokens, &a.outputTokens, &a.chargeMicro,
		&a.cacheRead, &a.cacheWrite, &a.asyncRequests, &a.asyncErrors,
		&a.tpsTokens, &a.tpsElapsedMs, &a.tpsSamples)
	err := sc.Scan(dest...)
	return a, err
}

func (s *Store) usageTrendAggregate(ctx context.Context, qr sqlQueryer, where string, args []any) (usageTrendAgg, error) {
	row := qr.QueryRowContext(ctx, s.rebind(`SELECT `+usageTrendAggColumns+` FROM usage_records u`+where), args...)
	return scanUsageTrendAgg(row, nil)
}

func (s *Store) usageTrendBucketAggregates(ctx context.Context, qr sqlQueryer, where string, args []any, bucketExpr string) (map[string]usageTrendAgg, error) {
	rows, err := qr.QueryContext(ctx, s.rebind(`SELECT `+bucketExpr+` AS b, `+usageTrendAggColumns+`
		FROM usage_records u`+where+` GROUP BY 1`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]usageTrendAgg{}
	for rows.Next() {
		var key string
		agg, err := scanUsageTrendAgg(rows, &key)
		if err != nil {
			return nil, err
		}
		out[key] = agg
	}
	return out, rows.Err()
}

func (s *Store) usageTrendSummaryPercentile(ctx context.Context, qr sqlQueryer, where string, args []any, valueExpr, elig string) (usageTrendPct, error) {
	rows, err := qr.QueryContext(ctx, s.rebind(`SELECT v, c, CAST(SUM(c) OVER () AS BIGINT) AS total
		FROM (SELECT `+valueExpr+` AS v, COUNT(*) AS c
		      FROM usage_records u`+appendUsageTrendElig(where, elig)+`
		      GROUP BY 1) g
		ORDER BY v ASC`), args...)
	if err != nil {
		return usageTrendPct{}, err
	}
	defer func() { _ = rows.Close() }()
	var out usageTrendPct
	var cum, rank50, rank95 int64
	for rows.Next() {
		var v, c, total int64
		if err := rows.Scan(&v, &c, &total); err != nil {
			return usageTrendPct{}, err
		}
		if out.count == 0 {
			out.count = total
			rank50 = (50*total + 99) / 100
			rank95 = (95*total + 99) / 100
		}
		cum += c
		if out.p50 == nil && cum >= rank50 {
			val := v
			out.p50 = &val
		}
		if out.p95 == nil && cum >= rank95 {
			val := v
			out.p95 = &val
		}
	}
	return out, rows.Err()
}

func (s *Store) usageTrendBucketPercentiles(ctx context.Context, qr sqlQueryer, where string, args []any, bucketExpr, valueExpr, elig string) (map[string]usageTrendPct, error) {
	rows, err := qr.QueryContext(ctx, s.rebind(`SELECT b, v, c, CAST(SUM(c) OVER (PARTITION BY b) AS BIGINT) AS total
		FROM (SELECT `+bucketExpr+` AS b, `+valueExpr+` AS v, COUNT(*) AS c
		      FROM usage_records u`+appendUsageTrendElig(where, elig)+`
		      GROUP BY 1, 2) g
		ORDER BY b ASC, v ASC`), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]usageTrendPct{}
	var cur string
	var pct usageTrendPct
	var cum, rank50, rank95 int64
	flush := func() {
		if cur != "" {
			out[cur] = pct
		}
	}
	for rows.Next() {
		var b string
		var v, c, total int64
		if err := rows.Scan(&b, &v, &c, &total); err != nil {
			return nil, err
		}
		if b != cur {
			flush()
			cur = b
			pct = usageTrendPct{count: total}
			cum = 0
			rank50 = (50*total + 99) / 100
			rank95 = (95*total + 99) / 100
		}
		cum += c
		if pct.p50 == nil && cum >= rank50 {
			val := v
			pct.p50 = &val
		}
		if pct.p95 == nil && cum >= rank95 {
			val := v
			pct.p95 = &val
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	flush()
	return out, nil
}

func usageTrendOutputTPS(tokens, elapsedMs int64) *float64 {
	if elapsedMs <= 0 {
		return nil
	}
	n := new(big.Int).Mul(big.NewInt(tokens), big.NewInt(1000))
	f, _ := new(big.Rat).SetFrac(n, big.NewInt(elapsedMs)).Float64()
	return &f
}

func usageTrendMetricsFromAgg(agg usageTrendAgg, dur, ttft, async usageTrendPct) domain.UsageMetrics {
	m := domain.UsageMetrics{
		Requests: agg.requests, Errors: agg.errors,
		InputTokens: agg.inputTokens, OutputTokens: agg.outputTokens,
		ChargeMicro: agg.chargeMicro, CacheReadTokens: agg.cacheRead, CacheWriteTokens: agg.cacheWrite,
		DurationSamples: dur.count, TTFTSamples: ttft.count,
		OutputTPSSamples: agg.tpsSamples,
		AsyncRequests:    agg.asyncRequests, AsyncErrors: agg.asyncErrors,
	}
	if agg.inputTokens > 0 || agg.cacheRead > 0 || agg.cacheWrite > 0 {
		v := analyticsBPSTotal(agg.cacheRead, agg.inputTokens, agg.cacheRead, agg.cacheWrite)
		m.CacheHitBPS = &v
	}
	if dur.count > 0 {
		m.DurationP50Ms = dur.p50
		m.DurationP95Ms = dur.p95
	}
	if ttft.count > 0 {
		m.TTFTP50Ms = ttft.p50
		m.TTFTP95Ms = ttft.p95
	}
	if agg.tpsSamples > 0 {
		m.OutputTPS = usageTrendOutputTPS(agg.tpsTokens, agg.tpsElapsedMs)
	}
	if async.p95 != nil {
		m.AsyncDurationP95Ms = async.p95
	}
	return m
}

func formatUsageTrendTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func (s *Store) prepareUsageTrend(q domain.UsageTrendQuery) (domain.UsageTrendQuery, string, []any, string, error) {
	nq, err := normalizeUsageTrendQuery(q)
	if err != nil {
		return nq, "", nil, "", err
	}
	where, args, err := s.usageTrendWhere(nq)
	if err != nil {
		return nq, "", nil, "", err
	}
	return nq, where, args, s.usageTrendBucketExpr(nq.Bucket), nil
}

func (s *Store) usageTrendFromSnapshot(ctx context.Context, qr sqlQueryer, q domain.UsageTrendQuery, where string, args []any, bucketExpr string) (domain.UsageTrend, error) {
	summaryAgg, err := s.usageTrendAggregate(ctx, qr, where, args)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	bucketAggs, err := s.usageTrendBucketAggregates(ctx, qr, where, args, bucketExpr)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	sumDur, err := s.usageTrendSummaryPercentile(ctx, qr, where, args, "u.duration_ms", usageTrendDurationElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	sumTTFT, err := s.usageTrendSummaryPercentile(ctx, qr, where, args, "u.ttft_ms", usageTrendTTFTElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	sumAsync, err := s.usageTrendSummaryPercentile(ctx, qr, where, args, "u.duration_ms", usageTrendAsyncDurElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	bucketDur, err := s.usageTrendBucketPercentiles(ctx, qr, where, args, bucketExpr, "u.duration_ms", usageTrendDurationElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	bucketTTFT, err := s.usageTrendBucketPercentiles(ctx, qr, where, args, bucketExpr, "u.ttft_ms", usageTrendTTFTElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	bucketAsync, err := s.usageTrendBucketPercentiles(ctx, qr, where, args, bucketExpr, "u.duration_ms", usageTrendAsyncDurElig)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	spans := usageTrendSpans(q)
	buckets := make([]domain.UsageBucket, 0, len(spans))
	for _, sp := range spans {
		bm := usageTrendMetricsFromAgg(bucketAggs[sp.key], bucketDur[sp.key], bucketTTFT[sp.key], bucketAsync[sp.key])
		buckets = append(buckets, domain.UsageBucket{
			Start: formatUsageTrendTime(sp.start), End: formatUsageTrendTime(sp.end), UsageMetrics: bm,
		})
	}
	return domain.UsageTrend{
		From: formatUsageTrendTime(q.From), Until: formatUsageTrendTime(q.Until),
		Bucket:  q.Bucket,
		Summary: usageTrendMetricsFromAgg(summaryAgg, sumDur, sumTTFT, sumAsync),
		Buckets: buckets,
	}, nil
}

// UsageTrend aggregates exact nearest-rank percentiles and clipped UTC buckets
// from usage_records in one read snapshot without loading raw request rows.
func (s *Store) UsageTrend(ctx context.Context, q domain.UsageTrendQuery) (domain.UsageTrend, error) {
	nq, where, args, bucketExpr, err := s.prepareUsageTrend(q)
	if err != nil {
		return domain.UsageTrend{}, err
	}
	var out domain.UsageTrend
	err = s.withReadSnapshot(ctx, func(qr sqlQueryer) error {
		var err error
		out, err = s.usageTrendFromSnapshot(ctx, qr, nq, where, args, bucketExpr)
		return err
	})
	if err != nil {
		return domain.UsageTrend{}, err
	}
	return out, nil
}
