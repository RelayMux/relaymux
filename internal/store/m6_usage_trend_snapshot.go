package store

import (
	"context"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ModelTelemetry aggregates admin technical telemetry from grouped SQL rows; no raw usage records are loaded.
// Opt-in trend requests validate first and read legacy totals/daily/ranks plus trend in one snapshot.
func (s *Store) ModelTelemetry(ctx context.Context, q domain.ModelAnalyticsQuery) (domain.ModelTelemetry, error) {
	q = normalizeAnalyticsQuery(q)
	where, args := s.analyticsWhere(q)
	if strings.TrimSpace(q.Bucket) == "" {
		return s.modelTelemetryWithQueryer(ctx, s.db, q, where, args)
	}
	trendQ, trendWhere, trendArgs, trendBucketExpr, err := s.prepareUsageTrend(domain.UsageTrendQuery{
		From: q.Since, Until: q.Until, Bucket: q.Bucket,
	})
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	var telemetry domain.ModelTelemetry
	err = s.withReadSnapshot(ctx, func(qr sqlQueryer) error {
		var err error
		telemetry, err = s.modelTelemetryWithQueryer(ctx, qr, q, where, args)
		if err != nil {
			return err
		}
		trend, err := s.usageTrendFromSnapshot(ctx, qr, trendQ, trendWhere, trendArgs, trendBucketExpr)
		if err != nil {
			return err
		}
		telemetry.Trend = &trend
		return nil
	})
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	return telemetry, nil
}

func (s *Store) modelTelemetryWithQueryer(ctx context.Context, qr sqlQueryer, q domain.ModelAnalyticsQuery, where string, args []any) (domain.ModelTelemetry, error) {
	var total analyticsAgg
	if err := scanAnalyticsAgg(qr.QueryRowContext(ctx, s.rebind(`
		SELECT `+analyticsAggColumns+`
		FROM usage_records u`+where), args...), &total); err != nil {
		return domain.ModelTelemetry{}, err
	}
	daily, err := s.analyticsDaily(ctx, qr, q, where, args)
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	topModels, err := s.analyticsTopModels(ctx, qr, q, where, args)
	if err != nil {
		return domain.ModelTelemetry{}, err
	}
	topUsers, err := s.analyticsTopUsers(ctx, qr, q, where, args)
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
