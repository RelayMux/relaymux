package payment

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type checkoutRecorder struct{ requests []CheckoutRequest }

func (a *checkoutRecorder) CreateCheckout(_ context.Context, _ domain.PaymuxSettings, req CheckoutRequest) (CheckoutResponse, error) {
	a.requests = append(a.requests, req)
	return CheckoutResponse{CheckoutURL: "https://checkout.example.test/" + req.OrderID, ProviderRef: req.OrderID}, nil
}

func TestM18CheckoutConfirmation(t *testing.T) {
	ctx := t.Context()
	st := openPayStore(t)
	actor := domain.Actor{UserID: "fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	cfg := domain.PaymuxSettings{Enabled: true, Endpoint: "https://checkout.example.test", Secret: rand.Text(), CurrencyUnits: map[domain.Currency]int64{domain.CNY: 10000, domain.USD: 10000}}
	if _, err := st.SavePaymuxSettings(ctx, actor, cfg, false); err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, domain.User{Email: "quote@example.test", PasswordHash: "fixture", Role: domain.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &checkoutRecorder{}
	svc := NewService(st, adapter)
	now := time.Now().UTC()
	svc.nowFn = func() time.Time { return now }
	fx := func(rate int64, quoted time.Time) {
		t.Helper()
		if _, err := st.RecordFX(ctx, actor, domain.FXQuote{RatePPM: rate, QuotedAt: quoted, FetchedAt: now, Source: "fixture"}); err != nil {
			t.Fatal(err)
		}
	}
	fx(7200000, now.Add(-49*time.Hour))
	in := CreateOrderInput{Kind: "topup", Currency: domain.CNY, AmountExact: "72010000"}
	if _, err := svc.QuoteOrder(ctx, user.ID, in); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	fx(7200000, now.Add(-time.Minute))
	tiny := in
	tiny.AmountExact = "1"
	if _, err := svc.QuoteOrder(ctx, user.ID, tiny); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatal(err)
	}
	q, err := svc.QuoteOrder(ctx, user.ID, in)
	if err != nil || q.Settlement.Amount != 10001388 || len(adapter.requests) != 0 {
		t.Fatalf("preview: %+v %v", q, err)
	}
	confirmation := CreateOrderInput{Kind: "topup", QuoteID: q.ID}
	if _, err := svc.CreateOrder(ctx, "other", confirmation); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	fx(7100000, now)
	order, err := svc.CreateOrder(ctx, user.ID, confirmation)
	if err != nil || len(adapter.requests) != 1 || adapter.requests[0].Currency != domain.CNY || adapter.requests[0].AmountMicro != 72010000 {
		t.Fatalf("confirmed: %+v %v", order, err)
	}
	if _, err := svc.CreateOrder(ctx, user.ID, confirmation); !errors.Is(err, domain.ErrConflict) || len(adapter.requests) != 1 {
		t.Fatal(err)
	}
	if _, err := st.ApplyReceivedPaymentWebhook(ctx, domain.PaymentWebhookPayload{EventID: "event", OrderID: order.ID, Status: "paid", AmountMicro: order.AmountMicro, Currency: order.Currency}, "fixture", now); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetUserByID(ctx, user.ID); err != nil || got.BalanceMicro != 10001388 {
		t.Fatalf("locked FX: %+v %v", got, err)
	}
	quota := int64(10000000)
	plan, err := st.CreatePlan(ctx, actor, domain.SubscriptionPlan{Name: "Test", Enabled: true, PriceMicro: 10000001, DurationDays: 30, Quota5hMicro: &quota, ModelScope: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	planQuote, err := svc.QuoteOrder(ctx, user.ID, CreateOrderInput{Kind: "plan", PlanID: plan.ID, Currency: domain.CNY})
	if err != nil || planQuote.Amount != 71010000 || planQuote.Settlement.Amount != 10000001 {
		t.Fatalf("plan: %+v %v", planQuote, err)
	}
	if _, err := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "plan", QuoteID: planQuote.ID}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	q, err = svc.QuoteOrder(ctx, user.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	if _, err := svc.CreateOrder(ctx, user.ID, CreateOrderInput{Kind: "topup", QuoteID: q.ID}); !errors.Is(err, domain.ErrConflict) || len(adapter.requests) != 2 {
		t.Fatal(err)
	}
}
