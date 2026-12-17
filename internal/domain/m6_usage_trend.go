package domain

import "time"

const (
	UsageTrendBucketHour = "hour"
	UsageTrendBucketDay  = "day"
	// UsageTrendMaxHours bounds hourly trend windows (7 days).
	UsageTrendMaxHours = 168
	// UsageTrendMaxDays bounds daily trend windows (365 days).
	UsageTrendMaxDays = 365
)

// UsageTrendQuery describes a half-open [From, Until) usage trend request.
// UserID empty means gateway-wide (admin); non-empty means owner-scoped (portal).
type UsageTrendQuery struct {
	UserID   string
	ModelID  string
	APIKeyID string
	Status   string
	From     time.Time
	Until    time.Time
	Bucket   string
}

// UsageMetrics is the aggregate metric contract shared by trend summaries and buckets.
type UsageMetrics struct {
	Requests           int64    `json:"requests"`
	Errors             int64    `json:"errors"`
	InputTokens        int64    `json:"input_tokens"`
	OutputTokens       int64    `json:"output_tokens"`
	ChargeMicro        int64    `json:"charge_micro"`
	CacheReadTokens    int64    `json:"cache_read_tokens"`
	CacheWriteTokens   int64    `json:"cache_write_tokens"`
	CacheHitBPS        *int64   `json:"cache_hit_bps"`
	DurationP50Ms      *int64   `json:"duration_p50_ms"`
	DurationP95Ms      *int64   `json:"duration_p95_ms"`
	DurationSamples    int64    `json:"duration_samples"`
	TTFTP50Ms          *int64   `json:"ttft_p50_ms"`
	TTFTP95Ms          *int64   `json:"ttft_p95_ms"`
	TTFTSamples        int64    `json:"ttft_samples"`
	OutputTPS          *float64 `json:"output_tps"`
	OutputTPSSamples   int64    `json:"output_tps_samples"`
	AsyncRequests      int64    `json:"async_requests"`
	AsyncErrors        int64    `json:"async_errors"`
	AsyncDurationP95Ms *int64   `json:"async_duration_p95_ms"`
}

// UsageBucket is one clipped UTC hour/day bucket inside the requested trend window.
type UsageBucket struct {
	Start string `json:"start"`
	End   string `json:"end"`
	UsageMetrics
}

// UsageTrend is the direct JSON payload for GET /api/v1/portal/usage/trend and
// the opt-in trend field on GET /api/v1/admin/analytics/models.
type UsageTrend struct {
	From    string        `json:"from"`
	Until   string        `json:"until"`
	Bucket  string        `json:"bucket"`
	Summary UsageMetrics  `json:"summary"`
	Buckets []UsageBucket `json:"buckets"`
}
