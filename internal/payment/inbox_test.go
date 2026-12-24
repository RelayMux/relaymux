package payment

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestInboxDelayedSettlementAndCommitReplay(t *testing.T) {
	ctx := t.Context()
	ledger := openPayStore(t)
	if _, err := ledger.SaveCommerceSettings(ctx, domain.Actor{UserID: "tester"}, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	user, err := ledger.CreateUser(ctx, domain.User{Email: "inbox@example.test", PasswordHash: "fixture", Role: domain.RoleUser, BalanceMicro: 1_000_000})
	if err != nil {
		t.Fatal(err)
	}
	key, err := ledger.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "test", KeyPrefix: "inbox-test", KeyHash: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.HoldBalance(ctx, store.HoldRequest{RequestID: "debt", UserID: user.ID, APIKeyID: key.ID, ModelID: "text", HoldMicro: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.SettleHold(ctx, "debt", 3_000_000, "fixture"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	quote := domain.PaymentSettlementQuote{Generation: 1, Currency: domain.USD, Amount: 10_000_000, RatePPM: 7_200_000,
		RateSource: "fixture migration rate", ExpiresAt: now.Add(10 * time.Minute).Unix()}
	order := domain.PaymentOrder{UserID: user.ID, Kind: "topup", Currency: domain.CNY, AmountMicro: 72_000_000}
	create := func() domain.PaymentOrder {
		t.Helper()
		row, err := ledger.CreateQuotedPaymentOrder(ctx, order, quote)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	first, bad, late := create(), create(), create()
	inboxFile := filepath.Join(t.TempDir(), "paymux-inbox.sqlite")
	webhookSecret, receiptSecret := rand.Text(), rand.Text()+rand.Text()
	connect := func() (*store.PaymentInbox, *Inbox) {
		t.Helper()
		st, err := store.OpenPaymentInbox(ctx, inboxFile)
		if err != nil {
			t.Fatal(err)
		}
		inbox, err := NewInbox(st, webhookSecret, receiptSecret)
		if err != nil {
			t.Fatal(err)
		}
		inbox.now = func() time.Time { return now }
		return st, inbox
	}
	inboxStore, inbox := connect()
	send := func(ev domain.PaymentWebhookPayload, sent time.Time) (store.WebhookResult, error) {
		t.Helper()
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		ts := strconv.FormatInt(sent.Unix(), 10)
		return inbox.Receive(ctx, ev.EventID, ts, SignPayload(webhookSecret, ts, raw), raw)
	}
	ev := domain.PaymentWebhookPayload{EventID: "first", OrderID: first.ID, Status: "paid", Currency: domain.CNY, AmountMicro: 72_000_000}
	if result, err := send(ev, now.Add(-6*time.Minute)); !errors.Is(err, domain.ErrWebhookSignature) {
		t.Fatalf("stale external delivery accepted: %+v %v", result, err)
	}
	if result, err := send(ev, now); err != nil || result.Status != "received" || result.Duplicate {
		t.Fatalf("first receipt: %+v %v", result, err)
	}
	if result, err := send(ev, now); err != nil || !result.Duplicate {
		t.Fatalf("duplicate receipt: %+v %v", result, err)
	}
	tampered := ev
	tampered.AmountMicro++
	if _, err := send(tampered, now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same event number with changed body: %v", err)
	}
	duplicate := ev
	duplicate.EventID = "other-event-same-order"
	if _, err := send(duplicate, now); err != nil {
		t.Fatal(err)
	}
	wrong := ev
	wrong.EventID, wrong.OrderID, wrong.Currency = "wrong", bad.ID, domain.USD
	if _, err := send(wrong, now); err != nil {
		t.Fatal(err)
	}
	if got, err := ledger.GetPaymentOrder(ctx, first.ID); err != nil || got.Status != "pending" {
		t.Fatalf("receipt touched the ledger: %+v %v", got, err)
	}
	if err := inboxStore.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := send(ev, now); err == nil {
		t.Fatal("acknowledged a failed inbox write")
	}

	now = now.Add(15 * time.Minute)
	inboxStore, inbox = connect()
	defer inboxStore.Close()
	expired := ev
	expired.EventID, expired.OrderID = "expired", late.ID
	if _, err := send(expired, now); err != nil {
		t.Fatal(err)
	}
	pending, err := inboxStore.PendingReceipts(ctx, 100)
	if err != nil || len(pending) != 4 || pending[0].EventID != ev.EventID {
		t.Fatalf("durable receipts %+v %v", pending, err)
	}
	// Commit on the ledger and lose the consumer acknowledgement.
	if code, review, err := inbox.settleReceipt(ctx, ledger, pending[0]); err != nil || review || code != "paid" {
		t.Fatalf("delayed receipt settlement: %s %t %v", code, review, err)
	}
	if n, err := inbox.Drain(ctx, ledger); err != nil || n != 4 {
		t.Fatalf("drain with unacknowledged commit: %d %v", n, err)
	}
	balance, err := ledger.GetUserByID(ctx, user.ID)
	if err != nil || balance.BalanceMicro != 8_000_000 {
		t.Fatalf("balance after repaying debt and duplicate events: %+v %v", balance, err)
	}
	if debt, err := ledger.GetUserDebt(ctx, user.ID); err != nil || debt != 0 {
		t.Fatalf("unrepaid debt %d %v", debt, err)
	}
	if got, err := ledger.GetPaymentOrder(ctx, late.ID); err != nil || got.Status != "pending" {
		t.Fatalf("expired receipt changed order: %+v %v", got, err)
	}
	if got, err := ledger.GetPaymentOrder(ctx, bad.ID); err != nil || got.Status != "amount_mismatch" {
		t.Fatalf("wrong currency status: %+v %v", got, err)
	}
	if pending, err := inboxStore.PendingReceipts(ctx, 100); err != nil || len(pending) != 0 {
		t.Fatalf("unclassified pending receipts: %+v %v", pending, err)
	}
}
