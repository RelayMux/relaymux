package store

import (
	"context"
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type analyticsAgg struct {
	requests, success, inputTokens, cacheRead, cacheWrite, outputTokens, reasoning int64
	chargeMicro, durationMs, ttftMs, ttftSamples                                   int64
}

func (a analyticsAgg) tokens() int64 {
	return satAddInt64(satAddInt64(satAddInt64(satAddInt64(a.inputTokens, a.cacheRead), a.cacheWrite), a.outputTokens), a.reasoning)
}

const analyticsAggColumns = `
	COUNT(*),
	COALESCE(SUM(CASE WHEN u.status_code < 400 AND u.error_code = '' THEN 1 ELSE 0 END), 0),
	COALESCE(SUM(u.input_tokens), 0),
	COALESCE(SUM(u.cached_input_tokens), 0),
	COALESCE(SUM(u.cache_write_tokens), 0),
	COALESCE(SUM(u.output_tokens), 0),
	COALESCE(SUM(u.reasoning_tokens), 0),
	COALESCE(SUM(u.charge_micro), 0),
	COALESCE(SUM(u.duration_ms), 0),
	COALESCE(SUM(CASE WHEN u.ttft_ms > 0 THEN u.ttft_ms ELSE 0 END), 0),
	COALESCE(SUM(CASE WHEN u.ttft_ms > 0 THEN 1 ELSE 0 END), 0)`

func scanAnalyticsAgg(sc interface{ Scan(...any) error }, dst *analyticsAgg, prefix ...any) error {
	args := make([]any, 0, len(prefix)+11)
	args = append(args, prefix...)
	args = append(args, &dst.requests, &dst.success, &dst.inputTokens, &dst.cacheRead, &dst.cacheWrite,
		&dst.outputTokens, &dst.reasoning, &dst.chargeMicro, &dst.durationMs, &dst.ttftMs, &dst.ttftSamples)
	return sc.Scan(args...)
}

func (s *Store) analyticsWhere(q domain.ModelAnalyticsQuery) (string, []any) {
	conds := make([]string, 0, 3)
	args := make([]any, 0, 3)
	if uid := strings.TrimSpace(q.UserID); uid != "" {
		conds = append(conds, "u.user_id = ?")
		args = append(args, uid)
	}
	if !q.Since.IsZero() {
		conds = append(conds, "u.created_at >= ?")
		args = append(args, s.nowParam(q.Since.UTC()))
	}
	if !q.Until.IsZero() {
		conds = append(conds, "u.created_at < ?")
		args = append(args, s.nowParam(q.Until.UTC()))
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

func (s *Store) analyticsDayExpr() string {
	if s.driver == DriverPostgres {
		return "to_char(u.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')"
	}
	return "substr(u.created_at, 1, 10)"
}

func analyticsLimit(n int) int {
	if n <= 0 || n > 50 {
		return domain.ModelAnalyticsTopLimit
	}
	return n
}

func normalizeAnalyticsQuery(q domain.ModelAnalyticsQuery) domain.ModelAnalyticsQuery {
	days := q.Days
	if days < 1 {
		days = 7
	}
	if days > domain.ModelAnalyticsMaxDays {
		days = domain.ModelAnalyticsMaxDays
	}
	q.Days = days
	q.TopLimit = analyticsLimit(q.TopLimit)
	end := q.EndDay
	if end.IsZero() {
		if !q.Until.IsZero() {
			end = q.Until.Add(-time.Nanosecond)
		} else {
			end = time.Now().UTC()
		}
	}
	end = end.UTC().Truncate(24 * time.Hour)
	start := q.StartDay
	if start.IsZero() {
		if !q.Since.IsZero() {
			start = q.Since.UTC().Truncate(24 * time.Hour)
		} else {
			start = end.AddDate(0, 0, -(days - 1))
		}
	} else {
		start = start.UTC().Truncate(24 * time.Hour)
	}
	if end.Before(start) {
		end = start
	}
	clamped := false
	if int(end.Sub(start)/(24*time.Hour))+1 > domain.ModelAnalyticsMaxDays {
		start = end.AddDate(0, 0, -(domain.ModelAnalyticsMaxDays - 1))
		clamped = true
	}
	q.StartDay, q.EndDay = start, end
	if q.Since.IsZero() || clamped {
		q.Since = start
	}
	if q.WindowSeconds <= 0 {
		switch {
		case !q.Since.IsZero() && !q.Until.IsZero():
			if secs := int64(q.Until.Sub(q.Since) / time.Second); secs > 0 {
				q.WindowSeconds = secs
			} else {
				q.WindowSeconds = 1
			}
		case !q.Since.IsZero():
			if secs := int64(time.Now().UTC().Sub(q.Since) / time.Second); secs > 0 {
				q.WindowSeconds = secs
			} else {
				q.WindowSeconds = 1
			}
		default:
			q.WindowSeconds = int64(days) * 86400
		}
	}
	return q
}

func (s *Store) analyticsDaily(ctx context.Context, q domain.ModelAnalyticsQuery, where string, args []any) ([]domain.ModelTelemetryDaily, error) {
	start, end := q.StartDay, q.EndDay
	dayExpr := s.analyticsDayExpr()
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT `+dayExpr+` AS day, `+analyticsAggColumns+`
		FROM usage_records u`+where+`
		GROUP BY 1
	`), args...)
	if err != nil {
		return nil, err
	}
	byDay := map[string]analyticsAgg{}
	for rows.Next() {
		var (
			day string
			agg analyticsAgg
		)
		if err := scanAnalyticsAgg(rows, &agg, &day); err != nil {
			_ = rows.Close()
			return nil, err
		}
		byDay[day] = agg
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	out := make([]domain.ModelTelemetryDaily, 0, int(end.Sub(start)/(24*time.Hour))+1)
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		key := day.Format(time.DateOnly)
		agg := byDay[key]
		out = append(out, domain.ModelTelemetryDaily{
			Day:            key,
			Requests:       agg.requests,
			Tokens:         agg.tokens(),
			ChargeMicro:    agg.chargeMicro,
			SuccessRateBPS: analyticsRatioBPS(agg.success, agg.requests),
			AvgLatencyMs:   analyticsAvg(agg.durationMs, agg.requests),
			AvgTTFTMs:      analyticsAvg(agg.ttftMs, agg.ttftSamples),
		})
	}
	return out, nil
}

func (s *Store) analyticsTopModels(ctx context.Context, q domain.ModelAnalyticsQuery, where string, args []any) ([]domain.ModelTelemetryTopModel, error) {
	limit := analyticsLimit(q.TopLimit)
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT u.model_id, `+analyticsAggColumns+`
		FROM usage_records u`+where+`
		GROUP BY u.model_id
		ORDER BY COUNT(*) DESC, COALESCE(SUM(u.charge_micro), 0) DESC, u.model_id ASC
		LIMIT ?
	`), append(append([]any{}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.ModelTelemetryTopModel, 0, limit)
	for rows.Next() {
		var (
			modelID string
			agg     analyticsAgg
		)
		if err := scanAnalyticsAgg(rows, &agg, &modelID); err != nil {
			return nil, err
		}
		out = append(out, domain.ModelTelemetryTopModel{
			ModelID:        modelID,
			Requests:       agg.requests,
			Tokens:         agg.tokens(),
			ChargeMicro:    agg.chargeMicro,
			SuccessRateBPS: analyticsRatioBPS(agg.success, agg.requests),
			AvgLatencyMs:   analyticsAvg(agg.durationMs, agg.requests),
		})
	}
	return out, rows.Err()
}

func (s *Store) analyticsTopUsers(ctx context.Context, q domain.ModelAnalyticsQuery, where string, args []any) ([]domain.ModelTelemetryTopUser, error) {
	limit := analyticsLimit(q.TopLimit)
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT u.user_id, COALESCE(usr.email, ''), COUNT(*),
		       COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.cached_input_tokens), 0),
		       COALESCE(SUM(u.cache_write_tokens), 0), COALESCE(SUM(u.output_tokens), 0),
		       COALESCE(SUM(u.reasoning_tokens), 0), COALESCE(SUM(u.charge_micro), 0)
		FROM usage_records u
		LEFT JOIN users usr ON usr.id = u.user_id`+where+`
		GROUP BY u.user_id, usr.email
		ORDER BY COUNT(*) DESC, COALESCE(SUM(u.charge_micro), 0) DESC, u.user_id ASC
		LIMIT ?
	`), append(append([]any{}, args...), limit)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.ModelTelemetryTopUser, 0, limit)
	for rows.Next() {
		var (
			userID                                      string
			email                                       string
			requests, in, cached, written, outp, reason int64
			charge                                      int64
		)
		if err := rows.Scan(&userID, &email, &requests, &in, &cached, &written, &outp, &reason, &charge); err != nil {
			return nil, err
		}
		out = append(out, domain.ModelTelemetryTopUser{
			UserID:      userID,
			Email:       email,
			Requests:    requests,
			Tokens:      satAddInt64(satAddInt64(satAddInt64(satAddInt64(in, cached), written), outp), reason),
			ChargeMicro: charge,
		})
	}
	return out, rows.Err()
}

// ModelTelemetry aggregates admin technical telemetry from grouped SQL rows; no raw usage records are loaded.
func (s *Store) ModelTelemetry(ctx context.Context, q domain.ModelAnalyticsQuery) (domain.ModelTelemetry, error) {
	q = normalizeAnalyticsQuery(q)
	where, args := s.analyticsWhere(q)
	var total analyticsAgg
	if err := scanAnalyticsAgg(s.db.QueryRowContext(ctx, s.rebind(`
		SELECT `+analyticsAggColumns+`
		FROM usage_records u`+where), args...), &total); err != nil {
		return domain.ModelTelemetry{}, err
	}
	daily, err := s.analyticsDaily(ctx, q, where, args)
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	topModels, err := s.analyticsTopModels(ctx, q, where, args)
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	topUsers, err := s.analyticsTopUsers(ctx, q, where, args)
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	return domain.ModelTelemetry{
		TotalRequests:    total.requests,
		SuccessRateBPS:   analyticsRatioBPS(total.success, total.requests),
		TotalTokens:      total.tokens(),
		CacheReadTokens:  total.cacheRead,
		CacheWriteTokens: total.cacheWrite,
		CacheHitBPS:      analyticsBPSTotal(total.cacheRead, total.inputTokens, total.cacheRead, total.cacheWrite),
		AvgRPM:           analyticsRate(total.requests, 60, q.WindowSeconds),
		AvgTPM:           analyticsRate(total.tokens(), 60, q.WindowSeconds),
		AvgLatencyMs:     analyticsAvg(total.durationMs, total.requests),
		AvgTTFTMs:        analyticsAvg(total.ttftMs, total.ttftSamples),
		AvgTPS:           analyticsRate(total.tokens(), 1000, total.durationMs),
		Daily:            daily,
		TopModels:        topModels,
		TopUsers:         topUsers,
	}, nil
}

// PortalModelAnalytics returns owner-scoped per-model shares and signed cache savings
// based on each model's current retail pricing columns.
func (s *Store) PortalModelAnalytics(ctx context.Context, q domain.ModelAnalyticsQuery) (domain.PortalModelAnalytics, error) {
	uid := strings.TrimSpace(q.UserID)
	if uid == "" {
		return domain.PortalModelAnalytics{Items: []domain.PortalModelShare{}}, nil
	}
	q = normalizeAnalyticsQuery(q)
	where, args := s.analyticsWhere(q)
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT u.model_id,
		       COALESCE(m.input_micro_per_1m, 0),
		       COALESCE(m.cache_read_micro_per_1m, 0),
		       COALESCE(m.cache_write_micro_per_1m, 0),
		       `+analyticsAggColumns+`
		FROM usage_records u
		LEFT JOIN models m ON m.id = u.model_id`+where+`
		GROUP BY u.model_id, m.input_micro_per_1m, m.cache_read_micro_per_1m, m.cache_write_micro_per_1m
		ORDER BY COUNT(*) DESC, COALESCE(SUM(u.charge_micro), 0) DESC,
		         (COALESCE(SUM(u.input_tokens), 0) + COALESCE(SUM(u.cached_input_tokens), 0) +
		          COALESCE(SUM(u.cache_write_tokens), 0) + COALESCE(SUM(u.output_tokens), 0) +
		          COALESCE(SUM(u.reasoning_tokens), 0)) DESC,
		         u.model_id ASC
	`), args...)
	if err != nil {
		return domain.PortalModelAnalytics{}, err
	}
	items := []domain.PortalModelShare{}
	var totalRequests, totalTokens, totalCharge, totalSavings int64
	for rows.Next() {
		var modelID string
		var inputPrice, readPrice, writePrice int64
		var agg analyticsAgg
		if err := scanAnalyticsAgg(rows, &agg, &modelID, &inputPrice, &readPrice, &writePrice); err != nil {
			_ = rows.Close()
			return domain.PortalModelAnalytics{}, err
		}
		tokens := agg.tokens()
		savings := analyticsCacheSavingsMicro(agg.cacheRead, agg.cacheWrite, inputPrice, readPrice, writePrice)
		items = append(items, domain.PortalModelShare{
			ModelID: modelID, Requests: agg.requests, Tokens: tokens, ChargeMicro: agg.chargeMicro,
			CacheReadTokens: agg.cacheRead, CacheWriteTokens: agg.cacheWrite, CacheSavingsMicro: savings,
		})
		totalRequests = satAddInt64(totalRequests, agg.requests)
		totalTokens = satAddInt64(totalTokens, tokens)
		totalCharge = satAddInt64(totalCharge, agg.chargeMicro)
		totalSavings = satAddInt64(totalSavings, savings)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return domain.PortalModelAnalytics{}, err
	}
	_ = rows.Close()
	for i := range items {
		items[i].RequestShareBPS = analyticsRatioBPS(items[i].Requests, totalRequests)
		items[i].TokenShareBPS = analyticsRatioBPS(items[i].Tokens, totalTokens)
		items[i].SpendShareBPS = analyticsRatioBPS(items[i].ChargeMicro, totalCharge)
	}
	return domain.PortalModelAnalytics{Items: items, CacheSavingsMicro: totalSavings}, nil
}

func analyticsAvg(total, count int64) int64 {
	if count <= 0 {
		return 0
	}
	return total / count
}

func analyticsRatioBPS(num, den int64) int64 {
	if den <= 0 {
		return 0
	}
	v := new(big.Int).Mul(big.NewInt(num), big.NewInt(10_000))
	v.Quo(v, big.NewInt(den))
	return clampAnalyticsInt64(v)
}

// analyticsBPSTotal computes part/sum(parts) in basis points using big.Int to avoid int64 overflow.
func analyticsBPSTotal(part int64, parts ...int64) int64 {
	den := new(big.Int)
	for _, p := range parts {
		den.Add(den, big.NewInt(p))
	}
	if den.Sign() <= 0 {
		return 0
	}
	v := new(big.Int).Mul(big.NewInt(part), big.NewInt(10_000))
	v.Quo(v, den)
	return clampAnalyticsInt64(v)
}

func analyticsRate(num, mul, den int64) float64 {
	if num <= 0 || den <= 0 || mul <= 0 {
		return 0
	}
	n := new(big.Int).Mul(big.NewInt(num), big.NewInt(mul))
	f, _ := new(big.Rat).SetFrac(n, big.NewInt(den)).Float64()
	return f
}

// analyticsCacheSavingsMicro compares current normal input price against cache read/write prices.
// Signed: cache pricing above normal input price yields negative savings.
func analyticsCacheSavingsMicro(readTokens, writeTokens, normalPrice, readPrice, writePrice int64) int64 {
	num := new(big.Int)
	addTerm := func(tokens, diff int64) {
		if tokens == 0 || diff == 0 {
			return
		}
		term := new(big.Int).Mul(big.NewInt(tokens), big.NewInt(diff))
		num.Add(num, term)
	}
	addTerm(readTokens, normalPrice-readPrice)
	addTerm(writeTokens, normalPrice-writePrice)
	if num.Sign() == 0 {
		return 0
	}
	num.Quo(num, big.NewInt(1_000_000))
	return clampAnalyticsInt64(num)
}

func clampAnalyticsInt64(v *big.Int) int64 {
	if v.IsInt64() {
		return v.Int64()
	}
	if v.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

func satAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}
