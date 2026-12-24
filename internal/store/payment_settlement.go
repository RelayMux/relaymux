package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
		q = domain.PaymentSettlementQuote{Generation: m.Generation, Currency: currency, Amount: amount}
	} else if err != nil {
		return q, err
	}
	cfg, err := loadCommerce(ctx, tx)
	if err != nil {
		return q, err
	}
	if q.Generation != m.Generation || cfg.BaseCurrency.Valid() && cfg.BaseCurrency != q.Currency || q.ExpiresAt != 0 && at.Unix() > q.ExpiresAt {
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

func (s *Store) writePaymentQuote(ctx context.Context, tx *sql.Tx, id string, q domain.PaymentSettlementQuote) error {
	if !q.Currency.Valid() || q.Generation <= 0 || q.Amount <= 0 {
		return fmt.Errorf("%w: invalid payment settlement quote", domain.ErrInvalidConfig)
	}
	_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO payment_order_settlement_quotes
		(order_id, ledger_generation, currency, amount_micro, rate_ppm, rate_source, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		id, q.Generation, q.Currency, q.Amount, q.RatePPM, q.RateSource, q.ExpiresAt)
	return err
}
