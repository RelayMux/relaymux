package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM18SharedMonthlyContracts(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseMonthlyContracts(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseMonthlyContracts(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseMonthlyContracts(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "monthly-fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	fx := domain.FXQuote{RatePPM: 7_200_000, Source: "monthly-fixture", QuotedAt: now.Add(-time.Hour), FetchedAt: now.Add(-time.Hour)}
	if _, err := st.RecordFX(ctx, actor, fx); err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "monthly-fixture", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	makeRoute := func(id string) domain.ModelRoute {
		t.Helper()
		m, err := st.UpsertModel(ctx, domain.Model{ID: id, Enabled: true, BillingMode: domain.BillingPerCall, FixedMicro: 10000})
		if err != nil {
			t.Fatal(err)
		}
		r, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: provider.ID, Enabled: true, UpstreamModel: id,
			MonthlyContractID: "same-invoice", CostSpecJSON: `{"v":1,"currency":"CNY","monthly_fee_micro":72000000}`})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first, second := makeRoute("monthly-1"), makeRoute("monthly-2")
	check := func(expected ...int64) {
		t.Helper()
		charges, err := st.MonthlyCharges(ctx, now.Add(-time.Hour), time.Now().UTC())
		if err != nil || len(charges) != len(expected) {
			t.Fatal(charges, err)
		}
		for i, amount := range expected {
			if charges[i].Currency != domain.USD || charges[i].AmountMicro != amount {
				t.Fatalf("monthly contracts: %+v", charges)
			}
		}
	}
	check(10_000_000)
	fx.QuotedAt, fx.FetchedAt, fx.RatePPM = now.Add(-time.Minute), now, 7_100_000
	if _, err := st.RecordFX(ctx, actor, fx); err != nil {
		t.Fatal(err)
	}
	check(10_000_000)
	first.CostSpecJSON = `{"v":1,"currency":"CNY","monthly_fee_micro":142000000}`
	if _, err := st.UpdateRoute(ctx, first); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("conflicting shared fee: %v", err)
	}
	second.Enabled = false
	if _, err := st.UpdateRoute(ctx, second); err != nil {
		t.Fatal(err)
	}
	check(10_000_000)
	if _, err := st.UpdateRoute(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteRoute(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	charges, err := st.MonthlyCharges(ctx, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	if err != nil || len(charges) != 2 || charges[0].AmountMicro+charges[1].AmountMicro != 30_000_000 {
		t.Fatalf("closed contract period: %+v %v", charges, err)
	}
	dashboard, err := st.dashboardWindow(ctx, now.Add(-time.Hour))
	if err != nil || dashboard.CostMicro != 30_000_000 {
		t.Fatalf("shared contract dashboard: %+v %v", dashboard, err)
	}
}
