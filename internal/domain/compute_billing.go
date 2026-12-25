package domain

import (
	"fmt"
	"regexp"
	"time"
)

const ComputeDriverRunpod ComputeDriverType = "runpod"

const (
	BillingPending = "pending"
	BillingSynced  = "synced"
	BillingFailed  = "failed"

	BillingDetailAvailable    = "available"
	BillingDetailNoPermission = "no_permission"
	BillingDetailUnavailable  = "unavailable"
	BillingDetailError        = "error"

	BillingMetered  = "metered"
	BillingAdjusted = "adjusted"
)

type ComputeBillingConnectionState struct {
	SyncState     string     `json:"sync_state"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
	LastAttemptAt *time.Time `json:"last_attempt_at,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
}

type ComputeBillingBreakdown struct {
	Kind  string `json:"kind"`
	Micro int64  `json:"micro,string"`
}

type ComputeBillingSummary struct {
	AmountBasis      string                    `json:"amount_basis"`
	Currency         Currency                  `json:"currency"`
	MeteredMicro     int64                     `json:"metered_micro,string"`
	AdjustmentsMicro int64                     `json:"adjustments_micro,string"`
	AdjustedMicro    int64                     `json:"adjusted_micro,string"`
	BreakdownMicro   []ComputeBillingBreakdown `json:"breakdown_micro,omitempty"`
}

type ComputeBillingResourceItem struct {
	ResourceKind string `json:"resource_kind"`
	ResourceID   string `json:"resource_id,omitempty"`
	Environment  string `json:"environment,omitempty"`
	MeteredMicro int64  `json:"metered_micro,string"`
}

type ComputeBillingPeriodSnapshot struct {
	Driver           ComputeDriverType            `json:"driver"`
	BillingAccountID string                       `json:"billing_account_id,omitempty"`
	Period           string                       `json:"period"`
	IsCurrentPeriod  bool                         `json:"is_current_period"`
	Settled          bool                         `json:"settled"`
	DetailStatus     string                       `json:"detail_status"`
	Summary          *ComputeBillingSummary       `json:"summary"`
	Resources        []ComputeBillingResourceItem `json:"resources,omitempty"`
	ComputeBillingConnectionState
}

var billingIdentityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func ValidComputeBillingID(id string) bool { return billingIdentityPattern.MatchString(id) }

func ComputeBillingMonth(period string, now time.Time) (time.Time, error) {
	month, err := time.Parse("2006-01", period)
	if err != nil || month.Year() < 2000 || month.Format("2006-01") != period || month.After(now) {
		return time.Time{}, fmt.Errorf("%w: expected a past or current UTC month (YYYY-MM)", ErrInvalidConfig)
	}
	return month, nil
}
