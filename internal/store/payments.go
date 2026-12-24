package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type storedPaymuxSettings struct {
	CurrencyUnits map[domain.Currency]int64 `json:"currency_units,omitempty"`
	Enabled       bool                      `json:"enabled"`
	Endpoint      string                    `json:"endpoint"`
	SecretEnc     string                    `json:"secret_enc"`
}

func (s *Store) PaymuxSettings(ctx context.Context, includeSecret bool) (domain.PaymuxSettings, error) {
	return s.loadPaymuxSettingFrom(ctx, s.db, includeSecret)
}

func (s *Store) loadPaymuxSettingFrom(ctx context.Context, db rowReader, includeSecret bool) (domain.PaymuxSettings, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = 'paymux'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.PaymuxSettings{}, nil
	}
	if err != nil {
		return domain.PaymuxSettings{}, err
	}
	var st storedPaymuxSettings
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return domain.PaymuxSettings{}, fmt.Errorf("decode paymux settings: %w", err)
	}
	out := domain.PaymuxSettings{
		CurrencyUnits: st.CurrencyUnits,
		Enabled:       st.Enabled,
		Endpoint:      st.Endpoint,
		HasSecret:     st.SecretEnc != "",
	}
	if includeSecret && st.SecretEnc != "" {
		plain, err := s.decryptSecret(st.SecretEnc)
		if err != nil {
			return domain.PaymuxSettings{}, err
		}
		out.Secret = plain
	}
	return out, nil
}

func (s *Store) SavePaymuxSettings(ctx context.Context, actor domain.Actor, cfg domain.PaymuxSettings, keepSecret bool) (domain.PaymuxSettings, error) {
	existing, err := s.PaymuxSettings(ctx, true)
	if err != nil {
		return domain.PaymuxSettings{}, err
	}
	cfg.Endpoint = strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if keepSecret {
		cfg.Secret = existing.Secret
	}
	if err := cfg.Validate(); err != nil {
		return domain.PaymuxSettings{}, err
	}
	enc, err := s.encryptSecret(cfg.Secret)
	if err != nil {
		return domain.PaymuxSettings{}, err
	}
	payload, err := json.Marshal(storedPaymuxSettings{
		CurrencyUnits: cfg.CurrencyUnits,
		Enabled:       cfg.Enabled,
		Endpoint:      cfg.Endpoint,
		SecretEnc:     enc,
	})
	if err != nil {
		return domain.PaymuxSettings{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.PaymuxSettings{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO settings (key, value_json, revision, updated_by, updated_at)
		VALUES ('paymux', ?, 1, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value_json = excluded.value_json,
			revision = settings.revision + 1,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`), string(payload), actor.UserID, now); err != nil {
		return domain.PaymuxSettings{}, err
	}
	if err := s.audit(ctx, tx, actor, "settings.paymux.update", "paymux", map[string]any{
		"enabled":    cfg.Enabled,
		"endpoint":   cfg.Endpoint,
		"has_secret": enc != "",
	}); err != nil {
		return domain.PaymuxSettings{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.PaymuxSettings{}, err
	}
	return s.PaymuxSettings(ctx, false)
}

func (s *Store) GuardrailsSettings(ctx context.Context) (domain.GuardrailsSettings, error) {
	return s.GuardrailsSettingsWithSecret(ctx, false)
}

func (s *Store) SaveGuardrailsSettings(ctx context.Context, actor domain.Actor, cfg domain.GuardrailsSettings) (domain.GuardrailsSettings, error) {
	return s.SaveGuardrailsSettingsWithSecret(ctx, actor, cfg, true)
}

func (s *Store) CreatePaymentOrder(ctx context.Context, o domain.PaymentOrder) (domain.PaymentOrder, error) {
	return s.createPaymentOrder(ctx, o, nil, nil)
}

func (s *Store) CreateQuotedPaymentOrder(ctx context.Context, o domain.PaymentOrder, quote domain.PaymentSettlementQuote) (domain.PaymentOrder, error) {
	return s.createPaymentOrder(ctx, o, &quote, nil)
}

func (s *Store) createPaymentOrder(ctx context.Context, o domain.PaymentOrder, quote *domain.PaymentSettlementQuote, checkout *domain.CheckoutQuote) (domain.PaymentOrder, error) {
	if o.UserID == "" || !o.Currency.Valid() || o.AmountMicro <= 0 {
		return domain.PaymentOrder{}, fmt.Errorf("%w: invalid payment order", domain.ErrInvalidConfig)
	}
	if o.Kind != "topup" && o.Kind != "plan" {
		return domain.PaymentOrder{}, fmt.Errorf("%w: order kind must be topup or plan", domain.ErrInvalidConfig)
	}
	if o.ID == "" {
		o.ID = newID("ord")
	}
	o.Status = "pending"
	o.CreatedAt = time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	defer tx.Rollback()
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return domain.PaymentOrder{}, err
	}
	if checkout != nil {
		if err := s.claimCheckout(ctx, tx, *checkout, o.CreatedAt); err != nil {
			return domain.PaymentOrder{}, err
		}
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO payment_orders (id, user_id, kind, plan_id, plan_revision, amount_micro, currency, status, provider_ref, checkout_url, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', NULL, NULL, ?)
	`), o.ID, o.UserID, o.Kind, o.PlanID, o.PlanRevision, o.AmountMicro, string(o.Currency), s.nowParam(o.CreatedAt))
	if err != nil {
		return domain.PaymentOrder{}, classifyDBErr(err)
	}
	if quote != nil {
		if err := s.writePaymentQuote(ctx, tx, o, *quote, checkout); err != nil {
			return domain.PaymentOrder{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.PaymentOrder{}, err
	}
	return s.GetPaymentOrder(ctx, o.ID)
}

func (s *Store) SetPaymentOrderCheckout(ctx context.Context, orderID, providerRef, checkoutURL string) (domain.PaymentOrder, error) {
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE payment_orders SET provider_ref = NULLIF(?, ''), checkout_url = NULLIF(?, '')
		WHERE id = ? AND status = 'pending'
	`), strings.TrimSpace(providerRef), strings.TrimSpace(checkoutURL), strings.TrimSpace(orderID))
	if err != nil {
		return domain.PaymentOrder{}, classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.PaymentOrder{}, domain.ErrNotFound
	}
	return s.GetPaymentOrder(ctx, orderID)
}

func (s *Store) GetPaymentOrder(ctx context.Context, id string) (domain.PaymentOrder, error) {
	q := s.rebind(`
		SELECT id, user_id, kind, plan_id, plan_revision, amount_micro, currency, status, provider_ref, checkout_url, created_at, paid_at
		FROM payment_orders WHERE id = ?
	`)
	return scanPaymentOrder(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListPaymentOrders(ctx context.Context, userID string, limit int) ([]domain.PaymentOrder, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.rebind(`
		SELECT id, user_id, kind, plan_id, plan_revision, amount_micro, currency, status, provider_ref, checkout_url, created_at, paid_at
		FROM payment_orders WHERE user_id = ?
		ORDER BY created_at DESC LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, strings.TrimSpace(userID), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.PaymentOrder{}
	for rows.Next() {
		o, err := scanPaymentOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func scanPaymentOrder(sc rowScanner) (domain.PaymentOrder, error) {
	var (
		o       domain.PaymentOrder
		planID  sql.NullString
		planRev sql.NullInt64
		cur     string
		pRef    sql.NullString
		chkURL  sql.NullString
		ca, pa  any
	)
	err := sc.Scan(&o.ID, &o.UserID, &o.Kind, &planID, &planRev, &o.AmountMicro, &cur, &o.Status, &pRef, &chkURL, &ca, &pa)
	if err == sql.ErrNoRows {
		return domain.PaymentOrder{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	o.Currency = domain.Currency(cur)
	if planID.Valid {
		v := planID.String
		o.PlanID = &v
	}
	if planRev.Valid {
		v := planRev.Int64
		o.PlanRevision = &v
	}
	if pRef.Valid {
		v := pRef.String
		o.ProviderRef = &v
	}
	if chkURL.Valid {
		v := chkURL.String
		o.CheckoutURL = &v
	}
	o.CreatedAt = parseSQLTime(ca)
	o.PaidAt = parseNullableSQLTime(pa)
	return o, nil
}

// WebhookResult reports the outcome of applying a signed paymux webhook event.
type WebhookResult struct {
	Duplicate      bool   `json:"duplicate"`
	OrderID        string `json:"order_id"`
	Status         string `json:"status"`
	SubscriptionID string `json:"subscription_id,omitempty"`
}

// ApplyPaymentWebhook enforces strict idempotency, amount+currency verification, and
// atomic wallet credit (auto-repaying debt) or subscription plan grant inside one tx.
func (s *Store) ApplyPaymentWebhook(ctx context.Context, ev domain.PaymentWebhookPayload, payloadSHA256 string) (WebhookResult, error) {
	return s.applyPaymentWebhook(ctx, ev, payloadSHA256, time.Time{})
}

func (s *Store) ApplyReceivedPaymentWebhook(ctx context.Context, ev domain.PaymentWebhookPayload, payloadSHA256 string, received time.Time) (WebhookResult, error) {
	if received.IsZero() {
		return WebhookResult{}, domain.ErrInvalidConfig
	}
	return s.applyPaymentWebhook(ctx, ev, payloadSHA256, received)
}

func (s *Store) applyPaymentWebhook(ctx context.Context, ev domain.PaymentWebhookPayload, payloadSHA256 string, received time.Time) (WebhookResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WebhookResult{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return WebhookResult{}, err
	}

	// 1. Strictly idempotent replay check via event_id PK.
	var priorOrderID, priorHash string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT order_id, payload_sha256 FROM payment_webhook_events WHERE event_id = ?`), ev.EventID).Scan(&priorOrderID, &priorHash)
	if err == nil {
		if priorHash != payloadSHA256 || priorOrderID != ev.OrderID {
			return WebhookResult{}, domain.ErrConflict
		}
		return s.duplicatePayment(ctx, tx, priorOrderID, received)
	}
	if err != sql.ErrNoRows {
		return WebhookResult{}, err
	}

	// 2. Lock target order row.
	q := s.rebind(`SELECT id, user_id, kind, plan_id, plan_revision, amount_micro, currency, status FROM payment_orders WHERE id = ?`)
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE`
	}
	var (
		orderID, userID, kind, cur, status string
		planID                             sql.NullString
		planRev                            sql.NullInt64
		amountMicro                        int64
	)
	if err := tx.QueryRowContext(ctx, q, ev.OrderID).Scan(&orderID, &userID, &kind, &planID, &planRev, &amountMicro, &cur, &status); err != nil {
		if err == sql.ErrNoRows {
			return WebhookResult{}, domain.ErrNotFound
		}
		return WebhookResult{}, err
	}

	now := time.Now().UTC()
	eventInsert, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO payment_webhook_events (event_id, order_id, payload_sha256, received_at)
		VALUES (?, ?, ?, ?) ON CONFLICT (event_id) DO NOTHING
	`), ev.EventID, orderID, payloadSHA256, s.nowParam(receiptTime(received, now)))
	if err != nil {
		return WebhookResult{}, classifyDBErr(err)
	}
	n, err := eventInsert.RowsAffected()
	if err != nil {
		return WebhookResult{}, err
	}
	if n == 0 {
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT order_id, payload_sha256 FROM payment_webhook_events WHERE event_id = ?`), ev.EventID).Scan(&priorOrderID, &priorHash)
		if err != nil {
			return WebhookResult{}, err
		}
		if priorOrderID != ev.OrderID || priorHash != payloadSHA256 {
			return WebhookResult{}, domain.ErrConflict
		}
		return s.duplicatePayment(ctx, tx, priorOrderID, received)
	}

	mismatch := ev.AmountMicro != amountMicro || ev.Currency != domain.Currency(cur)
	if !received.IsZero() && ev.Status == "paid" && status != "pending" && (status != "paid" || mismatch) {
		return WebhookResult{}, domain.ErrPaymentReview
	}

	// Already finalized order -> record event and return 200 idempotent no-op.
	if status != "pending" {
		if err := tx.Commit(); err != nil {
			return WebhookResult{}, err
		}
		return WebhookResult{Duplicate: true, OrderID: orderID, Status: status}, nil
	}

	switch ev.Status {
	case "paid":
		if mismatch {
			if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE payment_orders SET status = 'amount_mismatch' WHERE id = ? AND status = 'pending'`), orderID); err != nil {
				return WebhookResult{}, err
			}
			if err := s.audit(ctx, tx, domain.Actor{UserID: "paymux"}, "payment.amount_mismatch", orderID, map[string]any{
				"expected_amount_micro": amountMicro,
				"received_amount_micro": ev.AmountMicro,
				"expected_currency":     cur,
				"received_currency":     ev.Currency,
				"event_id":              ev.EventID,
			}); err != nil {
				return WebhookResult{}, err
			}
			if err := tx.Commit(); err != nil {
				return WebhookResult{}, err
			}
			return WebhookResult{OrderID: orderID, Status: "amount_mismatch"}, domain.ErrOrderAmountMismatch
		}

		quote, err := s.paymentSettlementQuote(ctx, tx, orderID, domain.Currency(cur), amountMicro, receiptTime(received, now))
		if err != nil {
			return WebhookResult{}, err
		}

		paidAt := ev.PaidAt.UTC()
		if paidAt.IsZero() {
			paidAt = receiptTime(received, now)
		}
		res, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE payment_orders
			SET status = 'paid', provider_ref = COALESCE(NULLIF(?, ''), provider_ref), paid_at = ?
			WHERE id = ? AND status = 'pending'
		`), strings.TrimSpace(ev.ProviderRef), s.nowParam(paidAt), orderID)
		if err != nil {
			return WebhookResult{}, classifyDBErr(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return WebhookResult{}, domain.ErrConflict
		}

		out := WebhookResult{OrderID: orderID, Status: "paid"}
		var adjust AdjustResult
		if kind == "topup" {
			adjust, err = s.adjustBalanceTx(ctx, tx, domain.Actor{UserID: "paymux"}, userID, quote.Amount, "topup", "payment order "+orderID, "payment:"+orderID)
			if err != nil {
				return WebhookResult{}, err
			}
		} else {
			if quote.Generation > 1 && cur == string(domain.CNY) {
				if err := tx.QueryRowContext(ctx, s.rebind("SELECT COALESCE((SELECT plan_revision FROM migrated_payments WHERE order_id=? AND ledger_generation=?), (SELECT plan_revision FROM payment_orders WHERE id=?))"), orderID, quote.Generation, orderID).Scan(&planRev.Int64); err != nil {
					return WebhookResult{}, err
				}
			}
			subID, err := s.fulfilPlanTx(ctx, tx, userID, planID.String, planRev.Int64, "payment", orderID, paidAt, !received.IsZero() || quote.ExpiresAt > 0)
			if err != nil {
				return WebhookResult{}, err
			}
			out.SubscriptionID = subID
		}
		if err := s.recordPaymentSettlement(ctx, tx, orderID, quote, adjust); err != nil {
			return WebhookResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return WebhookResult{}, err
		}
		return out, nil

	case "failed", "expired":
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE payment_orders SET status = ? WHERE id = ? AND status = 'pending'`), ev.Status, orderID); err != nil {
			return WebhookResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return WebhookResult{}, err
		}
		return WebhookResult{OrderID: orderID, Status: ev.Status}, nil

	default:
		return WebhookResult{}, fmt.Errorf("%w: unsupported webhook status %q", domain.ErrInvalidConfig, ev.Status)
	}
}
