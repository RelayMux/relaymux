package domain

import "time"

// PortalUsageFilter scopes customer self-service usage queries to a single user.
type PortalUsageFilter struct {
	Since    time.Time
	Until    time.Time
	ModelID  string
	APIKeyID string
	Status   string
	Limit    int
	Offset   int
}

// PortalUsageSummary aggregates customer usage rows matching the active filter.
type PortalUsageSummary struct {
	Requests     int64 `json:"requests"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	ChargeMicro  int64 `json:"charge_micro"`
	Errors       int64 `json:"errors"`
}

// PortalSubscriptionView is the white-label customer projection of a subscription
// pinned to its plan revision, including anchored 5h/7d window usage for active rows.
type PortalSubscriptionView struct {
	ID                string           `json:"id"`
	PlanID            string           `json:"plan_id"`
	PlanRevision      int64            `json:"plan_revision"`
	PlanName          string           `json:"plan_name"`
	PriceMicro        int64            `json:"price_micro"`
	DurationDays      int64            `json:"duration_days"`
	QuotaUnit         string           `json:"quota_unit"`
	QuotaTotal        *int64           `json:"quota_total,omitempty"`
	Quota5hMicro      *int64           `json:"quota_5h_micro"`
	Quota7dMicro      *int64           `json:"quota_7d_micro"`
	StackingMode      string           `json:"stacking_mode"`
	ModelScope        []string         `json:"model_scope"`
	ModelWeights      map[string]int64 `json:"model_weights,omitempty"`
	OutputTokenWeight int64            `json:"output_token_weight,omitempty"`
	Status            string           `json:"status"`
	StartsAt          time.Time        `json:"starts_at"`
	ExpiresAt         time.Time        `json:"expires_at"`
	WalletOptIn       bool             `json:"wallet_opt_in"`
	WindowTotal       *WindowUsage     `json:"window_total,omitempty"`
	Window5h          *WindowUsage     `json:"window_5h,omitempty"`
	Window7d          *WindowUsage     `json:"window_7d,omitempty"`
}

// PublicModelStatus exposes only anonymized storefront availability for a model.
type PublicModelStatus struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"display_name"`
	Modality    Modality `json:"modality"`
	Available   bool     `json:"available"`
}
