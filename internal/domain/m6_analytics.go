package domain

import "time"

const (
	// ModelAnalyticsMaxDays bounds UTC daily buckets on custom from/to analytics windows.
	ModelAnalyticsMaxDays = 366
	// ModelAnalyticsTopLimit bounds top_models/top_users rows returned to the admin console.
	ModelAnalyticsTopLimit = 10
)

// ModelAnalyticsQuery describes an aggregated usage window. UserID empty means
// gateway-wide (admin); non-empty means owner-scoped (portal).
type ModelAnalyticsQuery struct {
	UserID        string
	Since         time.Time
	Until         time.Time
	StartDay      time.Time
	EndDay        time.Time
	Days          int
	WindowSeconds int64
	TopLimit      int
	Bucket        string
}

type ModelTelemetryDaily struct {
	Day            string `json:"day"`
	Requests       int64  `json:"requests"`
	Tokens         int64  `json:"tokens"`
	ChargeMicro    int64  `json:"charge_micro"`
	SuccessRateBPS int64  `json:"success_rate_bps"`
	AvgLatencyMs   int64  `json:"avg_latency_ms"`
	AvgTTFTMs      int64  `json:"avg_ttft_ms"`
}

type ModelTelemetryTopModel struct {
	ModelID        string `json:"model_id"`
	Requests       int64  `json:"requests"`
	Tokens         int64  `json:"tokens"`
	ChargeMicro    int64  `json:"charge_micro"`
	SuccessRateBPS int64  `json:"success_rate_bps"`
	AvgLatencyMs   int64  `json:"avg_latency_ms"`
}

type ModelTelemetryTopUser struct {
	UserID      string `json:"user_id"`
	Email       string `json:"email"`
	Requests    int64  `json:"requests"`
	Tokens      int64  `json:"tokens"`
	ChargeMicro int64  `json:"charge_micro"`
}

// ModelTelemetry is the direct admin JSON payload for GET /api/v1/admin/analytics/models.
type ModelTelemetry struct {
	TotalRequests    int64                    `json:"total_requests"`
	SuccessRateBPS   int64                    `json:"success_rate_bps"`
	TotalTokens      int64                    `json:"total_tokens"`
	CacheReadTokens  int64                    `json:"cache_read_tokens"`
	CacheWriteTokens int64                    `json:"cache_write_tokens"`
	CacheHitBPS      int64                    `json:"cache_hit_bps"`
	AvgRPM           float64                  `json:"avg_rpm"`
	AvgTPM           float64                  `json:"avg_tpm"`
	AvgLatencyMs     int64                    `json:"avg_latency_ms"`
	AvgTTFTMs        int64                    `json:"avg_ttft_ms"`
	AvgTPS           float64                  `json:"avg_tps"`
	Daily            []ModelTelemetryDaily    `json:"daily"`
	TopModels        []ModelTelemetryTopModel `json:"top_models"`
	TopUsers         []ModelTelemetryTopUser  `json:"top_users"`
	Trend            *UsageTrend              `json:"trend,omitempty"`
}

// PortalModelShare is one owner-scoped model row; it intentionally carries no
// supplier, route, cost, or cross-user fields.
type PortalModelShare struct {
	ModelID           string `json:"model_id"`
	Requests          int64  `json:"requests"`
	Tokens            int64  `json:"tokens"`
	ChargeMicro       int64  `json:"charge_micro"`
	RequestShareBPS   int64  `json:"request_share_bps"`
	TokenShareBPS     int64  `json:"token_share_bps"`
	SpendShareBPS     int64  `json:"spend_share_bps"`
	CacheReadTokens   int64  `json:"cache_read_tokens"`
	CacheWriteTokens  int64  `json:"cache_write_tokens"`
	CacheSavingsMicro int64  `json:"cache_savings_micro"`
}

// PortalModelAnalytics is the direct portal JSON payload for GET /api/v1/portal/analytics/models.
type PortalModelAnalytics struct {
	Items             []PortalModelShare `json:"items"`
	CacheSavingsMicro int64              `json:"cache_savings_micro"`
}
