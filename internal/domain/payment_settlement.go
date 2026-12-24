package domain

import (
	"errors"
	"math/big"
)

var ErrPaymentReview = errors.New("payment requires manual reconciliation")

type CheckoutQuote struct {
	ID           string                 `json:"quote_id"`
	UserID       string                 `json:"-"`
	Kind         string                 `json:"kind"`
	PlanID       string                 `json:"plan_id,omitempty"`
	PlanRevision int64                  `json:"plan_revision,string,omitempty"`
	Currency     Currency               `json:"currency"`
	Amount       int64                  `json:"amount_micro,string"`
	Unit         int64                  `json:"unit_micro,string"`
	Settlement   PaymentSettlementQuote `json:"settlement"`
}

type PaymentSettlementQuote struct {
	Generation int64    `json:"ledger_generation"`
	Currency   Currency `json:"currency"`
	Amount     int64    `json:"amount_micro,string"`
	RatePPM    int64    `json:"rate_ppm,string"`
	RateSource string   `json:"rate_source,omitempty"`
	ExpiresAt  int64    `json:"expires_at,omitempty"`
}

// The exchange ratio maps the charged currency to the ledger currency.
func (q CheckoutQuote) ratio() (int64, int64) {
	if q.Currency == q.Settlement.Currency {
		return 1, 1
	}
	if q.Currency == CNY {
		return FXScale, q.Settlement.RatePPM
	}
	return q.Settlement.RatePPM, FXScale
}

func CheckoutEquivalent(q CheckoutQuote) int64 {
	num, den := q.ratio()
	if den <= 0 {
		return 0
	}
	value := new(big.Int).Mul(big.NewInt(q.Amount), big.NewInt(num))
	value.Quo(value, big.NewInt(den))
	if !value.IsInt64() {
		return 0
	}
	return value.Int64()
}

// Round the published plan price up to the next whole channel unit.
func CheckoutCharge(q CheckoutQuote) int64 {
	num, den := q.ratio()
	if q.Unit <= 0 || num <= 0 || den <= 0 {
		return 0
	}
	cost := new(big.Int).Mul(big.NewInt(q.Settlement.Amount), big.NewInt(den))
	step := new(big.Int).Mul(big.NewInt(q.Unit), big.NewInt(num))
	cost.Add(cost, new(big.Int).Sub(step, big.NewInt(1)))
	cost.Quo(cost, step).Mul(cost, big.NewInt(q.Unit))
	if !cost.IsInt64() {
		return 0
	}
	return cost.Int64()
}
