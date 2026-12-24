package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPaymentReportCurrenciesParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exercisePaymentReport(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exercisePaymentReport(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exercisePaymentReport(t *testing.T, st *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	badOrder := domain.PaymentOrder{ID: "stale-generation", UserID: "m1", Kind: "topup", Currency: domain.USD, AmountMicro: 10_000_000}
	if _, err := st.CreateQuotedPaymentOrder(ctx, badOrder, domain.PaymentSettlementQuote{Generation: 2,
		Currency: domain.USD, Amount: 10_000_000}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("future generation was accepted: %v", err)
	}
	if _, err := st.GetPaymentOrder(ctx, badOrder.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("stale quote left an order behind: %v", err)
	}
	quota := int64(10_000_000)
	plan, err := st.CreatePlan(ctx, actor, domain.SubscriptionPlan{Name: "Fixture", Enabled: true, PriceMicro: 10_000_000,
		DurationDays: 30, Quota5hMicro: &quota, ModelScope: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	started := []string{}
	for _, input := range []struct {
		event    string
		currency domain.Currency
		amount   int64
		rate     int64
	}{{"a", domain.CNY, 72_000_000, 7_200_000}, {"b", domain.USD, 10_000_000, 0}} {
		order, err := st.CreateQuotedPaymentOrder(ctx,
			domain.PaymentOrder{UserID: "m1", Kind: "plan", PlanID: &plan.ID, PlanRevision: &plan.Revision,
				Currency: input.currency, AmountMicro: input.amount},
			domain.PaymentSettlementQuote{Generation: 1, Currency: domain.USD, Amount: 10_000_000, RatePPM: input.rate, RateSource: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		event := domain.PaymentWebhookPayload{EventID: input.event, OrderID: order.ID, Status: "paid",
			Currency: input.currency, AmountMicro: input.amount}
		result, err := st.ApplyReceivedPaymentWebhook(ctx, event, event.EventID, now)
		if err != nil {
			t.Fatal(err)
		}
		started = append(started, result.SubscriptionID)
	}
	active, err := st.GetActiveSubscription(ctx, "m1", now)
	if err != nil || active == nil || active.Subscription.ID != started[0] {
		t.Fatalf("first purchased plan should be active: %+v %v", active, err)
	}
	queued, err := st.GetSubscriptionByID(ctx, started[1])
	if err != nil || queued.Status != "scheduled" || !queued.StartsAt.Equal(active.Subscription.ExpiresAt) {
		t.Fatalf("second paid entitlement did not queue: %+v %v", queued, err)
	}
	next, err := st.GetActiveSubscription(ctx, "m1", queued.StartsAt)
	if err != nil || next == nil || next.Subscription.ID != queued.ID {
		t.Fatalf("queued entitlement did not become effective: %+v %v", next, err)
	}
	totals, err := st.PaymentCurrencyTotals(ctx, now.Add(-time.Hour))
	if err != nil || totals.Receipts[domain.CNY] != "72000000" || totals.Receipts[domain.USD] != "10000000" ||
		totals.PlanRevenue[domain.USD] != "20000000" || len(totals.TopupAmount) != 0 {
		t.Fatalf("settlement report: %+v %v", totals, err)
	}
	dashboard, err := st.dashboardWindow(ctx, now.Add(-time.Hour))
	if err != nil || dashboard.RevenueMicro != 20_000_000 {
		t.Fatalf("dashboard totals: %+v %v", dashboard, err)
	}
}
