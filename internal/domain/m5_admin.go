package domain

import (
	"fmt"
	"strings"
	"time"
)

type Announcement struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Level     string     `json:"level"`
	Pinned    bool       `json:"pinned"`
	Enabled   bool       `json:"enabled"`
	StartsAt  *time.Time `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (a Announcement) Validate() error {
	if strings.TrimSpace(a.Title) == "" {
		return fmt.Errorf("%w: announcement title is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(a.Body) == "" {
		return fmt.Errorf("%w: announcement body is required", ErrInvalidConfig)
	}
	switch a.Level {
	case "info", "warning", "critical":
	default:
		return fmt.Errorf("%w: announcement level must be info, warning, or critical", ErrInvalidConfig)
	}
	if a.StartsAt != nil && a.EndsAt != nil && !a.EndsAt.After(*a.StartsAt) {
		return fmt.Errorf("%w: announcement ends_at must be after starts_at", ErrInvalidConfig)
	}
	return nil
}

const (
	SourceExplicit    = "explicit"
	SourceFingerprint = "fingerprint"
	SourceRandom      = "random"
)

func ValidSessionSource(s string) bool {
	return s == "" || s == SourceExplicit || s == SourceFingerprint || s == SourceRandom
}

type UsageFilter struct {
	SessionSource *string
	Since         time.Time
	Until         time.Time
	UserID        string
	ModelID       string
	ProviderID    string
	Status        string
	ErrorCode     string
	Limit         int
	Offset        int
}

type SessionUsageSummary struct {
	SessionSource     string `json:"session_source"`
	Requests          int64  `json:"requests"`
	InputTokens       int64  `json:"input_tokens"`
	CachedInputTokens int64  `json:"cached_input_tokens"`
	CacheHitBPS       int64  `json:"cache_hit_bps"`
}

type UsageSummary struct {
	BySessionSource []SessionUsageSummary `json:"by_session_source"`
	Requests        int64                 `json:"requests"`
	Errors          int64                 `json:"errors"`
	InputTokens     int64                 `json:"input_tokens"`
	OutputTokens    int64                 `json:"output_tokens"`
	ChargeMicro     int64                 `json:"charge_micro"`
	AvgDurationMs   int64                 `json:"avg_duration_ms"`
}

type AdminUsageItem struct {
	SessionSource string `json:"session_source,omitempty"`
	UsageRecord
	SettledCostMicro int64 `json:"settled_cost_micro"`
	ProfitMicro      int64 `json:"profit_micro"`
}

type AdminSupplierAttemptView struct {
	Attempt       int       `json:"attempt"`
	RouteID       string    `json:"route_id"`
	ProviderID    string    `json:"provider_id"`
	ProviderName  string    `json:"provider_name"`
	CostRevision  int64     `json:"cost_revision"`
	Currency      Currency  `json:"currency"`
	OriginalMicro int64     `json:"original_micro"`
	CostMicro     int64     `json:"cost_micro"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"created_at"`
}

type LedgerEntryView struct {
	Currency          Currency  `json:"currency,omitempty"`
	AmountExact       string    `json:"amount_micro_exact"`
	BalanceExact      string    `json:"balance_after_micro_exact"`
	ID                string    `json:"id"`
	EntryType         string    `json:"entry_type"`
	AmountMicro       int64     `json:"amount_micro"`
	BalanceAfterMicro int64     `json:"balance_after_micro"`
	Note              string    `json:"note"`
	CreatedAt         time.Time `json:"created_at"`
}

type AdminSubscriptionFilter struct {
	UserID string
	Status string
	PlanID string
	Limit  int
	Offset int
}

type AdminSubscriptionRow struct {
	ID                string           `json:"id"`
	UserID            string           `json:"user_id"`
	UserEmail         string           `json:"user_email"`
	PlanID            string           `json:"plan_id"`
	PlanRevision      int64            `json:"plan_revision"`
	PlanName          string           `json:"plan_name"`
	QuotaUnit         string           `json:"quota_unit"`
	StackingMode      string           `json:"stacking_mode"`
	Status            string           `json:"status"`
	StartsAt          time.Time        `json:"starts_at"`
	ExpiresAt         time.Time        `json:"expires_at"`
	Source            string           `json:"source"`
	SourceRef         string           `json:"source_ref"`
	WalletOptIn       bool             `json:"wallet_opt_in"`
	CreatedAt         time.Time        `json:"created_at"`
	WindowTotal       *WindowUsage     `json:"window_total,omitempty"`
	Window5h          *WindowUsage     `json:"window_5h"`
	Window7d          *WindowUsage     `json:"window_7d"`
	ModelWeights      map[string]int64 `json:"model_weights,omitempty"`
	OutputTokenWeight int64            `json:"output_token_weight,omitempty"`
}

type AdminOrderFilter struct {
	UserID string
	Status string
	Kind   string
	Limit  int
	Offset int
}

type AdminOrderRow struct {
	ID            string     `json:"id"`
	UserID        string     `json:"user_id"`
	UserEmail     string     `json:"user_email"`
	Kind          string     `json:"kind"`
	PlanID        *string    `json:"plan_id"`
	PlanRevision  *int64     `json:"plan_revision"`
	Currency      Currency   `json:"currency"`
	AmountMicro   int64      `json:"amount_micro"`
	Status        string     `json:"status"`
	PaymuxOrderID string     `json:"paymux_order_id"`
	CheckoutURL   string     `json:"checkout_url"`
	CreatedAt     time.Time  `json:"created_at"`
	PaidAt        *time.Time `json:"paid_at"`
}

type AuditLogFilter struct {
	Action      string
	ActorUserID string
	Limit       int
	Offset      int
}

type ProxyTestResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error"`
}

type DashboardWindow struct {
	Requests         int64 `json:"requests"`
	Errors           int64 `json:"errors"`
	RevenueMicro     int64 `json:"revenue_micro"`
	CostMicro        int64 `json:"cost_micro"`
	SettledCostMicro int64 `json:"settled_cost_micro"`
	ProfitMicro      int64 `json:"profit_micro"`
	MarginBPS        int64 `json:"margin_bps"`
}

type OpenCircuitView struct {
	ProviderID       string    `json:"provider_id"`
	ProviderName     string    `json:"provider_name"`
	CircuitOpenUntil time.Time `json:"circuit_open_until"`
	LastError        string    `json:"last_error"`
}

type DashboardStats struct {
	Last24h                  DashboardWindow
	Last7d                   DashboardWindow
	MarginGuardBlocks24h     int64
	ActiveAsyncTasks         int64
	ActiveUsersCount         int64
	ActiveSubscriptionsCount int64
}
