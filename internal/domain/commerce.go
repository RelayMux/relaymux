package domain

import (
	"encoding/json"
	"fmt"
	"time"
)

type Currency string

const (
	CNY          Currency = "CNY"
	USD          Currency = "USD"
	FXScale      int64    = 1_000_000
	FXMinPPM     int64    = 4 * FXScale
	FXMaxPPM     int64    = 10 * FXScale
	FXStaleAfter          = 48 * time.Hour
)

func (c Currency) Valid() bool { return c == USD || c == CNY }

// Revision zero describes an installation awaiting its initial denomination.
type CommerceSettings struct {
	Revision         int64    `json:"revision"`
	BaseCurrency     Currency `json:"base_currency"`
	MarginFloorBPS   int64    `json:"margin_floor_bps"`
	SyncFX           bool     `json:"sync_fx"`
	DefaultRetailPPM int64    `json:"default_retail_ppm,string,omitempty"`
}

func (cfg CommerceSettings) Validate() error {
	if !cfg.BaseCurrency.Valid() || cfg.Revision < 0 || cfg.MarginFloorBPS < 0 || cfg.MarginFloorBPS > 10_000 || cfg.DefaultRetailPPM < 0 {
		return fmt.Errorf("%w: require CNY or USD, nonnegative revision and margin floor between 0 and 10000 bps", ErrInvalidConfig)
	}
	return nil
}

type Actor struct {
	UserID string
	IP     string
}

type AuditEntry struct {
	ID        string          `json:"id"`
	ActorID   string          `json:"actor_user_id"`
	IP        string          `json:"ip"`
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Detail    json.RawMessage `json:"detail"`
	CreatedAt time.Time       `json:"created_at"`
}

type FXQuote struct {
	ID        string    `json:"id"`
	RatePPM   int64     `json:"rate_ppm"`
	Source    string    `json:"source"`
	QuotedAt  time.Time `json:"quoted_at"`
	FetchedAt time.Time `json:"fetched_at"`
}

func (q FXQuote) Validate() error {
	if q.RatePPM < FXMinPPM || q.RatePPM > FXMaxPPM || q.Source == "" || q.QuotedAt.IsZero() || q.FetchedAt.IsZero() || q.QuotedAt.After(q.FetchedAt) {
		return fmt.Errorf("%w: invalid USD/CNY rate, source or quote time", ErrInvalidConfig)
	}
	return nil
}

func (q FXQuote) Stale(now time.Time) bool { return now.Sub(q.QuotedAt) > FXStaleAfter }

type SupplierAttempt struct {
	RequestID, RouteID, ProviderID, Snapshot, FXID string
	Currency                                       Currency
	Attempt                                        int
	Revision, RatePPM                              int64
}

type SupplierCost struct {
	Attempt                  int
	OriginalMicro, CostMicro int64
}

type MarginDailyPoint struct {
	Date         string `json:"date"`
	RevenueMicro int64  `json:"revenue_micro"`
	CostMicro    int64  `json:"cost_micro"`
	Requests     int64  `json:"requests"`
}

type ProviderSettlementRow struct {
	ProviderID       string `json:"provider_id"`
	ProviderName     string `json:"provider_name"`
	CostMode         string `json:"cost_mode"`
	Requests         int64  `json:"requests"`
	RevenueMicro     int64  `json:"revenue_micro"`
	MeteredCostMicro int64  `json:"metered_cost_micro"`
	MonthlyFeeMicro  int64  `json:"monthly_fee_micro"`
	TotalCostMicro   int64  `json:"total_cost_micro"`
	UnknownCostCount int64  `json:"unknown_cost_count"`
	MarginBPS        int64  `json:"margin_bps"`
	ROIBPS           *int64 `json:"roi_bps,omitempty"`
	Status           string `json:"status"`
}

type CostMixBucket struct {
	Label     string `json:"label"`
	CostMicro int64  `json:"cost_micro"`
	Pct       int    `json:"pct"`
}

type MarginRouteAlert struct {
	ModelID            string `json:"model_id"`
	RouteID            string `json:"route_id"`
	ProviderName       string `json:"provider_name"`
	Status             string `json:"status"`
	AllowLossyFailover bool   `json:"allow_lossy_failover"`
}

type CurrencyMargin struct {
	Currency Currency `json:"currency"`
	Revenue  int64    `json:"revenue_micro,string"`
	Cost     int64    `json:"cost_micro,string"`
	Profit   int64    `json:"profit_micro,string"`
	Unknown  int64    `json:"unknown_cost_count"`
}

type MarginAnalytics struct {
	ByCurrency               []CurrencyMargin        `json:"by_currency"`
	Days                     int                     `json:"days"`
	BaseCurrency             Currency                `json:"base_currency"`
	MarginFloorBPS           int64                   `json:"margin_floor_bps"`
	GrossRevenueMicro        int64                   `json:"gross_revenue_micro"`
	PaygRevenueMicro         int64                   `json:"payg_revenue_micro"`
	SubscriptionRevenueMicro int64                   `json:"subscription_revenue_micro"`
	UpstreamCostMicro        int64                   `json:"upstream_cost_micro"`
	MeteredCostMicro         int64                   `json:"metered_cost_micro"`
	MonthlyContractCostMicro int64                   `json:"monthly_contract_cost_micro"`
	NetProfitMicro           int64                   `json:"net_profit_micro"`
	BlendedMarginBPS         int64                   `json:"blended_margin_bps"`
	UnknownCostAttempts      int64                   `json:"unknown_cost_attempts"`
	MarginGuardBlocks        int64                   `json:"margin_guard_blocks"`
	Daily                    []MarginDailyPoint      `json:"daily"`
	Providers                []ProviderSettlementRow `json:"providers"`
	CostMix                  []CostMixBucket         `json:"cost_mix"`
	Alerts                   []MarginRouteAlert      `json:"alerts"`
}
