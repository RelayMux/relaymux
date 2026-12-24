package domain

import "errors"

var ErrPaymentReview = errors.New("payment requires manual reconciliation")

type PaymentSettlementQuote struct {
	Generation int64    `json:"ledger_generation"`
	Currency   Currency `json:"currency"`
	Amount     int64    `json:"amount_micro,string"`
	RatePPM    int64    `json:"rate_ppm,string"`
	RateSource string   `json:"rate_source,omitempty"`
	ExpiresAt  int64    `json:"expires_at,omitempty"`
}
