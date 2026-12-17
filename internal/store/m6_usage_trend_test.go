package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func m6TrendUsage(t *testing.T, st *Store, rec domain.UsageRecord) {
	t.Helper()
	if rec.APIKeyID == "" {
		rec.APIKeyID = "key_m6_trend"
	}
	if rec.UserID == "" {
		rec.UserID = "user_m6_trend"
	}
	if rec.ModelID == "" {
		rec.ModelID = "model_m6_trend"
	}
	q := st.rebind(`INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id, protocol, endpoint, is_stream,
		input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
		charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := st.SQLDB().ExecContext(t.Context(), q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID,
		string(rec.Protocol), rec.Endpoint, rec.IsStream,
		rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens, rec.CacheWriteTokens, rec.ReasoningTokens,
		rec.ChargeMicro, rec.TTFTMs, rec.DurationMs, rec.StatusCode, rec.ErrorCode,
		st.nowParam(rec.CreatedAt),
	); err != nil {
		t.Fatalf("insert trend usage %s: %v", rec.RequestID, err)
	}
}

func m6TrendWantInt(t *testing.T, label string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", label, got, want)
	}
}

func m6TrendWantFloat(t *testing.T, label string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func m6TrendWantNilInt(t *testing.T, label string, got *int64) {
	t.Helper()
	if got != nil {
		t.Fatalf("%s = %d, want nil", label, *got)
	}
}

func TestM6StoreUsageTrendMetricsAsyncAndNoSample(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
		rows := []domain.UsageRecord{
			{RequestID: "r_nonstream", CreatedAt: base.Add(10 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
				Endpoint: "/v1/chat/completions", InputTokens: 100, OutputTokens: 40, CachedInputTokens: 20,
				CacheWriteTokens: 10, ChargeMicro: 100000, DurationMs: 1200, StatusCode: 200},
			{RequestID: "r_stream1", CreatedAt: base.Add(20 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
				Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 50, OutputTokens: 60, CachedInputTokens: 30,
				ChargeMicro: 200000, TTFTMs: 500, DurationMs: 3000, StatusCode: 200},
			{RequestID: "r_stream2", CreatedAt: base.Add(30 * time.Minute), Protocol: domain.ProtocolAnthropic,
				Endpoint: "/v1/messages", IsStream: true, InputTokens: 10, OutputTokens: 90, CacheWriteTokens: 5,
				ChargeMicro: 300000, TTFTMs: 300, DurationMs: 2500, StatusCode: 200},
			{RequestID: "r_bad_tps", CreatedAt: base.Add(40 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
				Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 5, OutputTokens: 500,
				ChargeMicro: 1000, TTFTMs: 400, DurationMs: 400, StatusCode: 200},
			{RequestID: "r_sync_error", CreatedAt: base.Add(45 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
				Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 7, OutputTokens: 500,
				ChargeMicro: 5000, TTFTMs: 100, DurationMs: 9999, StatusCode: 503, ErrorCode: "upstream_error"},
			{RequestID: "r_async_proto", CreatedAt: base.Add(15 * time.Minute), Protocol: domain.ProtocolType("multimodal_video"),
				Endpoint: "/v1/videos", ChargeMicro: 1000000, DurationMs: 11521798, StatusCode: 200},
			{RequestID: "r_async_legacy", CreatedAt: base.Add(25 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
				Endpoint: "/v1/videos", InputTokens: 2, OutputTokens: 3, ChargeMicro: 500, DurationMs: 500000, StatusCode: 200},
			{RequestID: "r_async_fail", CreatedAt: base.Add(35 * time.Minute), Protocol: domain.ProtocolType("multimodal_image"),
				Endpoint: "/v1/images/generations", InputTokens: 1, OutputTokens: 2, ChargeMicro: 300, DurationMs: 7000,
				StatusCode: 500, ErrorCode: "plugin_error"},
		}
		for _, rec := range rows {
			m6TrendUsage(t, st, rec)
		}

		trend, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: base, Until: base.Add(time.Hour), Bucket: domain.UsageTrendBucketHour,
		})
		if err != nil {
			t.Fatalf("UsageTrend: %v", err)
		}
		if trend.From != "2026-12-17T10:00:00Z" || trend.Until != "2026-12-17T11:00:00Z" || trend.Bucket != "hour" {
			t.Fatalf("trend window mismatch: %+v", trend)
		}
		m := trend.Summary
		if m.Requests != 8 || m.Errors != 2 || m.InputTokens != 175 || m.OutputTokens != 1195 ||
			m.ChargeMicro != 1_606_800 || m.CacheReadTokens != 50 || m.CacheWriteTokens != 15 ||
			m.DurationSamples != 4 || m.TTFTSamples != 3 || m.OutputTPSSamples != 2 ||
			m.AsyncRequests != 3 || m.AsyncErrors != 1 {
			t.Fatalf("trend summary counts mismatch: %+v", m)
		}
		m6TrendWantInt(t, "cache_hit_bps", m.CacheHitBPS, 2083)
		m6TrendWantInt(t, "duration_p50_ms", m.DurationP50Ms, 1200)
		m6TrendWantInt(t, "duration_p95_ms", m.DurationP95Ms, 3000)
		m6TrendWantInt(t, "ttft_p50_ms", m.TTFTP50Ms, 400)
		m6TrendWantInt(t, "ttft_p95_ms", m.TTFTP95Ms, 500)
		m6TrendWantFloat(t, "output_tps", m.OutputTPS, 150000.0/4700.0)
		m6TrendWantInt(t, "async_duration_p95_ms", m.AsyncDurationP95Ms, 11521798)
		if len(trend.Buckets) != 1 || !reflect.DeepEqual(trend.Buckets[0].UsageMetrics, m) {
			t.Fatalf("single bucket mismatch: %+v", trend.Buckets)
		}
		if trend.Buckets[0].Start != trend.From || trend.Buckets[0].End != trend.Until {
			t.Fatalf("bucket bounds mismatch: %+v", trend.Buckets[0])
		}

		// No samples: counts are zero, ratios and timing gaps are null, buckets still filled.
		empty, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Until: time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC), Bucket: "hour",
		})
		if err != nil {
			t.Fatalf("UsageTrend empty: %v", err)
		}
		em := empty.Summary
		if em.Requests != 0 || em.Errors != 0 || em.InputTokens != 0 || em.OutputTokens != 0 ||
			em.ChargeMicro != 0 || em.CacheReadTokens != 0 || em.CacheWriteTokens != 0 ||
			em.DurationSamples != 0 || em.TTFTSamples != 0 || em.OutputTPSSamples != 0 ||
			em.AsyncRequests != 0 || em.AsyncErrors != 0 {
			t.Fatalf("empty summary counts mismatch: %+v", em)
		}
		m6TrendWantNilInt(t, "empty cache_hit_bps", em.CacheHitBPS)
		m6TrendWantNilInt(t, "empty duration_p50_ms", em.DurationP50Ms)
		m6TrendWantNilInt(t, "empty duration_p95_ms", em.DurationP95Ms)
		m6TrendWantNilInt(t, "empty ttft_p50_ms", em.TTFTP50Ms)
		m6TrendWantNilInt(t, "empty ttft_p95_ms", em.TTFTP95Ms)
		m6TrendWantNilInt(t, "empty async_duration_p95_ms", em.AsyncDurationP95Ms)
		if em.OutputTPS != nil {
			t.Fatalf("empty output_tps = %v, want nil", *em.OutputTPS)
		}
		if len(empty.Buckets) != 1 || empty.Buckets[0].Start != "2026-01-01T00:00:00Z" ||
			empty.Buckets[0].End != "2026-01-01T01:00:00Z" || !reflect.DeepEqual(empty.Buckets[0].UsageMetrics, em) {
			t.Fatalf("empty bucket mismatch: %+v", empty.Buckets)
		}

		// Clipped start/end fill empty buckets and partition the requested window.
		clipped, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: base.Add(20 * time.Minute), Until: base.Add(2*time.Hour + 10*time.Minute), Bucket: "hour",
		})
		if err != nil {
			t.Fatalf("UsageTrend clipped: %v", err)
		}
		if len(clipped.Buckets) != 3 || clipped.Buckets[0].Requests != 6 ||
			clipped.Buckets[1].Requests != 0 || clipped.Buckets[2].Requests != 0 {
			t.Fatalf("clipped buckets mismatch: %+v", clipped.Buckets)
		}
		if clipped.Buckets[0].Start != "2026-12-17T10:20:00Z" || clipped.Buckets[0].End != "2026-12-17T11:00:00Z" ||
			clipped.Buckets[1].Start != "2026-12-17T11:00:00Z" || clipped.Buckets[1].End != "2026-12-17T12:00:00Z" ||
			clipped.Buckets[2].Start != "2026-12-17T12:00:00Z" || clipped.Buckets[2].End != "2026-12-17T12:10:00Z" {
			t.Fatalf("clipped bucket bounds mismatch: %+v", clipped.Buckets)
		}
		if clipped.Summary.Requests != 6 || clipped.Summary.ChargeMicro != 506_800 ||
			clipped.Buckets[1].CacheHitBPS != nil || clipped.Buckets[1].DurationP50Ms != nil || clipped.Buckets[1].OutputTPS != nil {
			t.Fatalf("clipped summary/empty bucket mismatch: %+v", clipped)
		}

		// Activity without cache tokens keeps a real zero cache hit ratio; no stream samples -> null TPS.
		nocacheAt := base.Add(5 * time.Hour)
		m6TrendUsage(t, st, domain.UsageRecord{
			RequestID: "r_nocache", CreatedAt: nocacheAt, Protocol: domain.ProtocolOpenAIChat,
			Endpoint: "/v1/chat/completions", InputTokens: 10, ChargeMicro: 0, DurationMs: 100, StatusCode: 200,
		})
		nocache, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: nocacheAt, Until: nocacheAt.Add(time.Hour), Bucket: "hour",
		})
		if err != nil {
			t.Fatalf("UsageTrend nocache: %v", err)
		}
		m6TrendWantInt(t, "zero cache_hit_bps", nocache.Summary.CacheHitBPS, 0)
		m6TrendWantInt(t, "nocache duration_p50_ms", nocache.Summary.DurationP50Ms, 100)
		m6TrendWantInt(t, "nocache duration_p95_ms", nocache.Summary.DurationP95Ms, 100)
		if nocache.Summary.DurationSamples != 1 || nocache.Summary.TTFTSamples != 0 ||
			nocache.Summary.OutputTPSSamples != 0 || nocache.Summary.OutputTPS != nil ||
			nocache.Summary.TTFTP50Ms != nil || nocache.Summary.AsyncDurationP95Ms != nil {
			t.Fatalf("nocache metrics mismatch: %+v", nocache.Summary)
		}
	})
}

func TestM6StoreUsageTrendExactHourBoundaries(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		base := time.Date(2026, 5, 10, 10, 0, 0, 0, time.UTC)
		rows := []domain.UsageRecord{
			{RequestID: "b_zero_from", CreatedAt: base},
			{RequestID: "b_frac_from", CreatedAt: base.Add(500 * time.Millisecond)},
			{RequestID: "b_frac_before_until", CreatedAt: base.Add(time.Hour - 500*time.Millisecond)},
			{RequestID: "b_zero_until", CreatedAt: base.Add(time.Hour)},
			{RequestID: "b_frac_after_until", CreatedAt: base.Add(time.Hour + 500*time.Millisecond)},
		}
		for i, rec := range rows {
			rec.Protocol = domain.ProtocolOpenAIChat
			rec.Endpoint = "/v1/chat/completions"
			rec.StatusCode = 200
			rec.InputTokens = int64(1 << i)
			rec.ChargeMicro = int64(1 << i)
			rec.DurationMs = 100 * (i + 1)
			m6TrendUsage(t, st, rec)
		}
		trend, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{From: base, Until: base.Add(time.Hour), Bucket: "hour"})
		if err != nil {
			t.Fatalf("UsageTrend exact hour: %v", err)
		}
		if trend.From != "2026-05-10T10:00:00Z" || trend.Until != "2026-05-10T11:00:00Z" ||
			trend.Summary.Requests != 3 || trend.Summary.InputTokens != 7 || trend.Summary.ChargeMicro != 7 ||
			trend.Summary.DurationSamples != 3 || len(trend.Buckets) != 1 ||
			trend.Buckets[0].Start != trend.From || trend.Buckets[0].End != trend.Until {
			t.Fatalf("exact-hour boundary mismatch: %+v", trend)
		}
		m6TrendWantInt(t, "exact p50", trend.Summary.DurationP50Ms, 200)
		m6TrendWantInt(t, "exact p95", trend.Summary.DurationP95Ms, 300)

		frac, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: base.Add(500 * time.Millisecond), Until: base.Add(time.Hour + 500*time.Millisecond), Bucket: "hour",
		})
		if err != nil {
			t.Fatalf("UsageTrend fractional bounds: %v", err)
		}
		if frac.From != "2026-05-10T10:00:00.5Z" || frac.Until != "2026-05-10T11:00:00.5Z" ||
			frac.Summary.Requests != 3 || frac.Summary.InputTokens != 14 || frac.Summary.ChargeMicro != 14 ||
			len(frac.Buckets) != 2 || frac.Buckets[0].Requests != 2 || frac.Buckets[1].Requests != 1 {
			t.Fatalf("fractional boundary mismatch: %+v", frac)
		}
		if frac.Buckets[0].Start != frac.From || frac.Buckets[0].End != "2026-05-10T11:00:00Z" ||
			frac.Buckets[1].Start != "2026-05-10T11:00:00Z" || frac.Buckets[1].End != frac.Until {
			t.Fatalf("fractional bucket bounds mismatch: %+v", frac.Buckets)
		}
		m6TrendWantInt(t, "frac p50", frac.Summary.DurationP50Ms, 300)
		m6TrendWantInt(t, "frac p95", frac.Summary.DurationP95Ms, 400)

		day, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From:  time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC),
			Until: time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC), Bucket: "day",
		})
		if err != nil {
			t.Fatalf("UsageTrend day: %v", err)
		}
		if day.Summary.Requests != 5 || len(day.Buckets) != 1 || day.Buckets[0].Start != "2026-05-10T00:00:00Z" ||
			day.Buckets[0].End != "2026-05-11T00:00:00Z" || day.Buckets[0].Requests != 5 {
			t.Fatalf("day bucket mismatch: %+v", day)
		}
	})
}

func TestM6StoreUsageTrendLatencyEligibilityNon2xxAndEmptyStream(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		base := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC)
		m6TrendUsage(t, st, domain.UsageRecord{
			RequestID: "e_non2xx", CreatedAt: base.Add(time.Minute), Protocol: domain.ProtocolOpenAIChat,
			Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 7, OutputTokens: 9,
			ChargeMicro: 70, TTFTMs: 50, DurationMs: 5000, StatusCode: 302,
		})
		m6TrendUsage(t, st, domain.UsageRecord{
			RequestID: "e_error_code", CreatedAt: base.Add(2 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
			Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 3, OutputTokens: 4,
			ChargeMicro: 30, TTFTMs: 20, DurationMs: 7000, StatusCode: 200, ErrorCode: "partial",
		})
		m6TrendUsage(t, st, domain.UsageRecord{
			RequestID: "e_empty_stream", CreatedAt: base.Add(3 * time.Minute), Protocol: domain.ProtocolOpenAIChat,
			Endpoint: "/v1/chat/completions", IsStream: true, InputTokens: 5, OutputTokens: 0,
			ChargeMicro: 50, TTFTMs: 100, DurationMs: 1000, StatusCode: 200,
		})
		got, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{From: base, Until: base.Add(time.Hour), Bucket: "hour"})
		if err != nil {
			t.Fatalf("UsageTrend eligibility: %v", err)
		}
		m := got.Summary
		if m.Requests != 3 || m.Errors != 1 || m.InputTokens != 15 || m.OutputTokens != 13 ||
			m.ChargeMicro != 150 || m.DurationSamples != 1 || m.TTFTSamples != 1 ||
			m.OutputTPSSamples != 0 || m.AsyncRequests != 0 || m.AsyncErrors != 0 {
			t.Fatalf("eligibility summary mismatch: %+v", m)
		}
		m6TrendWantInt(t, "eligibility duration_p50_ms", m.DurationP50Ms, 1000)
		m6TrendWantInt(t, "eligibility duration_p95_ms", m.DurationP95Ms, 1000)
		m6TrendWantInt(t, "eligibility ttft_p50_ms", m.TTFTP50Ms, 100)
		m6TrendWantInt(t, "eligibility ttft_p95_ms", m.TTFTP95Ms, 100)
		if m.OutputTPS != nil || m.AsyncDurationP95Ms != nil {
			t.Fatalf("empty stream output_tps = %v async_p95=%v, want nil", m.OutputTPS, m.AsyncDurationP95Ms)
		}
	})
}

func TestM6StoreUsageTrendSnapshotConsistencyUnderWrites(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		ctx := t.Context()
		base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
		hour := base.Add(time.Hour)
		for i := range 3 {
			m6TrendUsage(t, st, domain.UsageRecord{
				RequestID: fmt.Sprintf("snap_seed_%d", i), UserID: "u_snap", APIKeyID: "k_snap", ModelID: "m_snap",
				Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
				CreatedAt: base.Add(time.Duration(i+1) * time.Minute), InputTokens: 10, OutputTokens: 5,
				CachedInputTokens: 2, CacheWriteTokens: 1, ChargeMicro: 100, DurationMs: 1000, TTFTMs: 100,
				IsStream: true, StatusCode: 200,
			})
		}
		insertSQL := st.rebind(`INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id, protocol, endpoint, is_stream,
			input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
			charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		stop := make(chan struct{})
		var wg sync.WaitGroup
		var writeErr error
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				_, err := st.SQLDB().ExecContext(ctx, insertSQL,
					fmt.Sprintf("snap_live_%d", i), "u_snap", "k_snap", "m_snap",
					string(domain.ProtocolOpenAIChat), "/v1/chat/completions", true,
					10, 5, 2, 1, 0, 100, 100, 1000, 200, "",
					st.nowParam(base.Add(30*time.Minute)))
				if err != nil {
					writeErr = err
					return
				}
				runtime.Gosched()
			}
		}()
		defer func() {
			close(stop)
			wg.Wait()
			if writeErr != nil {
				t.Errorf("snapshot writer: %v", writeErr)
			}
		}()

		trendQ := domain.UsageTrendQuery{UserID: "u_snap", From: base, Until: hour, Bucket: "hour"}
		telQ := domain.ModelAnalyticsQuery{
			Since: base, Until: hour, StartDay: base, EndDay: base,
			Days: 1, WindowSeconds: 3600, TopLimit: 10, Bucket: "hour",
		}
		for i := range 20 {
			trend, err := st.UsageTrend(ctx, trendQ)
			if err != nil {
				t.Fatalf("iteration %d UsageTrend: %v", i, err)
			}
			if len(trend.Buckets) != 1 || trend.Summary.Requests < 3 ||
				!reflect.DeepEqual(trend.Summary, trend.Buckets[0].UsageMetrics) {
				t.Fatalf("iteration %d trend snapshot mismatch: %+v", i, trend)
			}
			tel, err := st.ModelTelemetry(ctx, telQ)
			if err != nil {
				t.Fatalf("iteration %d ModelTelemetry: %v", i, err)
			}
			if tel.Trend == nil || len(tel.Trend.Buckets) != 1 ||
				tel.TotalRequests != tel.Trend.Summary.Requests ||
				tel.CacheReadTokens != tel.Trend.Summary.CacheReadTokens ||
				tel.CacheWriteTokens != tel.Trend.Summary.CacheWriteTokens ||
				!reflect.DeepEqual(tel.Trend.Summary, tel.Trend.Buckets[0].UsageMetrics) ||
				len(tel.Daily) != 1 || tel.Daily[0].Requests != tel.TotalRequests ||
				len(tel.TopModels) != 1 || tel.TopModels[0].Requests != tel.TotalRequests {
				t.Fatalf("iteration %d telemetry snapshot mismatch: %+v", i, tel)
			}
		}
	})
}

func TestM6StoreUsageTrendValidationFiltersAndCaps(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		base := time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)
		for _, q := range []domain.UsageTrendQuery{
			{From: base, Until: base.Add(time.Hour), Bucket: "week"},
			{From: base, Until: base, Bucket: "hour"},
			{From: base.Add(time.Hour), Until: base, Bucket: "day"},
			{From: base, Until: base.Add(168*time.Hour + time.Second), Bucket: "hour"},
			{From: base, Until: base.Add(time.Duration(365)*24*time.Hour + time.Second), Bucket: "day"},
		} {
			if _, err := st.UsageTrend(t.Context(), q); !errors.Is(err, domain.ErrInvalidConfig) {
				t.Fatalf("UsageTrend(%+v) err = %v, want ErrInvalidConfig", q, err)
			}
		}
		hourCap, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: base, Until: base.Add(time.Duration(domain.UsageTrendMaxHours) * time.Hour), Bucket: "hour",
		})
		if err != nil || len(hourCap.Buckets) != 169 {
			t.Fatalf("hour cap buckets=%d err=%v, want 169", len(hourCap.Buckets), err)
		}
		dayCap, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{
			From: base, Until: base.Add(time.Duration(domain.UsageTrendMaxDays) * 24 * time.Hour), Bucket: "day",
		})
		if err != nil || len(dayCap.Buckets) != 366 {
			t.Fatalf("day cap buckets=%d err=%v, want 366", len(dayCap.Buckets), err)
		}

		m6TrendUsage(t, st, domain.UsageRecord{RequestID: "f1", UserID: "u1", ModelID: "m1", APIKeyID: "k1", CreatedAt: base, StatusCode: 200, Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions"})
		m6TrendUsage(t, st, domain.UsageRecord{RequestID: "f2", UserID: "u1", ModelID: "m1", APIKeyID: "k1", CreatedAt: base.Add(time.Minute), StatusCode: 500, ErrorCode: "err", Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions"})
		m6TrendUsage(t, st, domain.UsageRecord{RequestID: "f3", UserID: "u1", ModelID: "m2", APIKeyID: "k2", CreatedAt: base.Add(2 * time.Minute), StatusCode: 200, Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions"})
		m6TrendUsage(t, st, domain.UsageRecord{RequestID: "f4", UserID: "u2", ModelID: "m1", APIKeyID: "k1", CreatedAt: base.Add(3 * time.Minute), StatusCode: 200, Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions"})
		window := domain.UsageTrendQuery{UserID: "u1", From: base, Until: base.Add(time.Hour), Bucket: "hour"}
		check := func(label string, q domain.UsageTrendQuery, wantReq, wantErr int64) {
			t.Helper()
			got, err := st.UsageTrend(t.Context(), q)
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			if got.Summary.Requests != wantReq || got.Summary.Errors != wantErr {
				t.Fatalf("%s requests/errors = %d/%d, want %d/%d", label, got.Summary.Requests, got.Summary.Errors, wantReq, wantErr)
			}
		}
		check("user scope", window, 3, 1)
		q := window
		q.ModelID = "m1"
		check("model filter", q, 2, 1)
		q = window
		q.APIKeyID = "k1"
		check("key filter", q, 2, 1)
		q = window
		q.Status = "ok"
		check("status ok", q, 2, 0)
		q = window
		q.Status = "error"
		check("status error", q, 1, 1)
		q = window
		q.Status = "bogus"
		if _, err := st.UsageTrend(t.Context(), q); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("invalid status err = %v", err)
		}
		none, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{UserID: "nobody", From: base, Until: base.Add(time.Hour), Bucket: "hour"})
		if err != nil || none.Summary.Requests != 0 || len(none.Buckets) != 2 || none.Summary.CacheHitBPS != nil {
			t.Fatalf("empty user trend mismatch: %+v err=%v", none, err)
		}
	})
}

func TestM6StoreUsageTrendDetectsAsyncTaskExistence(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		ctx := context.Background()
		base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
		user, err := st.CreateUser(ctx, domain.User{Email: "trend-async@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active", BalanceMicro: 50_000_000})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, KeyHash: "m6-trend-async-hash", KeyPrefix: "sk-trend", Name: "trend"})
		if err != nil {
			t.Fatalf("create key: %v", err)
		}
		provider, err := st.CreateProvider(ctx, domain.Provider{Name: "Trend Provider", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://trend.example.test", APIKey: "sk-trend", Enabled: true})
		if err != nil {
			t.Fatalf("create provider: %v", err)
		}
		modelID := "m6_trend_async_model"
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: modelID, DisplayName: "Trend Model", Modality: domain.ModalityImage, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 100_000, MinHoldMicro: 100_000, VisibleInStorefront: true, Enabled: true,
		}); err != nil {
			t.Fatalf("upsert model: %v", err)
		}
		route, err := st.CreateRoute(ctx, domain.ModelRoute{
			ModelID: modelID, ProviderID: provider.ID, UpstreamModel: "up", Enabled: true,
			CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100000}]}]}`,
		})
		if err != nil {
			t.Fatalf("create route: %v", err)
		}
		task, _, err := st.AdmitAsyncTask(ctx, AdmitTaskRequest{
			Task: domain.AsyncTask{
				ID: "m6_trend_async_task", UserID: user.ID, APIKeyID: key.ID, ModelID: modelID,
				ProviderID: provider.ID, RouteID: route.ID, Modality: domain.ModalityImage,
				Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"trend"}`, ResultJSON: "{}",
				TimeoutAt: base.Add(10 * time.Minute),
			},
			Hold: HoldRequest{
				RequestID: "m6_trend_async_req", UserID: user.ID, APIKeyID: key.ID, ModelID: modelID,
				HoldMicro: 100_000, ForceWallet: true, Now: base,
			},
			MaxAsyncTasks: 10,
		})
		if err != nil {
			t.Fatalf("admit async task: %v", err)
		}
		m6TrendUsage(t, st, domain.UsageRecord{
			RequestID: task.RequestID, UserID: user.ID, APIKeyID: key.ID, ModelID: modelID,
			Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
			CreatedAt: base.Add(10 * time.Minute), DurationMs: 4321, StatusCode: 200,
		})
		trend, err := st.UsageTrend(t.Context(), domain.UsageTrendQuery{From: base, Until: base.Add(time.Hour), Bucket: "hour"})
		if err != nil {
			t.Fatalf("UsageTrend async existence: %v", err)
		}
		m := trend.Summary
		if m.Requests != 1 || m.AsyncRequests != 1 || m.AsyncErrors != 0 || m.DurationSamples != 0 ||
			m.TTFTSamples != 0 || m.OutputTPSSamples != 0 || m.AsyncDurationP95Ms == nil || *m.AsyncDurationP95Ms != 4321 {
			t.Fatalf("async task existence detection mismatch: %+v", m)
		}
	})
}
