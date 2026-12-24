package payment

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type Inbox struct {
	store         *store.PaymentInbox
	webhookSecret string
	receiptSecret string
	now           func() time.Time
}

func NewInbox(st *store.PaymentInbox, webhookSecret, receiptSecret string) (*Inbox, error) {
	if st == nil || len(webhookSecret) == 0 || len(receiptSecret) < 32 || webhookSecret == receiptSecret {
		return nil, fmt.Errorf("%w: separate persistent inbox and receipt credential required", domain.ErrInvalidConfig)
	}
	return &Inbox{store: st, webhookSecret: webhookSecret, receiptSecret: receiptSecret, now: time.Now}, nil
}

func (i *Inbox) Receive(ctx context.Context, eventID, timestamp, signature string, raw []byte) (store.WebhookResult, error) {
	at := i.now().UTC()
	if err := VerifySignature(i.webhookSecret, timestamp, signature, raw, at); err != nil {
		return store.WebhookResult{}, err
	}
	ev, digest, err := decodePaymentWebhook(eventID, raw)
	if err != nil {
		return store.WebhookResult{}, err
	}
	if len(ev.EventID) > 256 || len(ev.OrderID) > 256 {
		return store.WebhookResult{}, domain.ErrInvalidConfig
	}
	r := store.PaymentReceipt{EventID: ev.EventID, OrderID: ev.OrderID, SHA256: digest, ReceivedUnix: at.Unix(), Raw: raw}
	r.Seal = i.seal(r)
	duplicate, err := i.store.SaveReceipt(ctx, r)
	if err != nil {
		return store.WebhookResult{}, err
	}
	return store.WebhookResult{OrderID: ev.OrderID, Duplicate: duplicate, Status: "received"}, nil
}

func (i *Inbox) seal(r store.PaymentReceipt) string {
	// Bind the receipt time and ids as well as the raw request's digest.
	raw := []byte(fmt.Sprintf("%q\n%q\n%s", r.EventID, r.OrderID, r.SHA256))
	return SignPayload(i.receiptSecret, strconv.FormatInt(r.ReceivedUnix, 10), raw)
}

// Drain settles verified receipts without reusing the external signature's
// delivery window. A failed acknowledgement leaves the receipt retryable.
func (i *Inbox) Drain(ctx context.Context, ledger *store.Store) (int, error) {
	pending, err := i.store.PendingReceipts(ctx, 100)
	if err != nil {
		return 0, err
	}
	processed := 0
	var failures []error
	for _, receipt := range pending {
		code, review, err := i.settleReceipt(ctx, ledger, receipt)
		if err == nil {
			err = i.store.FinishReceipt(ctx, receipt, review, code)
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		processed++
	}
	return processed, errors.Join(failures...)
}

func (i *Inbox) settleReceipt(ctx context.Context, ledger *store.Store, r store.PaymentReceipt) (string, bool, error) {
	ev, digest, err := decodePaymentWebhook(r.EventID, r.Raw)
	if err != nil || digest != r.SHA256 || ev.OrderID != r.OrderID || !hmac.Equal([]byte(i.seal(r)), []byte(r.Seal)) {
		return "integrity_failure", true, nil
	}
	result, err := ledger.ApplyReceivedPaymentWebhook(ctx, ev, digest, time.Unix(r.ReceivedUnix, 0).UTC())
	switch {
	case errors.Is(err, domain.ErrOrderAmountMismatch):
		return "amount_mismatch", true, nil
	case errors.Is(err, domain.ErrPaymentReview), errors.Is(err, domain.ErrConflict):
		return "order_state_conflict", true, nil
	case errors.Is(err, domain.ErrInvalidConfig):
		return "invalid_event", true, nil
	case err != nil:
		return "", false, err
	default:
		return result.Status, false, nil
	}
}
