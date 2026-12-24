package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) SaveCheckoutQuote(ctx context.Context, q domain.CheckoutQuote, now time.Time) (domain.CheckoutQuote, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return q, err
	}
	defer tx.Rollback()
	q.ID = newID("quote")
	data, err := json.Marshal(q)
	if err != nil {
		return q, err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("DELETE FROM payment_checkout_quotes WHERE expires_at<=?"), now.Unix()); err != nil {
		return q, err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO payment_checkout_quotes(id,user_id,payload,expires_at) VALUES(?,?,?,?)"), q.ID, q.UserID, string(data), q.Settlement.ExpiresAt); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) CheckoutQuote(ctx context.Context, user, id string) (domain.CheckoutQuote, error) {
	var q domain.CheckoutQuote
	var raw string
	err := s.db.QueryRowContext(ctx, s.rebind("SELECT payload FROM payment_checkout_quotes WHERE id=? AND user_id=?"), id, user).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return q, domain.ErrConflict
	}
	if err != nil {
		return q, err
	}
	if err = json.Unmarshal([]byte(raw), &q); err != nil {
		return q, err
	}
	q.UserID = user
	return q, nil
}

func (s *Store) ConfirmCheckout(ctx context.Context, q domain.CheckoutQuote) (domain.PaymentOrder, error) {
	o := domain.PaymentOrder{UserID: q.UserID, Kind: q.Kind, Currency: q.Currency, AmountMicro: q.Amount}
	if q.Kind == "plan" {
		o.PlanID = &q.PlanID
		o.PlanRevision = &q.PlanRevision
	}
	return s.createPaymentOrder(ctx, o, &q.Settlement, &q)
}

func (s *Store) claimCheckout(ctx context.Context, tx *sql.Tx, q domain.CheckoutQuote, now time.Time) error {
	data, err := json.Marshal(q)
	if err != nil {
		return err
	}
	stmt := s.rebind("DELETE FROM payment_checkout_quotes WHERE id=? AND user_id=? AND payload=? AND expires_at>?")
	result, err := tx.ExecContext(ctx, stmt, q.ID, q.UserID, string(data), now.Unix())
	if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
		return err
	}
	cfg, err := s.loadPaymuxSettingFrom(ctx, tx, false)
	if err != nil {
		return err
	}
	if !cfg.Enabled || q.Unit <= 0 || cfg.CurrencyUnits[q.Currency] != q.Unit {
		return domain.ErrConflict
	}
	if q.Kind == "plan" {
		var revision, price int64
		var enabled bool
		err = tx.QueryRowContext(ctx, s.rebind("SELECT revision,price_micro,enabled FROM subscription_plans WHERE id=? ORDER BY revision DESC LIMIT 1"), q.PlanID).Scan(&revision, &price, &enabled)
		if err != nil {
			return err
		}
		if !enabled || revision != q.PlanRevision || price != q.Settlement.Amount {
			return domain.ErrConflict
		}
	}
	return nil
}
