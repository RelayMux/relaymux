package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM18LegacyEntitlementParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseLegacyEntitlements(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseLegacyEntitlements(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseLegacyEntitlements(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	amount := int64(72000000)
	tiny := int64(1)
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{Kind: "wallet", AmountMicro: &tiny, CodeCount: 1}, []RedeemCodeRecord{{CodeHash: "tiny", CodeHint: "4"}}); err != nil {
		t.Fatal(err)
	}
	batch, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{Kind: "wallet", AmountMicro: &amount, CodeCount: 2}, []RedeemCodeRecord{{CodeHash: "done", CodeHint: "1"}, {CodeHash: "unused", CodeHint: "2"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RedeemCode(ctx, "m1", "done", now); err != nil {
		t.Fatal(err)
	}
	plan, err := st.CreatePlan(ctx, actor, domain.SubscriptionPlan{Name: "Test", Enabled: true, PriceMicro: amount, DurationDays: 30, Quota5hMicro: &amount, ModelScope: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{Kind: "plan", PlanID: &plan.ID, CodeCount: 1}, []RedeemCodeRecord{{CodeHash: "plan", CodeHint: "3"}}); err != nil {
		t.Fatal(err)
	}
	order, err := st.CreatePaymentOrder(ctx, domain.PaymentOrder{UserID: "m1", Kind: "topup", AmountMicro: amount, Currency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	purchase, err := st.CreatePaymentOrder(ctx, domain.PaymentOrder{UserID: "m1", Kind: "plan", PlanID: &plan.ID, PlanRevision: &plan.Revision, AmountMicro: amount, Currency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Seed the target ledger and immutable plan revision. D1 covers conversion.
	epoch := LedgerCurrency{Generation: 2, Currency: domain.USD, RatePPM: 7200000, RateSource: "fixture", BatchID: "test"}
	if err := st.mapLegacyEntitlements(ctx, tx, epoch, map[planVersion]int64{{plan.ID, plan.Revision}: 2}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO ledger_currency_epochs(generation,currency,opened_at) VALUES (1,'CNY',100)`,
		`INSERT INTO ledger_currency_epochs(generation,currency,opened_at,batch_id,rate_ppm,rate_source) VALUES (2,'USD',200,'test',7200000,'fixture')`,
		`UPDATE settings SET value_json='{"base_currency":"USD"}',revision=2 WHERE key='commerce'`,
		`UPDATE users SET balance_micro=0 WHERE id='m1'`,
		`UPDATE ledger_maintenance SET generation=2 WHERE id=1`,
		`INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,quota_5h_micro,model_scope_json,enabled,sort_order) SELECT id,2,name,10000000,duration_days,10000000,model_scope_json,enabled,sort_order FROM subscription_plans WHERE revision=1`,
	} {
		if _, err = tx.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for i, hash := range []string{"done", "unused", "unused"} {
		result, err := st.RedeemCode(ctx, "m1", hash, now)
		if i == 1 {
			if result.AmountMicro != 10000000 || err != nil {
				t.Fatal(result, err)
			}
			continue
		}
		if !errors.Is(err, domain.ErrInvalidRedeemCode) {
			t.Fatalf("redeem: %+v %v", result, err)
		}
	}
	if result, err := st.RedeemCode(ctx, "m1", "plan", now); err != nil || result.SubscriptionID == "" {
		t.Fatalf("plan code: %+v %v", result, err)
	}
	for _, o := range []domain.PaymentOrder{order, purchase} {
		ev := domain.PaymentWebhookPayload{EventID: o.ID, OrderID: o.ID, Status: "paid", Currency: domain.CNY, AmountMicro: amount}
		result, err := st.ApplyReceivedPaymentWebhook(ctx, ev, ev.EventID, now)
		if err != nil {
			t.Fatal(err)
		}
		if o.Kind == "plan" {
			sub, err := st.GetSubscriptionByID(ctx, result.SubscriptionID)
			if err != nil || sub.Status != "scheduled" || sub.PlanRevision != 2 {
				t.Fatalf("queued: %+v %v", sub, err)
			}
		}
		ev.EventID += "-duplicate"
		if result, err := st.ApplyReceivedPaymentWebhook(ctx, ev, ev.EventID, now); err != nil || !result.Duplicate {
			t.Fatal(result, err)
		}
	}
	if result, err := st.RedeemCode(ctx, "m1", "tiny", now); err != nil || result.AmountMicro != 1 {
		t.Fatal(result, err)
	}
	if user, err := st.GetUserByID(ctx, "m1"); err != nil || user.BalanceMicro != 20000001 {
		t.Fatal(user, err)
	}
	if o, err := st.GetPaymentOrder(ctx, order.ID); err != nil || o.Currency != domain.CNY || o.AmountMicro != amount {
		t.Fatal(o, err)
	}
	var original int64
	if err := st.db.QueryRowContext(ctx, st.rebind("SELECT amount_micro FROM redeem_batches WHERE id=?"), batch.ID).Scan(&original); err != nil || original != amount {
		t.Fatal(original, err)
	}
}
