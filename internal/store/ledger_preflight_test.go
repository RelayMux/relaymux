package store

import (
	"math"
	"os"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestLedgerPreflightParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseLedgerPreflight(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseLedgerPreflight(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseLedgerPreflight(t *testing.T, st *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "preflight"}
	report, err := st.ledgerPreflight(ctx, 7_200_000, "sample rate")
	if err != nil || report.Disposition != "unclassified_currency" {
		t.Fatalf("unknown ledger denomination: %+v, %v", report, err)
	}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	const cnySeed = 123456789
	report, err = st.ledgerPreflight(ctx, 7_200_000, "sample rate")
	totals := report.Totals["wallet"]
	if err != nil || report.Disposition != "inventory_only" || totals.Count != 1 ||
		totals.CNYMicro != "123456789" || totals.USDMicro != "17146777" || totals.Remainder != "-5400000" {
		t.Fatalf("CNY preflight: %+v, %v", report, err)
	}
	second, err := st.ledgerPreflight(ctx, 7_200_000, "sample rate")
	if err != nil || report.SourceDigest == "" || report.SourceDigest != second.SourceDigest {
		t.Fatalf("unstable manifest: %s vs %s, %v", report.SourceDigest, second.SourceDigest, err)
	}
	if user, err := st.GetUserByID(ctx, "m1"); err != nil || user.BalanceMicro != cnySeed {
		t.Fatalf("preflight changed wallet: %+v, %v", user, err)
	}
	_, err = st.CreatePaymentOrder(ctx, domain.PaymentOrder{UserID: "m1", Kind: "topup", Currency: domain.USD, AmountMicro: 1})
	if err != nil {
		t.Fatal(err)
	}
	report, err = st.ledgerPreflight(ctx, 7_200_000, "sample rate")
	if err != nil || report.Disposition != "mixed_currency" {
		t.Fatalf("mixed currency not identified: %+v, %v", report, err)
	}
}

func TestM18PreflightBoundaries(t *testing.T) {
	check := func(t *testing.T, st *Store) {
		ctx := t.Context()
		if _, err := st.db.ExecContext(ctx, "DELETE FROM ledger_entries"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.ExecContext(ctx, "DELETE FROM users"); err != nil {
			t.Fatal(err)
		}
		report, err := st.ledgerPreflight(ctx, 7200000, "fixture")
		if err != nil || report.Disposition != "empty_installation" {
			t.Fatal(report, err)
		}
		if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "fixture"}, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
			t.Fatal(err)
		}
		report, err = st.ledgerPreflight(ctx, 7200000, "fixture")
		if err != nil || report.Disposition != "already_usd" {
			t.Fatal(report, err)
		}
		if _, err := convertLedgerAllowance(&[]int64{math.MaxInt64}[0], math.MaxInt64, 1, true); err == nil {
			t.Fatal("overflow accepted")
		}
	}
	t.Run("sqlite", func(t *testing.T) { check(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { check(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func TestLedgerConversionRemainder(t *testing.T) {
	for _, tc := range []struct {
		base, want, remainder int64
		up                    bool
	}{{1, 1, -6_200_000, true}, {1, 0, 1_000_000, false}, {72_000_000, 10_000_000, 0, true}} {
		got, remainder, err := convertLedgerMicro(tc.base, 7_200_000, tc.up)
		if err != nil || got != tc.want || remainder != tc.remainder {
			t.Fatalf("%+v: %d, %d, %v", tc, got, remainder, err)
		}
	}
	if _, _, err := convertLedgerMicro(math.MaxInt64, 1, true); err == nil {
		t.Fatal("int64 overflow accepted")
	}
}

func TestLedgerAllowanceConversion(t *testing.T) {
	limit, tiny, zero := int64(72_000_000), int64(1), int64(0)
	for _, tc := range []struct {
		limit                     *int64
		used, wantLimit, wantUsed int64
		entitlement, lost         bool
	}{
		{&limit, 54_000_000, 10_000_000, 7_500_000, true, false},
		{&limit, 72_000_001, 10_000_000, 10_000_001, false, false},
		{&tiny, 0, 0, 0, false, true},
		{&tiny, 0, 1, 0, true, false},
		{&zero, 0, 0, 0, false, false},
		{nil, 1, 0, 1, false, false},
	} {
		out, err := convertLedgerAllowance(tc.limit, tc.used, 7_200_000, tc.entitlement)
		if err != nil || out.Used != tc.wantUsed || out.LostMicro != tc.lost ||
			(tc.limit == nil) != (out.Limit == nil) || out.Limit != nil && *out.Limit != tc.wantLimit {
			t.Fatalf("convert limit %v used %d: %+v %v", tc.limit, tc.used, out, err)
		}
	}
}
