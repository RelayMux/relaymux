package store

import (
	"context"
	"math/big"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type CurrencyPaymentTotals struct {
	Receipts            map[domain.Currency]string `json:"receipts_micro"`
	PlanRevenue         map[domain.Currency]string `json:"plan_revenue_micro"`
	TopupAmount         map[domain.Currency]string `json:"topup_amount_micro"`
	DebtRepaid          map[domain.Currency]string `json:"debt_repaid_micro"`
	WalletCredit        map[domain.Currency]string `json:"wallet_credit_micro"`
	LegacyWalletUnknown int64                      `json:"legacy_wallet_split_unknown"`
}

func (s *Store) PaymentCurrencyTotals(ctx context.Context, start time.Time) (CurrencyPaymentTotals, error) {
	o := CurrencyPaymentTotals{Receipts: map[domain.Currency]string{}, PlanRevenue: map[domain.Currency]string{},
		TopupAmount: map[domain.Currency]string{}, DebtRepaid: map[domain.Currency]string{}, WalletCredit: map[domain.Currency]string{}}
	q := s.rebind(`SELECT o.kind, o.currency, o.amount_micro, COALESCE(f.currency, o.currency),
		COALESCE(f.amount_micro, o.amount_micro), COALESCE(f.debt_repaid_micro, 0),
		COALESCE(f.wallet_credit_micro, 0), f.order_id IS NOT NULL
		FROM payment_orders o LEFT JOIN payment_settlement_facts f ON f.order_id = o.id
		WHERE o.status = 'paid' AND COALESCE(o.paid_at, o.created_at) >= ?`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(start.UTC()))
	if err != nil {
		return o, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var received, accounting domain.Currency
		var amount, equivalent, debt, wallet int64
		var haveSplit bool
		if err := rows.Scan(&kind, &received, &amount, &accounting, &equivalent, &debt, &wallet, &haveSplit); err != nil {
			return o, err
		}
		if !received.Valid() || !accounting.Valid() {
			return o, domain.ErrInvalidConfig
		}
		addPaymentTotal(o.Receipts, received, amount)
		if kind == "plan" {
			addPaymentTotal(o.PlanRevenue, accounting, equivalent)
			continue
		}
		addPaymentTotal(o.TopupAmount, accounting, equivalent)
		if haveSplit {
			addPaymentTotal(o.DebtRepaid, accounting, debt)
			addPaymentTotal(o.WalletCredit, accounting, wallet)
		} else {
			o.LegacyWalletUnknown++
		}
	}
	return o, rows.Err()
}

func addPaymentTotal(totals map[domain.Currency]string, currency domain.Currency, amount int64) {
	total := big.NewInt(amount)
	if existing, ok := new(big.Int).SetString(totals[currency], 10); ok {
		total.Add(total, existing)
	}
	totals[currency] = total.String()
}
