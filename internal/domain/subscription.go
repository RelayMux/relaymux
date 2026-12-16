package domain

import (
	"fmt"
	"time"
)

const (
	FundingWallet       = "wallet"
	FundingSubscription = "subscription"

	WindowKind5h = "5h"
	WindowKind7d = "7d"

	Window5hDuration = 5 * time.Hour
	Window7dDuration = 7 * 24 * time.Hour
)

type SubscriptionPlan struct {
	ID           string   `json:"id"`
	Revision     int64    `json:"revision"`
	Name         string   `json:"name"`
	PriceMicro   int64    `json:"price_micro"`
	DurationDays int64    `json:"duration_days"`
	Quota5hMicro *int64   `json:"quota_5h_micro"`
	Quota7dMicro *int64   `json:"quota_7d_micro"`
	ModelScope   []string `json:"model_scope"`
	Enabled      bool     `json:"enabled"`
	SortOrder    int      `json:"sort_order"`
}

func (p SubscriptionPlan) Validate() error {
	if p.Name == "" || p.PriceMicro < 0 || p.DurationDays < 1 || p.DurationDays > 3650 {
		return fmt.Errorf("%w: plan name, nonnegative price, and valid duration_days required", ErrInvalidConfig)
	}
	if p.Quota5hMicro == nil && p.Quota7dMicro == nil {
		return fmt.Errorf("%w: at least one of quota_5h_micro or quota_7d_micro is required", ErrInvalidConfig)
	}
	if p.Quota5hMicro != nil && *p.Quota5hMicro <= 0 {
		return fmt.Errorf("%w: quota_5h_micro must be positive", ErrInvalidConfig)
	}
	if p.Quota7dMicro != nil && *p.Quota7dMicro <= 0 {
		return fmt.Errorf("%w: quota_7d_micro must be positive", ErrInvalidConfig)
	}
	return nil
}

type UserSubscription struct {
	ID           string    `json:"id"`
	UserID       string    `json:"user_id"`
	PlanID       string    `json:"plan_id"`
	PlanRevision int64     `json:"plan_revision"`
	Status       string    `json:"status"`
	StartsAt     time.Time `json:"starts_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	Source       string    `json:"source"`
	SourceRef    string    `json:"source_ref"`
	WalletOptIn  bool      `json:"wallet_opt_in"`
}

type WindowUsage struct {
	ID                 string    `json:"id,omitempty"`
	UserSubscriptionID string    `json:"user_subscription_id,omitempty"`
	WindowKind         string    `json:"window_kind"`
	WindowStart        time.Time `json:"window_start"`
	WindowEnd          time.Time `json:"window_end"`
	LimitMicro         int64     `json:"limit_micro"`
	UsedMicro          int64     `json:"used_micro"`
	HeldMicro          int64     `json:"held_micro"`
	RemainingMicro     int64     `json:"remaining_micro"`
}

type ActiveSubscriptionSummary struct {
	Subscription UserSubscription `json:"subscription"`
	Plan         SubscriptionPlan `json:"plan"`
	Window5h     *WindowUsage     `json:"window_5h,omitempty"`
	Window7d     *WindowUsage     `json:"window_7d,omitempty"`
}

// QuotaExceededError describes which anchored subscription window blocked a request and when it resets.
type QuotaExceededError struct {
	LimitingWindow      string
	ResetsAt            time.Time
	RemainingMicro      int64
	RequiredMicro       int64
	WalletOptInRequired bool
}

func (e *QuotaExceededError) Error() string {
	return fmt.Sprintf("subscription %s quota exceeded; resets at %s", e.LimitingWindow, e.ResetsAt.UTC().Format(time.RFC3339))
}

func (e *QuotaExceededError) Unwrap() error {
	return ErrSubscriptionQuota
}

type RedeemBatch struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	AmountMicro   *int64     `json:"amount_micro,omitempty"`
	PlanID        *string    `json:"plan_id,omitempty"`
	PlanRevision  *int64     `json:"plan_revision,omitempty"`
	CodeCount     int        `json:"code_count"`
	RedeemedCount int        `json:"redeemed_count"`
	RevokedCount  int        `json:"revoked_count"`
	CodeExpiresAt *time.Time `json:"code_expires_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

type RedeemBatchCreated struct {
	Batch RedeemBatch `json:"batch"`
	Codes []string    `json:"codes"`
	CSV   string      `json:"csv"`
}

type RedeemResult struct {
	Kind              string `json:"kind"`
	AmountMicro       int64  `json:"amount_micro,omitempty"`
	PlanID            string `json:"plan_id,omitempty"`
	SubscriptionID    string `json:"subscription_id,omitempty"`
	BalanceAfterMicro int64  `json:"balance_after_micro,omitempty"`
	RepaidDebtMicro   int64  `json:"repaid_debt_micro,omitempty"`
	RemainingDebt     int64  `json:"remaining_debt_micro,omitempty"`
}

// AnchorWindow computes the [start, end) anchored interval containing now for a fixed period.
func AnchorWindow(startsAt, now time.Time, period time.Duration) (time.Time, time.Time) {
	startsAt = startsAt.UTC()
	now = now.UTC()
	periodSec := int64(period / time.Second)
	if periodSec <= 0 {
		return startsAt, startsAt
	}
	elapsedSec := now.Unix() - startsAt.Unix()
	if elapsedSec < 0 {
		elapsedSec = 0
	}
	idx := elapsedSec / periodSec
	start := time.Unix(startsAt.Unix()+idx*periodSec, int64(startsAt.Nanosecond())).UTC()
	return start, start.Add(period)
}
