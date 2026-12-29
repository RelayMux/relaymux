package domain

import (
	"encoding/json"
	"time"
)

type ProtocolType string

const (
	ProtocolOpenAIChat      ProtocolType = "openai_chat"
	ProtocolOpenAIResponses ProtocolType = "openai_responses"
	ProtocolAnthropic       ProtocolType = "anthropic"
	ProtocolGemini          ProtocolType = "gemini"
)

type Modality string

const (
	ModalityLLM       Modality = "llm"
	ModalityImage     Modality = "image"
	ModalityVideo     Modality = "video"
	ModalityAudio     Modality = "audio"
	ModalityEmbedding Modality = "embedding"
	ModalityRerank    Modality = "rerank"
)

type AccessMode string

const (
	AccessPublic        AccessMode = "public"
	AccessWhitelistOnly AccessMode = "whitelist_only"
)

type RoutingStrategy string

const (
	RoutingFailover RoutingStrategy = "failover"
	RoutingWeighted RoutingStrategy = "weighted"
)

type BillingMode string

const (
	BillingPerToken BillingMode = "per_token"
	BillingPerCall  BillingMode = "per_call"
	BillingItems    BillingMode = "items"
)

type EgressMode string

const (
	EgressDirect        EgressMode = "direct"
	EgressProxyRequired EgressMode = "proxy_required"
)

type UserRole string

const (
	RoleAdmin UserRole = "admin"
	RoleUser  UserRole = "user"
)

type EgressProxy struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Protocol    string    `json:"protocol"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Username    string    `json:"username"`
	Password    string    `json:"-"`
	HasPassword bool      `json:"has_password"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         UserRole  `json:"role"`
	Status       string    `json:"status"`
	BalanceMicro int64     `json:"balance_micro"`
	HeldMicro    int64     `json:"held_micro"`
	Version      int64     `json:"version"`
	TOTPEnabled  bool      `json:"totp_enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Session struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	TokenHash string    `json:"-"`
	CSRFToken string    `json:"csrf_token"`
	ExpiresAt time.Time `json:"expires_at"`
	IPAddr    string    `json:"ip_addr"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
}

type AccessTier struct {
	ID             string    `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	AllowedModels  []string  `json:"allowed_models"`
	RPMLimit       int       `json:"rpm_limit"`
	MaxConcurrency int       `json:"max_concurrency"`
	MaxAsyncTasks  int       `json:"max_async_tasks"`
	IsDefault      bool      `json:"is_default"`
	SortOrder      int       `json:"sort_order"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type UserTierOverride struct {
	UserID                 string    `json:"user_id"`
	TierID                 string    `json:"tier_id"`
	RPMLimitOverride       *int      `json:"rpm_limit_override"`
	MaxConcurrencyOverride *int      `json:"max_concurrency_override"`
	MaxAsyncTasksOverride  *int      `json:"max_async_tasks_override"`
	BypassRateLimits       bool      `json:"bypass_rate_limits"`
	UpdatedBy              string    `json:"updated_by"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type EffectiveUserLimits struct {
	TierID           string   `json:"tier_id"`
	TierSlug         string   `json:"tier_slug"`
	TierName         string   `json:"tier_name"`
	AllowedModels    []string `json:"allowed_models"`
	BypassRateLimits bool     `json:"bypass_rate_limits"`
	RPMLimit         int      `json:"rpm_limit"`
	MaxConcurrency   int      `json:"max_concurrency"`
	MaxAsyncTasks    int      `json:"max_async_tasks"`
}

type APIKey struct {
	ID             string     `json:"id"`
	UserID         string     `json:"user_id"`
	Name           string     `json:"name"`
	KeyPrefix      string     `json:"key_prefix"`
	KeyHash        string     `json:"-"`
	RawSecret      string     `json:"-"`
	Copyable       bool       `json:"copyable"`
	AllowedModels  []string   `json:"allowed_models"`
	AllowedIPs     []string   `json:"allowed_ips"`
	RPMLimit       *int       `json:"rpm_limit"`
	MaxConcurrency *int       `json:"max_concurrency"`
	BudgetMicro    *int64     `json:"budget_micro"`
	HeldMicro      int64      `json:"held_micro"`
	SpentMicro     int64      `json:"spent_micro"`
	Status         string     `json:"status"`
	ExpiresAt      *time.Time `json:"expires_at"`
	LastUsedAt     *time.Time `json:"last_used_at"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Provider struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	ProtocolType     ProtocolType      `json:"protocol_type"`
	BaseURL          string            `json:"base_url"`
	APIKey           string            `json:"-"`
	HasAPIKey        bool              `json:"has_api_key"`
	OutboundProfile  OutboundProfile   `json:"outbound_profile"`
	AuthConfigJSON   string            `json:"-"`
	HasAuthConfig    bool              `json:"has_auth_config"`
	ExtraHeaders     map[string]string `json:"extra_headers"`
	EgressMode       EgressMode        `json:"egress_mode"`
	ProxyID          *string           `json:"proxy_id"`
	TimeoutMs        int               `json:"timeout_ms"`
	MaxConcurrency   int               `json:"max_concurrency"`
	RPMLimit         int               `json:"rpm_limit"`
	TPMLimit         int               `json:"tpm_limit"`
	MaxQueueWaitMs   int               `json:"max_queue_wait_ms"`
	MaxQueueDepth    int               `json:"max_queue_depth"`
	HealthStatus     string            `json:"health_status"`
	CircuitOpenUntil *time.Time        `json:"circuit_open_until"`
	LastError        string            `json:"last_error"`
	PricingSyncJSON  string            `json:"pricing_sync_json"`
	Enabled          bool              `json:"enabled"`
	// ComputeConnectionID binds the provider to the compute account that owns its egress policy.
	ComputeConnectionID *string                 `json:"compute_connection_id"`
	ConnectionGate      *ProviderConnectionGate `json:"-"`
	CreatedAt           time.Time               `json:"created_at"`
	UpdatedAt           time.Time               `json:"updated_at"`
}

type Model struct {
	ID                   string          `json:"id"`
	DisplayName          string          `json:"display_name"`
	Modality             Modality        `json:"modality"`
	AccessMode           AccessMode      `json:"access_mode"`
	RoutingStrategy      RoutingStrategy `json:"routing_strategy"`
	StickyEnabled        bool            `json:"sticky_enabled"`
	StickyTTLSec         int             `json:"sticky_ttl_sec"`
	BillingMode          BillingMode     `json:"billing_mode"`
	InputMicroPer1M      int64           `json:"input_micro_per_1m"`
	OutputMicroPer1M     int64           `json:"output_micro_per_1m"`
	CacheReadMicroPer1M  int64           `json:"cache_read_micro_per_1m"`
	CacheWriteMicroPer1M int64           `json:"cache_write_micro_per_1m"`
	FixedMicro           int64           `json:"fixed_micro"`
	MinHoldMicro         int64           `json:"min_hold_micro"`
	RetailRevision       int64           `json:"retail_revision"`
	RetailSpecJSON       string          `json:"retail_spec_json"`
	CapabilitiesJSON     string          `json:"capabilities_json"`
	TrafficPolicyJSON    string          `json:"traffic_policy_json"`
	VisibleInStorefront  bool            `json:"visible_in_storefront"`
	Enabled              bool            `json:"enabled"`
	SortOrder            int             `json:"sort_order"`
	CreatedAt            time.Time       `json:"created_at"`
	UpdatedAt            time.Time       `json:"updated_at"`
}

type RouteDrainState string

const (
	RouteDrainActive   RouteDrainState = "active"
	RouteDrainDraining RouteDrainState = "draining"
	RouteDrainDrained  RouteDrainState = "drained"
)

type ModelRoute struct {
	MonthlyContractID  string          `json:"monthly_contract_id,omitempty"`
	ID                 string          `json:"id"`
	ModelID            string          `json:"model_id"`
	ProviderID         string          `json:"provider_id"`
	UpstreamModel      string          `json:"upstream_model"`
	Priority           int             `json:"priority"`
	Weight             int             `json:"weight"`
	Zone               string          `json:"zone"`
	CostRevision       int64           `json:"cost_revision"`
	CostSpecJSON       string          `json:"cost_spec_json"`
	PluginID           string          `json:"plugin_id"`
	PluginConfigJSON   string          `json:"plugin_config_json"`
	AllowLossyFailover bool            `json:"allow_lossy_failover"`
	DrainState         RouteDrainState `json:"drain_state"`
	Enabled            bool            `json:"enabled"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

type RouteWithProvider struct {
	Route    ModelRoute `json:"route"`
	Provider Provider   `json:"provider"`
}

type Hold struct {
	RequestID            string    `json:"request_id"`
	UserID               string    `json:"user_id"`
	APIKeyID             string    `json:"api_key_id"`
	ModelID              string    `json:"model_id"`
	Endpoint             string    `json:"endpoint"`
	FundingSource        string    `json:"funding_source"`
	UserSubscriptionID   *string   `json:"user_subscription_id,omitempty"`
	WindowTotalID        *string   `json:"window_total_id,omitempty"`
	Window5hID           *string   `json:"window_5h_id,omitempty"`
	Window7dID           *string   `json:"window_7d_id,omitempty"`
	QuotaUnit            string    `json:"quota_unit,omitempty"`
	HoldUnits            int64     `json:"hold_units,omitempty"`
	SettledUnits         int64     `json:"settled_units,omitempty"`
	WalletFallbackNotice bool      `json:"-"`
	HoldMicro            int64     `json:"hold_micro"`
	SettledMicro         int64     `json:"settled_micro"`
	Status               string    `json:"status"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type LedgerEntry struct {
	LedgerGeneration  int64     `json:"-"`
	ID                string    `json:"id"`
	RequestID         string    `json:"request_id"`
	UserID            string    `json:"user_id"`
	APIKeyID          *string   `json:"api_key_id"`
	EventType         string    `json:"event_type"`
	DeltaMicro        int64     `json:"delta_micro"`
	BalanceAfterMicro int64     `json:"balance_after_micro"`
	Note              string    `json:"note"`
	IdempotencyKey    string    `json:"idempotency_key"`
	CreatedAt         time.Time `json:"created_at"`
}

type UserDebt struct {
	UserID        string    `json:"user_id"`
	DebtMicro     int64     `json:"debt_micro"`
	LastRequestID string    `json:"last_request_id"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type UsageRecord struct {
	LedgerGeneration   int64           `json:"-"`
	AccountingCurrency Currency        `json:"currency,omitempty"`
	GenerationMS       int             `json:"-"`
	ChargeExact        string          `json:"charge_micro_exact,omitempty"`
	SessionSource      string          `json:"-"`
	ReplayUsage        json.RawMessage `json:"-"`
	RequestID          string          `json:"request_id"`
	UserID             string          `json:"user_id"`
	APIKeyID           string          `json:"api_key_id"`
	ModelID            string          `json:"model_id"`
	ProviderID         string          `json:"provider_id"`
	RouteID            string          `json:"route_id"`
	UpstreamModel      string          `json:"upstream_model"`
	Protocol           ProtocolType    `json:"protocol"`
	Endpoint           string          `json:"endpoint"`
	IsStream           bool            `json:"is_stream"`
	InputTokens        int64           `json:"input_tokens"`
	OutputTokens       int64           `json:"output_tokens"`
	CachedInputTokens  int64           `json:"cached_input_tokens"`
	CacheWriteTokens   int64           `json:"cache_write_tokens"`
	ReasoningTokens    int64           `json:"reasoning_tokens"`
	ChargeMicro        int64           `json:"charge_micro"`
	FundingSource      string          `json:"funding_source,omitempty"`
	WalletDebitMicro   int64           `json:"wallet_debit_micro"`
	DebtMicro          int64           `json:"debt_micro"`
	AllowanceMicro     int64           `json:"allowance_micro"`
	LineItems          json.RawMessage `json:"line_items,omitempty"`
	EstimatedFields    []string        `json:"estimated_fields,omitempty"`
	TTFTMs             int             `json:"ttft_ms"`
	DurationMs         int             `json:"duration_ms"`
	StatusCode         int             `json:"status_code"`
	ErrorCode          string          `json:"error_code"`
	CreatedAt          time.Time       `json:"created_at"`
}
