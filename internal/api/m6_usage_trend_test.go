package api

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func m6TrendInsertUsage(t *testing.T, st *store.Store, rec domain.UsageRecord) {
	t.Helper()
	if rec.APIKeyID == "" {
		rec.APIKeyID = "key_m6_trend_api"
	}
	if rec.Protocol == "" {
		rec.Protocol = domain.ProtocolOpenAIChat
	}
	if rec.Endpoint == "" {
		rec.Endpoint = "/v1/chat/completions"
	}
	q := `INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id, protocol, endpoint, is_stream,
		input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
		charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := st.SQLDB().ExecContext(t.Context(), q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID, string(rec.Protocol), rec.Endpoint, rec.IsStream,
		rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens, rec.CacheWriteTokens, rec.ReasoningTokens,
		rec.ChargeMicro, rec.TTFTMs, rec.DurationMs, rec.StatusCode, rec.ErrorCode,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	); err != nil {
		t.Fatalf("insert api trend usage %s: %v", rec.RequestID, err)
	}
}

func m6TrendRangeQuery(from, until time.Time, bucket string, kv ...string) string {
	v := url.Values{}
	v.Set("from", from.UTC().Format(time.RFC3339Nano))
	v.Set("until", until.UTC().Format(time.RFC3339Nano))
	if bucket != "" {
		v.Set("bucket", bucket)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

func m6TrendAPIInt(t *testing.T, label string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %d", label, got, want)
	}
}

func m6TrendAPIFloat(t *testing.T, label string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func m6TrendAssertMetricKeys(t *testing.T, label string, raw map[string]any) {
	t.Helper()
	m6AssertKeys(t, label, raw,
		"requests", "errors", "input_tokens", "output_tokens", "charge_micro",
		"cache_read_tokens", "cache_write_tokens", "cache_hit_bps",
		"duration_p50_ms", "duration_p95_ms", "duration_samples",
		"ttft_p50_ms", "ttft_p95_ms", "ttft_samples",
		"output_tps", "output_tps_samples",
		"async_requests", "async_errors", "async_duration_p95_ms",
	)
}

func TestM6UsageTrendAdminOptInExactWindowAndDrilldown(t *testing.T) {
	srv, st := openM6APITestServer(t)
	_, adminTok, _ := m6APIUser(t, srv, "m6-trend-admin@example.test", domain.RoleAdmin)
	alice, _, _ := m6APIUser(t, srv, "m6-trend-alice@example.test", domain.RoleUser)
	bob, _, _ := m6APIUser(t, srv, "m6-trend-bob@example.test", domain.RoleUser)
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	hour := base.Add(time.Hour)
	rows := []domain.UsageRecord{
		{RequestID: "a1", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base.Add(10 * time.Minute),
			IsStream: true, InputTokens: 100, OutputTokens: 50, CachedInputTokens: 20, CacheWriteTokens: 10,
			ChargeMicro: 100000, TTFTMs: 400, DurationMs: 2000, StatusCode: 200},
		{RequestID: "a2", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base.Add(20 * time.Minute),
			InputTokens: 50, OutputTokens: 10, ChargeMicro: 50000, DurationMs: 1000, StatusCode: 200},
		{RequestID: "a3", UserID: alice.ID, APIKeyID: "ka2", ModelID: "m2", CreatedAt: base.Add(30 * time.Minute),
			InputTokens: 10, OutputTokens: 5, ChargeMicro: 5000, DurationMs: 9000, StatusCode: 500, ErrorCode: "upstream_error"},
		{RequestID: "a4", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base.Add(40 * time.Minute),
			Protocol: domain.ProtocolType("multimodal_video"), Endpoint: "/v1/videos",
			ChargeMicro: 900000, DurationMs: 11521798, StatusCode: 200},
		{RequestID: "a5", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base.Add(50 * time.Minute),
			Endpoint: "/v1/videos", InputTokens: 1, OutputTokens: 1, ChargeMicro: 100, DurationMs: 5000, StatusCode: 200},
		{RequestID: "b1", UserID: bob.ID, APIKeyID: "kb1", ModelID: "m1", CreatedAt: base.Add(10 * time.Minute),
			InputTokens: 999, OutputTokens: 999, ChargeMicro: 999999, TTFTMs: 10, DurationMs: 100, StatusCode: 200},
		{RequestID: "b2", UserID: bob.ID, APIKeyID: "kb1", ModelID: "m2", CreatedAt: base.Add(20 * time.Minute),
			InputTokens: 3, OutputTokens: 4, CachedInputTokens: 1, CacheWriteTokens: 2,
			ChargeMicro: 888888, StatusCode: 500, ErrorCode: "boom"},
		{RequestID: "a_from_zero", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base,
			InputTokens: 1, OutputTokens: 1, ChargeMicro: 1, DurationMs: 100, StatusCode: 200},
		{RequestID: "a_from_frac", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: base.Add(250 * time.Millisecond),
			InputTokens: 2, OutputTokens: 2, ChargeMicro: 2, DurationMs: 200, StatusCode: 200},
		{RequestID: "a_until_zero", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: hour,
			InputTokens: 4, OutputTokens: 4, ChargeMicro: 4000, DurationMs: 400, StatusCode: 200},
		{RequestID: "a_until_frac", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: hour.Add(300 * time.Millisecond),
			InputTokens: 8, OutputTokens: 8, ChargeMicro: 8000, DurationMs: 800, StatusCode: 200},
		{RequestID: "a_hour2", UserID: alice.ID, APIKeyID: "ka1", ModelID: "m1", CreatedAt: hour.Add(5 * time.Minute),
			InputTokens: 16, OutputTokens: 16, ChargeMicro: 16000, DurationMs: 1600, StatusCode: 200},
	}
	for _, rec := range rows {
		m6TrendInsertUsage(t, st, rec)
	}

	query := m6TrendRangeQuery(base, hour, "hour")
	rec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?"+query, adminTok, http.StatusOK)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin trend Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode admin trend raw: %v", err)
	}
	m6AssertKeys(t, "admin telemetry with trend", raw,
		"total_requests", "success_rate_bps", "total_tokens", "cache_read_tokens", "cache_write_tokens",
		"cache_hit_bps", "avg_rpm", "avg_tpm", "avg_latency_ms", "avg_ttft_ms", "avg_tps",
		"daily", "top_models", "top_users", "trend",
	)
	trendRaw, ok := raw["trend"].(map[string]any)
	if !ok {
		t.Fatalf("trend missing or wrong shape: %#v", raw["trend"])
	}
	m6AssertKeys(t, "trend", trendRaw, "from", "until", "bucket", "summary", "buckets")
	m6TrendAssertMetricKeys(t, "trend summary raw", trendRaw["summary"].(map[string]any))
	bucketsRaw, ok := trendRaw["buckets"].([]any)
	if !ok || len(bucketsRaw) != 1 {
		t.Fatalf("trend buckets raw = %#v", trendRaw["buckets"])
	}
	bucketRaw := bucketsRaw[0].(map[string]any)
	m6AssertKeys(t, "trend bucket raw", bucketRaw,
		"start", "end", "requests", "errors", "input_tokens", "output_tokens", "charge_micro",
		"cache_read_tokens", "cache_write_tokens", "cache_hit_bps",
		"duration_p50_ms", "duration_p95_ms", "duration_samples",
		"ttft_p50_ms", "ttft_p95_ms", "ttft_samples",
		"output_tps", "output_tps_samples", "async_requests", "async_errors", "async_duration_p95_ms",
	)

	var tel domain.ModelTelemetry
	if err := json.Unmarshal(rec.Body.Bytes(), &tel); err != nil {
		t.Fatalf("decode ModelTelemetry trend: %v", err)
	}
	if tel.Trend == nil || tel.TotalRequests != 9 || tel.CacheReadTokens != 21 || tel.CacheWriteTokens != 12 {
		t.Fatalf("admin telemetry with trend mismatch: %+v", tel)
	}
	tr := tel.Trend
	m := tr.Summary
	if tr.From != "2026-12-17T10:00:00Z" || tr.Until != "2026-12-17T11:00:00Z" || tr.Bucket != "hour" ||
		len(tr.Buckets) != 1 || tr.Buckets[0].Start != tr.From || tr.Buckets[0].End != tr.Until {
		t.Fatalf("admin trend window/bucket mismatch: %+v", tr)
	}
	if m.Requests != 9 || m.Errors != 2 || m.InputTokens != 1166 || m.OutputTokens != 1072 ||
		m.ChargeMicro != 2_943_990 || m.CacheReadTokens != 21 || m.CacheWriteTokens != 12 ||
		m.DurationSamples != 5 || m.TTFTSamples != 1 || m.OutputTPSSamples != 1 ||
		m.AsyncRequests != 2 || m.AsyncErrors != 0 {
		t.Fatalf("admin trend summary counts mismatch: %+v", m)
	}
	m6TrendAPIInt(t, "admin cache_hit_bps", m.CacheHitBPS, 175)
	m6TrendAPIInt(t, "admin duration_p50_ms", m.DurationP50Ms, 200)
	m6TrendAPIInt(t, "admin duration_p95_ms", m.DurationP95Ms, 2000)
	m6TrendAPIInt(t, "admin ttft_p50_ms", m.TTFTP50Ms, 400)
	m6TrendAPIInt(t, "admin ttft_p95_ms", m.TTFTP95Ms, 400)
	m6TrendAPIFloat(t, "admin output_tps", m.OutputTPS, 31.25)
	m6TrendAPIInt(t, "admin async_duration_p95_ms", m.AsyncDurationP95Ms, 11521798)
	if tel.CacheHitBPS != *m.CacheHitBPS {
		t.Fatalf("legacy admin cache_hit_bps=%d want %d", tel.CacheHitBPS, *m.CacheHitBPS)
	}

	// Non-opt-in admin telemetry keeps the legacy 14-key JSON with no trend field.
	legacyRec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?from="+base.Format(time.RFC3339Nano)+"&until="+hour.Format(time.RFC3339Nano), adminTok, http.StatusOK)
	var legacyRaw map[string]any
	if err := json.Unmarshal(legacyRec.Body.Bytes(), &legacyRaw); err != nil {
		t.Fatalf("decode legacy admin raw: %v", err)
	}
	m6AssertKeys(t, "admin telemetry without bucket", legacyRaw,
		"total_requests", "success_rate_bps", "total_tokens", "cache_read_tokens", "cache_write_tokens",
		"cache_hit_bps", "avg_rpm", "avg_tpm", "avg_latency_ms", "avg_ttft_ms", "avg_tps",
		"daily", "top_models", "top_users",
	)
	var legacy domain.ModelTelemetry
	if err := json.Unmarshal(legacyRec.Body.Bytes(), &legacy); err != nil || legacy.Trend != nil || legacy.TotalRequests != 9 {
		t.Fatalf("legacy admin telemetry changed: %+v err=%v", legacy, err)
	}

	// Same explicit bounds on admin usage logs match the trend summary exactly.
	usageRec := m6APIGet(t, srv, "/api/v1/admin/usage?from="+base.Format(time.RFC3339Nano)+"&until="+hour.Format(time.RFC3339Nano)+"&limit=200", adminTok, http.StatusOK)
	var usageResp struct {
		Total   int64               `json:"total"`
		Summary domain.UsageSummary `json:"summary"`
	}
	if err := json.Unmarshal(usageRec.Body.Bytes(), &usageResp); err != nil {
		t.Fatalf("decode admin usage: %v", err)
	}
	if usageResp.Total != tr.Summary.Requests || usageResp.Summary.Requests != 9 || usageResp.Summary.Errors != m.Errors ||
		usageResp.Summary.InputTokens != m.InputTokens || usageResp.Summary.OutputTokens != m.OutputTokens ||
		usageResp.Summary.ChargeMicro != m.ChargeMicro {
		t.Fatalf("admin logs vs trend mismatch: usage=%+v trend=%+v", usageResp, m)
	}

	// Opt-in trend default is a rolling 24-hour window; invalid and oversized windows are rejected.
	defaultRec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?bucket=hour", adminTok, http.StatusOK)
	var defaultTel domain.ModelTelemetry
	if err := json.Unmarshal(defaultRec.Body.Bytes(), &defaultTel); err != nil || defaultTel.Trend == nil {
		t.Fatalf("decode admin default trend: %v body=%s", err, defaultRec.Body.String())
	}
	fromT, errF := time.Parse(time.RFC3339Nano, defaultTel.Trend.From)
	untilT, errU := time.Parse(time.RFC3339Nano, defaultTel.Trend.Until)
	if errF != nil || errU != nil || defaultTel.Trend.Bucket != "hour" || untilT.Sub(fromT) != 24*time.Hour ||
		len(defaultTel.Trend.Buckets) < 24 || len(defaultTel.Trend.Buckets) > 25 {
		t.Fatalf("admin default trend window mismatch: %+v", defaultTel.Trend)
	}
	for _, bad := range []string{
		"bucket=week",
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=" + base.Add(169*time.Hour).Format(time.RFC3339),
		"bucket=day&from=" + base.Format(time.RFC3339) + "&until=" + base.Add(366*24*time.Hour).Format(time.RFC3339),
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=" + base.Format(time.RFC3339),
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=2026-12-17",
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&to=" + hour.Format(time.RFC3339) + "&until=" + hour.Format(time.RFC3339),
	} {
		m6APIGet(t, srv, "/api/v1/admin/analytics/models?"+bad, adminTok, http.StatusBadRequest)
	}
	dayRec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?"+m6TrendRangeQuery(base, base.Add(24*time.Hour), "day"), adminTok, http.StatusOK)
	var dayTel domain.ModelTelemetry
	if err := json.Unmarshal(dayRec.Body.Bytes(), &dayTel); err != nil || dayTel.Trend == nil ||
		dayTel.Trend.Bucket != "day" || len(dayTel.Trend.Buckets) != 2 {
		t.Fatalf("admin day trend mismatch: %+v err=%v", dayTel.Trend, err)
	}
}

func TestM6PortalUsageTrendIsolationFiltersDrilldownAndKeyNoStore(t *testing.T) {
	srv, st := openM6APITestServer(t)
	_, adminTok, adminCSRF := m6APIUser(t, srv, "m6-trend-portal-admin@example.test", domain.RoleAdmin)
	alice, aliceTok, aliceCSRF := m6APIUser(t, srv, "m6-trend-portal-alice@example.test", domain.RoleUser)
	bob, bobTok, _ := m6APIUser(t, srv, "m6-trend-portal-bob@example.test", domain.RoleUser)

	// Portal key creation carries a one-time secret and must be non-cacheable; ownership is preserved.
	keyRec := m6APIDo(t, srv, http.MethodPost, "/api/v1/portal/keys", `{"name":"trend-key","allowed_models":["*"]}`, aliceTok, aliceCSRF, http.StatusCreated)
	if keyRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("portal key creation Cache-Control = %q, want no-store", keyRec.Header().Get("Cache-Control"))
	}
	var minted struct {
		Key    domain.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	if err := json.Unmarshal(keyRec.Body.Bytes(), &minted); err != nil || minted.Secret == "" ||
		minted.Key.ID == "" || minted.Key.UserID != alice.ID {
		t.Fatalf("portal key creation payload mismatch: %+v err=%v", minted, err)
	}
	keyA1, keyA2, keyB := minted.Key.ID, "key_a2", "key_b1"

	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	hour := base.Add(time.Hour)
	rows := []domain.UsageRecord{
		{RequestID: "p1", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base.Add(15 * time.Minute),
			IsStream: true, InputTokens: 100, OutputTokens: 50, CachedInputTokens: 20, CacheWriteTokens: 10,
			ChargeMicro: 100000, TTFTMs: 400, DurationMs: 2000, StatusCode: 200},
		{RequestID: "p2", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base.Add(20 * time.Minute),
			InputTokens: 50, OutputTokens: 10, ChargeMicro: 50000, DurationMs: 1000, StatusCode: 200},
		{RequestID: "p3", UserID: alice.ID, APIKeyID: keyA2, ModelID: "m2", CreatedAt: base.Add(30 * time.Minute),
			InputTokens: 10, OutputTokens: 5, ChargeMicro: 5000, DurationMs: 9000, StatusCode: 500, ErrorCode: "upstream_error"},
		{RequestID: "p4", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base.Add(40 * time.Minute),
			Protocol: domain.ProtocolType("multimodal_video"), Endpoint: "/v1/videos",
			ChargeMicro: 900000, DurationMs: 11521798, StatusCode: 200},
		{RequestID: "p5", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base.Add(50 * time.Minute),
			Endpoint: "/v1/videos", InputTokens: 1, OutputTokens: 1, ChargeMicro: 100, DurationMs: 5000, StatusCode: 200},
		{RequestID: "p6", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base,
			InputTokens: 1, OutputTokens: 1, ChargeMicro: 1, DurationMs: 100, StatusCode: 200},
		{RequestID: "p7", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: base.Add(250 * time.Millisecond),
			InputTokens: 2, OutputTokens: 2, ChargeMicro: 2, DurationMs: 200, StatusCode: 200},
		{RequestID: "p8", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: hour,
			InputTokens: 8, OutputTokens: 8, ChargeMicro: 8, DurationMs: 800, StatusCode: 200},
		{RequestID: "p9", UserID: alice.ID, APIKeyID: keyA1, ModelID: "m1", CreatedAt: hour.Add(5 * time.Minute),
			InputTokens: 16, OutputTokens: 16, ChargeMicro: 16, DurationMs: 1600, StatusCode: 200},
		{RequestID: "q1", UserID: bob.ID, APIKeyID: keyB, ModelID: "m1", CreatedAt: base.Add(15 * time.Minute),
			InputTokens: 999, OutputTokens: 999, ChargeMicro: 999999, DurationMs: 100, StatusCode: 200},
		{RequestID: "q2", UserID: bob.ID, APIKeyID: keyB, ModelID: "m2", CreatedAt: base.Add(20 * time.Minute),
			InputTokens: 3, OutputTokens: 4, CachedInputTokens: 1, CacheWriteTokens: 2,
			ChargeMicro: 888888, StatusCode: 500, ErrorCode: "boom"},
	}
	for _, rec := range rows {
		m6TrendInsertUsage(t, st, rec)
	}

	windowQuery := m6TrendRangeQuery(base, hour, "hour")
	m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+windowQuery, "", http.StatusUnauthorized)
	m6APIDo(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"portal_modules":{"usage":false}}}`, adminTok, adminCSRF, http.StatusOK)
	disabled := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+windowQuery, aliceTok, http.StatusForbidden)
	if !strings.Contains(disabled.Body.String(), "module_disabled") {
		t.Fatalf("disabled usage module should return module_disabled: %s", disabled.Body.String())
	}
	m6APIDo(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"portal_modules":{"usage":true}}}`, adminTok, adminCSRF, http.StatusOK)

	type logsResp struct {
		Total   int64                     `json:"total"`
		Summary domain.PortalUsageSummary `json:"summary"`
	}
	loadLogs := func(query string) logsResp {
		t.Helper()
		rec := m6APIGet(t, srv, "/api/v1/portal/usage?"+query, aliceTok, http.StatusOK)
		var out logsResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode portal usage logs: %v body=%s", err, rec.Body.String())
		}
		return out
	}
	loadTrend := func(from, until time.Time, kv ...string) domain.UsageTrend {
		t.Helper()
		rec := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+m6TrendRangeQuery(from, until, "hour", kv...), aliceTok, http.StatusOK)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("portal trend Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		var raw map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode portal trend raw: %v", err)
		}
		assertPortalFirewall(t, "GET /api/v1/portal/usage/trend", raw)
		m6AssertKeys(t, "portal trend raw", raw, "from", "until", "bucket", "summary", "buckets")
		var tr domain.UsageTrend
		if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
			t.Fatalf("decode portal trend: %v", err)
		}
		return tr
	}
	checkTrendVsLogs := func(label string, from, until time.Time, kv ...string) domain.UsageTrend {
		t.Helper()
		tr := loadTrend(from, until, kv...)
		logs := loadLogs(m6TrendRangeQuery(from, until, "", kv...) + "&limit=200")
		if logs.Total != tr.Summary.Requests || logs.Summary.Requests != tr.Summary.Requests ||
			logs.Summary.Errors != tr.Summary.Errors || logs.Summary.InputTokens != tr.Summary.InputTokens ||
			logs.Summary.OutputTokens != tr.Summary.OutputTokens || logs.Summary.ChargeMicro != tr.Summary.ChargeMicro {
			t.Fatalf("%s trend vs logs mismatch: trend=%+v logs=%+v", label, tr.Summary, logs)
		}
		return tr
	}

	tr := checkTrendVsLogs("unfiltered", base, hour)
	m := tr.Summary
	if tr.From != "2026-12-17T10:00:00Z" || tr.Until != "2026-12-17T11:00:00Z" || tr.Bucket != "hour" ||
		len(tr.Buckets) != 1 || tr.Buckets[0].Start != tr.From || tr.Buckets[0].End != tr.Until {
		t.Fatalf("portal trend window mismatch: %+v", tr)
	}
	if m.Requests != 7 || m.Errors != 1 || m.InputTokens != 164 || m.OutputTokens != 69 ||
		m.ChargeMicro != 1_055_103 || m.CacheReadTokens != 20 || m.CacheWriteTokens != 10 ||
		m.DurationSamples != 4 || m.TTFTSamples != 1 || m.OutputTPSSamples != 1 ||
		m.AsyncRequests != 2 || m.AsyncErrors != 0 {
		t.Fatalf("portal trend summary counts mismatch: %+v", m)
	}
	m6TrendAPIInt(t, "portal cache_hit_bps", m.CacheHitBPS, 1030)
	m6TrendAPIInt(t, "portal duration_p50_ms", m.DurationP50Ms, 200)
	m6TrendAPIInt(t, "portal duration_p95_ms", m.DurationP95Ms, 2000)
	m6TrendAPIInt(t, "portal ttft_p50_ms", m.TTFTP50Ms, 400)
	m6TrendAPIInt(t, "portal ttft_p95_ms", m.TTFTP95Ms, 400)
	m6TrendAPIFloat(t, "portal output_tps", m.OutputTPS, 31.25)
	m6TrendAPIInt(t, "portal async_duration_p95_ms", m.AsyncDurationP95Ms, 11521798)

	// Owner override query params are ignored; Bob's traffic never enters Alice's payload.
	overrideRec := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+windowQuery+"&user_id="+bob.ID, aliceTok, http.StatusOK)
	var overridden domain.UsageTrend
	if err := json.Unmarshal(overrideRec.Body.Bytes(), &overridden); err != nil {
		t.Fatalf("decode override trend: %v", err)
	}
	overrideRaw := overrideRec.Body.String()
	if overridden.Summary.Requests != 7 || overridden.Summary.ChargeMicro != m.ChargeMicro ||
		strings.Contains(overrideRaw, bob.ID) || strings.Contains(overrideRaw, "888888") || strings.Contains(overrideRaw, "999999") {
		t.Fatalf("portal owner override leaked or changed data: %s", overrideRaw)
	}
	// Bob sees only his own rows.
	bobRec := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+windowQuery, bobTok, http.StatusOK)
	var bobTrend domain.UsageTrend
	if err := json.Unmarshal(bobRec.Body.Bytes(), &bobTrend); err != nil || bobTrend.Summary.Requests != 2 || bobTrend.Summary.Errors != 1 ||
		bobTrend.Summary.ChargeMicro != 1_888_887 {
		t.Fatalf("portal Bob trend mismatch: %+v err=%v", bobTrend, err)
	}

	// Same filters as the ledger produce identical counts, including per-bucket drilldown.
	checkTrendVsLogs("model filter", base, hour, "model", "m1")
	keyFiltered := checkTrendVsLogs("key filter", base, hour, "api_key_id", keyA2)
	if keyFiltered.Summary.Requests != 1 || keyFiltered.Summary.Errors != 1 {
		t.Fatalf("portal key filter mismatch: %+v", keyFiltered.Summary)
	}
	errFiltered := checkTrendVsLogs("status error", base, hour, "status", "error")
	if errFiltered.Summary.Requests != 1 || errFiltered.Summary.Errors != 1 {
		t.Fatalf("portal error filter mismatch: %+v", errFiltered.Summary)
	}
	okFiltered := checkTrendVsLogs("combined filter", base, hour, "model", "m1", "api_key_id", keyA1, "status", "ok")
	if okFiltered.Summary.Requests != 6 || okFiltered.Summary.Errors != 0 {
		t.Fatalf("portal combined filter mismatch: %+v", okFiltered.Summary)
	}

	// Clipped bucket ranges navigate to exact log counts with the same filters.
	drillFrom := base.Add(15 * time.Minute)
	drillUntil := hour.Add(10 * time.Minute)
	drill := loadTrend(drillFrom, drillUntil, "model", "m1", "api_key_id", keyA1, "status", "ok")
	if drill.From != "2026-12-17T10:15:00Z" || drill.Until != "2026-12-17T11:10:00Z" ||
		len(drill.Buckets) != 2 || drill.Buckets[0].Requests != 4 || drill.Buckets[1].Requests != 2 ||
		drill.Buckets[0].Start != drill.From || drill.Buckets[0].End != "2026-12-17T11:00:00Z" ||
		drill.Buckets[1].Start != "2026-12-17T11:00:00Z" || drill.Buckets[1].End != drill.Until {
		t.Fatalf("portal drilldown buckets mismatch: %+v", drill)
	}
	for i, b := range drill.Buckets {
		fromT, errF := time.Parse(time.RFC3339Nano, b.Start)
		untilT, errU := time.Parse(time.RFC3339Nano, b.End)
		if errF != nil || errU != nil {
			t.Fatalf("bucket[%d] bounds parse: %v %v", i, errF, errU)
		}
		checkTrendVsLogs("bucket drilldown", fromT, untilT, "model", "m1", "api_key_id", keyA1, "status", "ok")
		logs := loadLogs(m6TrendRangeQuery(fromT, untilT, "", "model", "m1", "api_key_id", keyA1, "status", "ok") + "&limit=200")
		if logs.Total != b.Requests || logs.Summary.Errors != b.Errors || logs.Summary.InputTokens != b.InputTokens ||
			logs.Summary.OutputTokens != b.OutputTokens || logs.Summary.ChargeMicro != b.ChargeMicro {
			t.Fatalf("bucket[%d] drilldown logs mismatch: bucket=%+v logs=%+v", i, b, logs)
		}
	}

	frac := checkTrendVsLogs("fractional start", base.Add(250*time.Millisecond), hour)
	if frac.From != "2026-12-17T10:00:00.25Z" || frac.Summary.Requests != 6 || len(frac.Buckets) != 1 ||
		frac.Buckets[0].Start != frac.From || frac.Buckets[0].End != frac.Until {
		t.Fatalf("fractional start trend mismatch: %+v", frac)
	}

	// Defaults and validation.
	defaultRec := m6APIGet(t, srv, "/api/v1/portal/usage/trend", aliceTok, http.StatusOK)
	var defaultTrend domain.UsageTrend
	if err := json.Unmarshal(defaultRec.Body.Bytes(), &defaultTrend); err != nil || defaultTrend.Bucket != "hour" {
		t.Fatalf("decode portal default trend: %v body=%s", err, defaultRec.Body.String())
	}
	fromT, errF := time.Parse(time.RFC3339Nano, defaultTrend.From)
	untilT, errU := time.Parse(time.RFC3339Nano, defaultTrend.Until)
	if errF != nil || errU != nil || untilT.Sub(fromT) != 24*time.Hour || len(defaultTrend.Buckets) < 24 || len(defaultTrend.Buckets) > 25 {
		t.Fatalf("portal default window mismatch: %+v", defaultTrend)
	}
	defaultLogs := loadLogs(m6TrendRangeQuery(fromT, untilT, "") + "&limit=200")
	if defaultLogs.Total != defaultTrend.Summary.Requests {
		t.Fatalf("portal default trend vs logs mismatch: %d vs %d", defaultTrend.Summary.Requests, defaultLogs.Total)
	}
	for _, bad := range []string{
		windowQuery + "&status=bogus",
		"bucket=week&" + windowQuery,
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=" + base.Add(169*time.Hour).Format(time.RFC3339),
		"bucket=day&from=" + base.Format(time.RFC3339) + "&until=" + base.Add(366*24*time.Hour).Format(time.RFC3339),
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=" + base.Format(time.RFC3339),
		"bucket=hour&from=" + base.Format(time.RFC3339) + "&until=2026-12-17",
	} {
		m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+bad, aliceTok, http.StatusBadRequest)
	}
	capRec := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+m6TrendRangeQuery(base, base.Add(168*time.Hour), "hour"), aliceTok, http.StatusOK)
	var capTrend domain.UsageTrend
	if err := json.Unmarshal(capRec.Body.Bytes(), &capTrend); err != nil || len(capTrend.Buckets) != 168 {
		t.Fatalf("portal hour cap buckets=%d err=%v", len(capTrend.Buckets), err)
	}
	dayCapRec := m6APIGet(t, srv, "/api/v1/portal/usage/trend?"+m6TrendRangeQuery(base.Add(-10*time.Hour), base.Add(-10*time.Hour).Add(365*24*time.Hour), "day"), aliceTok, http.StatusOK)
	var dayCap domain.UsageTrend
	if err := json.Unmarshal(dayCapRec.Body.Bytes(), &dayCap); err != nil || len(dayCap.Buckets) != 365 {
		t.Fatalf("portal day cap buckets=%d err=%v", len(dayCap.Buckets), err)
	}
}
