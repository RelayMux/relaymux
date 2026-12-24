package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func receiptTime(received, now time.Time) time.Time {
	if !received.IsZero() {
		return received
	}
	return now
}

func (s *Store) duplicatePayment(ctx context.Context, tx *sql.Tx, id string, received time.Time) (WebhookResult, error) {
	if !received.IsZero() {
		var status string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT status FROM payment_orders WHERE id = ?`), id).Scan(&status); err != nil {
			return WebhookResult{}, err
		}
		if status == "amount_mismatch" {
			return WebhookResult{}, domain.ErrOrderAmountMismatch
		}
	}
	return WebhookResult{Duplicate: true, OrderID: id, Status: "replayed"}, nil
}

func (s *Store) paymentSettlementQuote(ctx context.Context, tx *sql.Tx, order string, currency domain.Currency, amount int64, at time.Time) (domain.PaymentSettlementQuote, error) {
	var q domain.PaymentSettlementQuote
	m, err := readLedgerMaintenance(ctx, tx)
	if err != nil {
		return q, err
	}
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT ledger_generation, currency, amount_micro, rate_ppm, rate_source, expires_at
		FROM payment_order_settlement_quotes WHERE order_id = ?`), order).Scan(&q.Generation, &q.Currency, &q.Amount, &q.RatePPM, &q.RateSource, &q.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		q = domain.PaymentSettlementQuote{Generation: 1, Currency: currency, Amount: amount}
		if m.Generation > 1 && currency == domain.USD {
			return q, domain.ErrPaymentReview
		}
	} else if err != nil {
		return q, err
	}
	cfg, err := loadCommerce(ctx, tx)
	if err != nil {
		return q, err
	}
	if q.ExpiresAt != 0 && at.Unix() > q.ExpiresAt {
		return q, domain.ErrPaymentReview
	}
	if m.Generation > 1 && currency == domain.CNY && q.Generation != m.Generation {
		epoch, err := s.ledgerCurrencyFrom(ctx, tx)
		if err != nil {
			return q, err
		}
		err = tx.QueryRowContext(ctx, s.rebind("SELECT amount_micro FROM migrated_payments WHERE order_id=? AND ledger_generation=?"), order, m.Generation).Scan(&q.Amount)
		if errors.Is(err, sql.ErrNoRows) {
			return q, domain.ErrPaymentReview
		}
		if err != nil {
			return q, err
		}
		q.Generation, q.Currency, q.RatePPM, q.RateSource = epoch.Generation, epoch.Currency, epoch.RatePPM, epoch.RateSource
		var kind string
		if err := tx.QueryRowContext(ctx, s.rebind("SELECT kind FROM payment_orders WHERE id=?"), order).Scan(&kind); err != nil {
			return q, err
		}
		converted, _, err := convertLedgerMicro(amount, epoch.RatePPM, kind == "topup")
		if kind == "plan" {
			converted, err = nearestLedgerMicro(amount, epoch.RatePPM)
		}
		if err != nil || converted != q.Amount {
			return q, domain.ErrPaymentReview
		}
	}
	if q.Generation != m.Generation || cfg.BaseCurrency.Valid() && cfg.BaseCurrency != q.Currency {
		return q, domain.ErrPaymentReview
	}
	return q, nil
}

func (s *Store) recordPaymentSettlement(ctx context.Context, tx *sql.Tx, order string, quote domain.PaymentSettlementQuote, adjustment AdjustResult) error {
	_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO payment_settlement_facts
		(order_id, ledger_generation, currency, amount_micro, debt_repaid_micro, wallet_credit_micro)
		VALUES (?, ?, ?, ?, ?, ?)`), order, quote.Generation, quote.Currency, quote.Amount, adjustment.RepaidDebtMicro, adjustment.NetCreditedMicro)
	return err
}

func (s *Store) writePaymentQuote(ctx context.Context, tx *sql.Tx, order domain.PaymentOrder, q domain.PaymentSettlementQuote, checkout *domain.CheckoutQuote) error {
	if !q.Currency.Valid() || q.Generation <= 0 || q.Amount <= 0 {
		return fmt.Errorf("%w: invalid payment settlement quote", domain.ErrInvalidConfig)
	}
	state, err := readLedgerMaintenance(ctx, tx)
	if err != nil {
		return err
	}
	cfg, err := loadCommerce(ctx, tx)
	if err != nil {
		return err
	}
	if q.Generation != state.Generation || cfg.BaseCurrency != q.Currency {
		return fmt.Errorf("%w: payment quote denomination or ledger generation changed", domain.ErrConflict)
	}
	valid := validOrderEquivalent(order, q)
	if checkout != nil && order.Kind == "plan" {
		valid = domain.CheckoutCharge(*checkout) == order.AmountMicro
	}
	if !valid {
		return fmt.Errorf("%w: wallet credit does not match the locked receipt and FX", domain.ErrInvalidConfig)
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO payment_order_settlement_quotes
		(order_id, ledger_generation, currency, amount_micro, rate_ppm, rate_source, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		order.ID, q.Generation, q.Currency, q.Amount, q.RatePPM, q.RateSource, q.ExpiresAt)
	return err
}

func validOrderEquivalent(order domain.PaymentOrder, q domain.PaymentSettlementQuote) bool {
	if q.Currency == order.Currency {
		return q.RatePPM == 0 && q.Amount == order.AmountMicro
	}
	if q.RatePPM < domain.FXMinPPM || q.RatePPM > domain.FXMaxPPM || q.RateSource == "" {
		return false
	}
	num, den := q.RatePPM, domain.FXScale
	if order.Currency == domain.CNY {
		num, den = den, num
	}
	amount := new(big.Int).Mul(big.NewInt(order.AmountMicro), big.NewInt(num))
	amount.Quo(amount, big.NewInt(den))
	return amount.IsInt64() && amount.Int64() == q.Amount
}
