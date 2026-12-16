package payment

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openPayStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestVerifySignatureWindowAndConstantTime(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"event_id":"ev_1","order_id":"ord_1"}`)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := SignPayload("top-secret", ts, body)

	if err := VerifySignature("top-secret", ts, sig, body, now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifySignature("wrong-secret", ts, sig, body, now); !errors.Is(err, domain.ErrWebhookSignature) {
		t.Fatalf("wrong secret accepted: %v", err)
	}
	if err := VerifySignature("top-secret", ts, sig, []byte(`{"tampered":true}`), now); !errors.Is(err, domain.ErrWebhookSignature) {
		t.Fatalf("tampered body accepted: %v", err)
	}
	staleTS := strconv.FormatInt(now.Add(-301*time.Second).Unix(), 10)
	staleSig := SignPayload("top-secret", staleTS, body)
	if err := VerifySignature("top-secret", staleTS, staleSig, body, now); !errors.Is(err, domain.ErrWebhookSignature) {
		t.Fatalf("stale timestamp accepted: %v", err)
	}
}

func TestOrdersWebhookReplayMismatchAndDebtRepay(t *testing.T) {
	st := openPayStore(t)
	ctx := context.Background()
	admin := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}

	if _, err := st.SaveCommerceSettings(ctx, admin, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}

	const webhookSecret = "whsec_test_123456"
	paymuxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := VerifySignature(webhookSecret, r.Header.Get(HeaderTimestamp), r.Header.Get(HeaderSignature), raw, time.Now()); err != nil {
			http.Error(w, "bad sig", http.StatusUnauthorized)
			return
		}
		var req CheckoutRequest
		_ = json.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(CheckoutResponse{
			CheckoutURL: "https://pay.example.test/checkout/" + req.OrderID,
			ProviderRef: "pmx_" + req.OrderID,
		})
	}))
	defer paymuxSrv.Close()

	if _, err := st.SavePaymuxSettings(ctx, admin, domain.PaymuxSettings{
		Enabled:  true,
		Endpoint: paymuxSrv.URL,
		Secret:   webhookSecret,
	}, false); err != nil {
		t.Fatal(err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	svc := NewService(st, NewPaymuxAdapter(pool))

	// Create user with outstanding debt of 2,000,000 micro via hold + overdraft settle!
	user, _ := st.CreateUser(ctx, domain.User{Email: "pay@example.test", PasswordHash: "x", Role: domain.RoleUser, BalanceMicro: 1_000_000})
	key, _ := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, Name: "k", KeyPrefix: "sk-rm-p", KeyHash: "hash-p"})
	if _, err := st.HoldBalance(ctx, store.HoldRequest{RequestID: "req_debt", UserID: user.ID, APIKeyID: key.ID, ModelID: "m", HoldMicro: 1_000_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleHold(ctx, "req_debt", 3_000_000, "overdraft"); err != nil {
		t.Fatal(err)
	}
	debtBefore, _ := st.GetUserDebt(ctx, user.ID)
	if debtBefore != 2_000_000 {
		t.Fatalf("expected 2M debt, got %d", debtBefore)
	}

	// 1. Topup order for 5,000,000 CNY micro -> repays 2M debt, credits 3M balance!
	ord, err := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "topup", AmountMicro: 5_000_000, ReturnURL: "https://app.example.test/portal"})
	if err != nil || ord.CheckoutURL == nil || ord.ProviderRef == nil {
		t.Fatalf("CreateOrder failed: %+v %v", ord, err)
	}

	sendWebhook := func(ev domain.PaymentWebhookPayload) (store.WebhookResult, error) {
		raw, _ := json.Marshal(ev)
		ts := strconv.FormatInt(time.Now().UTC().Unix(), 10)
		sig := SignPayload(webhookSecret, ts, raw)
		return svc.HandleWebhook(ctx, ev.EventID, ts, sig, raw)
	}

	// Amount mismatch order check (separate order).
	ordBad, err := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "topup", AmountMicro: 5_000_000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sendWebhook(domain.PaymentWebhookPayload{
		EventID: "ev_mismatch", OrderID: ordBad.ID, Status: "paid", AmountMicro: 4_999_999, Currency: domain.CNY,
	}); !errors.Is(err, domain.ErrOrderAmountMismatch) {
		t.Fatalf("expected amount_mismatch error, got %v", err)
	}
	badAfter, _ := st.GetPaymentOrder(ctx, ordBad.ID)
	if badAfter.Status != "amount_mismatch" {
		t.Fatalf("expected order status amount_mismatch, got %s", badAfter.Status)
	}

	// Currency mismatch order check.
	ordCur, _ := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "topup", AmountMicro: 5_000_000})
	if _, err := sendWebhook(domain.PaymentWebhookPayload{
		EventID: "ev_cur_mismatch", OrderID: ordCur.ID, Status: "paid", AmountMicro: 5_000_000, Currency: domain.USD,
	}); !errors.Is(err, domain.ErrOrderAmountMismatch) {
		t.Fatalf("expected currency mismatch error, got %v", err)
	}

	// Valid paid webhook + strict idempotent replay!
	evPaid := domain.PaymentWebhookPayload{
		EventID: "ev_paid_1", OrderID: ord.ID, Status: "paid", AmountMicro: 5_000_000, Currency: domain.CNY, ProviderRef: "pmx_settled",
	}
	res1, err := sendWebhook(evPaid)
	if err != nil || res1.Duplicate || res1.Status != "paid" {
		t.Fatalf("first webhook failed: %+v %v", res1, err)
	}
	res2, err := sendWebhook(evPaid)
	if err != nil || !res2.Duplicate {
		t.Fatalf("replay should be 200 duplicate no-op: %+v %v", res2, err)
	}
	uAfter, _ := st.GetUserByID(ctx, user.ID)
	debtAfter, _ := st.GetUserDebt(ctx, user.ID)
	if uAfter.BalanceMicro != 3_000_000 || debtAfter != 0 {
		t.Fatalf("expected 3M balance and 0 debt after 5M topup repaying 2M debt, got bal=%d debt=%d", uAfter.BalanceMicro, debtAfter)
	}

	// 2. Plan order grants subscription in the same transaction.
	q5 := int64(10_000_000)
	plan, err := st.CreatePlan(ctx, admin, domain.SubscriptionPlan{
		Name: "Monthly Pro", PriceMicro: 20_000_000, DurationDays: 30, Quota5hMicro: &q5, ModelScope: []string{"*"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	planOrd, err := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "plan", PlanID: plan.ID})
	if err != nil {
		t.Fatal(err)
	}
	resPlan, err := sendWebhook(domain.PaymentWebhookPayload{
		EventID: "ev_plan_1", OrderID: planOrd.ID, Status: "paid", AmountMicro: 20_000_000, Currency: domain.CNY,
	})
	if err != nil || resPlan.SubscriptionID == "" {
		t.Fatalf("plan webhook failed: %+v %v", resPlan, err)
	}
	active, err := st.GetActiveSubscription(ctx, user.ID, time.Now().UTC())
	if err != nil || active == nil || active.Subscription.PlanID != plan.ID {
		t.Fatalf("expected active granted plan, got %+v %v", active, err)
	}
}
