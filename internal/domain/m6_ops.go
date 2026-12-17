package domain

import "time"

const (
	APIKeyStatusActive   = "active"
	APIKeyStatusDisabled = "disabled"
	APIKeyStatusRevoked  = "revoked"
)

const (
	RedeemCodeStatusUnused   = "unused"
	RedeemCodeStatusRedeemed = "redeemed"
	RedeemCodeStatusRevoked  = "revoked"
)

// APIKeyStatusResult is the minimal response returned by key status transitions.
type APIKeyStatusResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// RedeemCodeRow is one individual code row joined with its batch and redeemer.
// It intentionally carries only code_hint so code_hash is never serializable.
type RedeemCodeRow struct {
	CodeHint        string     `json:"code_hint"`
	BatchID         string     `json:"batch_id"`
	Kind            string     `json:"kind"`
	AmountMicro     *int64     `json:"amount_micro"`
	PlanID          *string    `json:"plan_id"`
	Status          string     `json:"status"`
	RedeemedByEmail *string    `json:"redeemed_by_email"`
	RedeemedAt      *time.Time `json:"redeemed_at"`
	CodeExpiresAt   *time.Time `json:"code_expires_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

// RedeemCodeFilter filters the paged individual redeem-code listing.
type RedeemCodeFilter struct {
	BatchID string
	Status  string
	Limit   int
	Offset  int
}

// RedeemCodePage is the paged individual redeem-code listing envelope.
type RedeemCodePage struct {
	Items []RedeemCodeRow `json:"items"`
	Total int64           `json:"total"`
}
