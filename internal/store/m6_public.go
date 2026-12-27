package store

import (
	"context"
	"database/sql"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/RelayMux/relaymux/internal/domain"
)

func normalizeConsoleLink(link string) string {
	return strings.TrimFunc(link, func(r rune) bool { return unicode.IsSpace(r) && !unicode.IsControl(r) })
}

func normalizeConsoleFooterLinks(links domain.FooterLinksConfig) *domain.FooterLinksConfig {
	links.TermsURL = normalizeConsoleLink(links.TermsURL)
	links.PrivacyURL = normalizeConsoleLink(links.PrivacyURL)
	links.SupportURL = normalizeConsoleLink(links.SupportURL)
	links.CommunityURL = normalizeConsoleLink(links.CommunityURL)
	if links == (domain.FooterLinksConfig{}) {
		return nil
	}
	return &links
}

const (
	publicMetricsHourBuckets = 24
	// consoleConfigAdvisoryLockKey is a fixed 64-bit PostgreSQL transaction
	// advisory lock key scoped to settings['console_config'] merges.
	consoleConfigAdvisoryLockKey int64 = 0x524D3673636F6E66
)

// lockConsoleConfigTx serializes console_config read-merge-write transactions.
// PostgreSQL uses a transaction-scoped advisory lock that is acquired even when
// the settings row does not exist yet; SQLite writers already serialize on its
// single connection. The lock is released automatically on commit/rollback.
func (s *Store) lockConsoleConfigTx(ctx context.Context, tx *sql.Tx) error {
	if s.driver != DriverPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, consoleConfigAdvisoryLockKey)
	return err
}

type publicMetricAggregate struct {
	samples         int64
	successes       int64
	durationSumMs   int64
	outputTokenSum  int64
	bucketSamples   [publicMetricsHourBuckets]int64
	bucketSuccesses [publicMetricsHourBuckets]int64
}

// ListPublicModelMetrics aggregates anonymized rolling-24h health metrics for
// every enabled storefront-visible model. Aggregation happens in SQL and is
// portable across SQLite and PostgreSQL; models without samples return nulls.
func (s *Store) ListPublicModelMetrics(ctx context.Context, now time.Time) ([]domain.PublicModelMetrics, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	trueLit := "1"
	if s.driver == DriverPostgres {
		trueLit = "TRUE"
	}

	modelRows, err := s.db.QueryContext(ctx, `
		SELECT id FROM models
		WHERE enabled = `+trueLit+` AND visible_in_storefront = `+trueLit+`
		ORDER BY sort_order ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	modelIDs := []string{}
	for modelRows.Next() {
		var id string
		if err := modelRows.Scan(&id); err != nil {
			_ = modelRows.Close()
			return nil, err
		}
		modelIDs = append(modelIDs, id)
	}
	if err := modelRows.Err(); err != nil {
		_ = modelRows.Close()
		return nil, err
	}
	if err := modelRows.Close(); err != nil {
		return nil, err
	}
	if len(modelIDs) == 0 {
		return []domain.PublicModelMetrics{}, nil
	}

	windowStart := now.Add(-publicMetricsHourBuckets * time.Hour)
	filterClause, filterArgs := publicAvailabilitySQLFilter("u")
	successSQL := publicAvailabilitySuccessSQL("u")
	var aggSQL strings.Builder
	aggSQL.WriteString(`
		SELECT u.model_id,
		       COALESCE(CAST(COUNT(*) AS BIGINT), 0),
		       COALESCE(CAST(SUM(CASE WHEN ` + successSQL + ` THEN 1 ELSE 0 END) AS BIGINT), 0),
		       COALESCE(CAST(SUM(u.duration_ms) AS BIGINT), 0),
		       COALESCE(CAST(SUM(u.output_tokens + u.reasoning_tokens) AS BIGINT), 0)`)
	args := make([]any, 0, publicMetricsHourBuckets*4+2+len(filterArgs))
	for i := 0; i < publicMetricsHourBuckets; i++ {
		lower := windowStart.Add(time.Duration(i) * time.Hour)
		upper := lower.Add(time.Hour)
		aggSQL.WriteString(`,
		       COALESCE(CAST(SUM(CASE WHEN u.created_at >= ? AND u.created_at < ? THEN 1 ELSE 0 END) AS BIGINT), 0),
		       COALESCE(CAST(SUM(CASE WHEN u.created_at >= ? AND u.created_at < ? AND ` + successSQL + ` THEN 1 ELSE 0 END) AS BIGINT), 0)`)
		loParam, hiParam := s.nowParam(lower), s.nowParam(upper)
		args = append(args, loParam, hiParam, loParam, hiParam)
	}
	aggSQL.WriteString(`
		FROM usage_records u
		JOIN models m ON m.id = u.model_id
		WHERE m.enabled = ` + trueLit + ` AND m.visible_in_storefront = ` + trueLit + `
		  AND u.created_at >= ? AND u.created_at < ?
		  AND ` + filterClause + `
		GROUP BY u.model_id`)
	args = append(args, s.nowParam(windowStart), s.nowParam(now))
	args = append(args, filterArgs...)

	rows, err := s.db.QueryContext(ctx, s.rebind(aggSQL.String()), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	aggregates := make(map[string]publicMetricAggregate, len(modelIDs))
	for rows.Next() {
		var (
			modelID string
			agg     publicMetricAggregate
		)
		dest := make([]any, 0, 5+publicMetricsHourBuckets*2)
		dest = append(dest, &modelID, &agg.samples, &agg.successes, &agg.durationSumMs, &agg.outputTokenSum)
		for i := 0; i < publicMetricsHourBuckets; i++ {
			dest = append(dest, &agg.bucketSamples[i], &agg.bucketSuccesses[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		aggregates[modelID] = agg
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]domain.PublicModelMetrics, 0, len(modelIDs))
	for _, id := range modelIDs {
		item := domain.PublicModelMetrics{
			ID:           id,
			Sparkline24h: make([]*int64, publicMetricsHourBuckets),
		}
		agg, ok := aggregates[id]
		if ok && agg.samples > 0 {
			successRate := agg.successes * 10_000 / agg.samples
			item.SuccessRateBPS = &successRate
			avgLatency := agg.durationSumMs / agg.samples
			item.AvgLatencyMs = &avgLatency
			avgTPS := 0.0
			if agg.durationSumMs > 0 {
				avgTPS = math.Round((float64(agg.outputTokenSum)*1000/float64(agg.durationSumMs))*100) / 100
			}
			item.AvgTPS = &avgTPS
			for i := 0; i < publicMetricsHourBuckets; i++ {
				if agg.bucketSamples[i] <= 0 {
					continue
				}
				bucketRate := agg.bucketSuccesses[i] * 10_000 / agg.bucketSamples[i]
				item.Sparkline24h[i] = &bucketRate
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func normalizeConsoleFAQItems(src []domain.FAQItem) []domain.FAQItem {
	out := make([]domain.FAQItem, 0, len(src))
	for _, item := range src {
		out = append(out, domain.FAQItem{
			Question: strings.TrimSpace(item.Question),
			Answer:   strings.TrimSpace(item.Answer),
		})
	}
	return out
}

func normalizeConsoleGatewayEndpoints(src []domain.GatewayEndpoint) []domain.GatewayEndpoint {
	out := make([]domain.GatewayEndpoint, 0, len(src))
	for _, ep := range src {
		out = append(out, domain.GatewayEndpoint{
			Name:        strings.TrimSpace(ep.Name),
			Description: strings.TrimSpace(ep.Description),
			URL:         strings.TrimSpace(ep.URL),
		})
	}
	return out
}
