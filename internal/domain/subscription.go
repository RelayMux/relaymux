package domain

import (
	"fmt"
	"strings"
	"time"
)

const (
	FundingWallet       = "wallet"
	FundingSubscription = "subscription"

	QuotaUnitMoney    = "money"
	QuotaUnitTokens   = "tokens"
	QuotaUnitRequests = "requests"

	StackingModeQueue    = "queue"
	StackingModeParallel = "parallel"

	WindowKindTotal = "total"
	WindowKind5h    = "5h"
	WindowKind7d    = "7d"

	Window5hDuration = 5 * time.Hour
	Window7dDuration = 7 * 24 * time.Hour

	MaxPlanModelWeight       int64 = 10_000
	MaxPlanOutputTokenWeight int64 = 100
)

type SubscriptionPlan struct {
	ID                string           `json:"id"`
	Revision          int64            `json:"revision"`
	Name              string           `json:"name"`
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
	Enabled           bool             `json:"enabled"`
	SortOrder         int              `json:"sort_order"`
}

func NormalizeQuotaUnit(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return QuotaUnitMoney
	}
	return v
}

func ValidQuotaUnit(raw string) bool {
	switch NormalizeQuotaUnit(raw) {
	case QuotaUnitMoney, QuotaUnitTokens, QuotaUnitRequests:
		return true
	default:
		return false
	}
}

func NormalizeStackingMode(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return StackingModeQueue
	}
	return v
}

func ValidStackingMode(raw string) bool {
	switch NormalizeStackingMode(raw) {
	case StackingModeQueue, StackingModeParallel:
		return true
	default:
		return false
	}
}

func (p SubscriptionPlan) NormalizedQuotaUnit() string {
	return NormalizeQuotaUnit(p.QuotaUnit)
}

func (p SubscriptionPlan) NormalizedStackingMode() string {
	return NormalizeStackingMode(p.StackingMode)
}

func (p SubscriptionPlan) NormalizedOutputTokenWeight() int64 {
	if p.OutputTokenWeight <= 0 {
		return 1
	}
	return p.OutputTokenWeight
}

func (p SubscriptionPlan) WeightForModel(modelID string) int64 {
	if len(p.ModelWeights) == 0 {
		return 1
	}
	modelID = strings.TrimSpace(modelID)
	if w, ok := p.ModelWeights[modelID]; ok && w > 0 {
		return w
	}
	if w, ok := p.ModelWeights["*"]; ok && w > 0 {
		return w
	}
	return 1
}

func (p SubscriptionPlan) Validate() error {
	if p.Name == "" || p.PriceMicro < 0 || p.DurationDays < 1 || p.DurationDays > 3650 {
		return fmt.Errorf("%w: plan name, nonnegative price, and valid duration_days required", ErrInvalidConfig)
	}
	unit := NormalizeQuotaUnit(p.QuotaUnit)
	if !ValidQuotaUnit(unit) {
		return fmt.Errorf("%w: quota_unit must be money, tokens, or requests", ErrInvalidConfig)
	}
	stacking := NormalizeStackingMode(p.StackingMode)
	if !ValidStackingMode(stacking) {
		return fmt.Errorf("%w: stacking_mode must be queue or parallel", ErrInvalidConfig)
	}
	outWeight := p.OutputTokenWeight
	if outWeight == 0 {
		outWeight = 1
	}
	if outWeight < 1 || outWeight > MaxPlanOutputTokenWeight {
		return fmt.Errorf("%w: output_token_weight must be between 1 and %d", ErrInvalidConfig, MaxPlanOutputTokenWeight)
	}
	if unit != QuotaUnitTokens && outWeight != 1 {
		return fmt.Errorf("%w: output_token_weight is only valid when quota_unit is tokens", ErrInvalidConfig)
	}
	if p.QuotaTotal == nil && p.Quota5hMicro == nil && p.Quota7dMicro == nil {
		return fmt.Errorf("%w: at least one of quota_total, quota_5h_micro, or quota_7d_micro is required", ErrInvalidConfig)
	}
	if p.QuotaTotal != nil && *p.QuotaTotal <= 0 {
		return fmt.Errorf("%w: quota_total must be positive", ErrInvalidConfig)
	}
	if p.Quota5hMicro != nil && *p.Quota5hMicro <= 0 {
		return fmt.Errorf("%w: quota_5h_micro must be positive", ErrInvalidConfig)
	}
	if p.Quota7dMicro != nil && *p.Quota7dMicro <= 0 {
		return fmt.Errorf("%w: quota_7d_micro must be positive", ErrInvalidConfig)
	}
	if len(p.ModelWeights) > 0 {
		hasWildcard := len(p.ModelScope) == 0
		scopeSet := make(map[string]bool, len(p.ModelScope))
		for _, s := range p.ModelScope {
			s = strings.TrimSpace(s)
			if s == "*" {
				hasWildcard = true
			}
			if s != "" {
				scopeSet[s] = true
			}
		}
		for modelID, w := range p.ModelWeights {
			trimmed := strings.TrimSpace(modelID)
			if trimmed == "" || trimmed != modelID {
				return fmt.Errorf("%w: model_weights keys must be non-empty trimmed model IDs", ErrInvalidConfig)
			}
			if w < 1 || w > MaxPlanModelWeight {
				return fmt.Errorf("%w: model_weights[%s] must be between 1 and %d", ErrInvalidConfig, modelID, MaxPlanModelWeight)
			}
			if !hasWildcard && trimmed != "*" && !scopeSet[trimmed] {
				return fmt.Errorf("%w: model_weights[%s] is outside model_scope", ErrInvalidConfig, modelID)
			}
		}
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
	QuotaUnit          string    `json:"quota_unit,omitempty"`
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
	WindowTotal  *WindowUsage     `json:"window_total,omitempty"`
	Window5h     *WindowUsage     `json:"window_5h,omitempty"`
	Window7d     *WindowUsage     `json:"window_7d,omitempty"`
}

type ScheduledEntitlementSummary struct {
	Subscription UserSubscription `json:"subscription"`
	Plan         SubscriptionPlan `json:"plan"`
}

// QuotaExceededError describes which subscription window blocked a request and when it resets or expires.
type QuotaExceededError struct {
	QuotaUnit           string
	LimitingWindow      string
	ResetsAt            time.Time
	RemainingMicro      int64
	RequiredMicro       int64
	WalletOptInRequired bool
}

func (e *QuotaExceededError) Error() string {
	unit := NormalizeQuotaUnit(e.QuotaUnit)
	if e.LimitingWindow == WindowKindTotal {
		return fmt.Sprintf("subscription %s (%s) quota exhausted; expires at %s", e.LimitingWindow, unit, e.ResetsAt.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("subscription %s (%s) quota exceeded; resets at %s", e.LimitingWindow, unit, e.ResetsAt.UTC().Format(time.RFC3339))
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
	Kind               string     `json:"kind"`
	AmountMicro        int64      `json:"amount_micro,omitempty"`
	PlanID             string     `json:"plan_id,omitempty"`
	PlanName           string     `json:"plan_name,omitempty"`
	SubscriptionID     string     `json:"subscription_id,omitempty"`
	SubscriptionStatus string     `json:"subscription_status,omitempty"`
	StartsAt           *time.Time `json:"starts_at,omitempty"`
	ExpiresAt          *time.Time `json:"expires_at,omitempty"`
	QuotaUnit          string     `json:"quota_unit,omitempty"`
	QuotaTotal         *int64     `json:"quota_total,omitempty"`
	Quota5hMicro       *int64     `json:"quota_5h_micro,omitempty"`
	Quota7dMicro       *int64     `json:"quota_7d_micro,omitempty"`
	StackingMode       string     `json:"stacking_mode,omitempty"`
	BalanceAfterMicro  int64      `json:"balance_after_micro,omitempty"`
	RepaidDebtMicro    int64      `json:"repaid_debt_micro,omitempty"`
	RemainingDebt      int64      `json:"remaining_debt_micro,omitempty"`
}

type RedeemCodeInspection struct {
	Valid            bool       `json:"valid"`
	Status           string     `json:"status"`
	BatchID          string     `json:"batch_id,omitempty"`
	CodeHint         string     `json:"code_hint,omitempty"`
	Kind             string     `json:"kind,omitempty"`
	AmountMicro      *int64     `json:"amount_micro,omitempty"`
	PlanID           string     `json:"plan_id,omitempty"`
	PlanName         string     `json:"plan_name,omitempty"`
	QuotaUnit        string     `json:"quota_unit,omitempty"`
	QuotaTotal       *int64     `json:"quota_total,omitempty"`
	Quota5hMicro     *int64     `json:"quota_5h_micro,omitempty"`
	Quota7dMicro     *int64     `json:"quota_7d_micro,omitempty"`
	StackingMode     string     `json:"stacking_mode,omitempty"`
	DurationDays     int64      `json:"duration_days,omitempty"`
	CodeExpiresAt    *time.Time `json:"code_expires_at,omitempty"`
	RedeemedByUserID string     `json:"redeemed_by_user_id,omitempty"`
	RedeemedByEmail  string     `json:"redeemed_by_email,omitempty"`
	RedeemedAt       *time.Time `json:"redeemed_at,omitempty"`
}

type RedeemCodeRevokeResult struct {
	Revoked  bool   `json:"revoked"`
	BatchID  string `json:"batch_id,omitempty"`
	CodeHint string `json:"code_hint,omitempty"`
	Status   string `json:"status"`
}

type HeadlessProvisionResult struct {
	User   User         `json:"user"`
	Key    APIKey       `json:"key"`
	Secret string       `json:"secret"`
	Redeem RedeemResult `json:"redeem"`
}

type BatchProvisionItem struct {
	UserID         string    `json:"user_id"`
	Email          string    `json:"email"`
	KeyID          string    `json:"key_id"`
	KeyPrefix      string    `json:"key_prefix"`
	Secret         string    `json:"secret"`
	SubscriptionID string    `json:"subscription_id"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type BatchProvisionResult struct {
	PlanID   string               `json:"plan_id"`
	PlanName string               `json:"plan_name"`
	Count    int                  `json:"count"`
	Items    []BatchProvisionItem `json:"items"`
	CSV      string               `json:"csv"`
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
