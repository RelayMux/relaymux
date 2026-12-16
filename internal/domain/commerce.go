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
	Revision       int64    `json:"revision"`
	BaseCurrency   Currency `json:"base_currency"`
	MarginFloorBPS int64    `json:"margin_floor_bps"`
	SyncFX         bool     `json:"sync_fx"`
}

func (cfg CommerceSettings) Validate() error {
	if !cfg.BaseCurrency.Valid() || cfg.Revision < 0 || cfg.MarginFloorBPS < 0 || cfg.MarginFloorBPS > 10_000 {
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
