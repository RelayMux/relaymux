package store

import (
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestComputeBillingSharedSnapshot(t *testing.T) {
	run := func(t *testing.T, st *Store) {
		ctx, actor := t.Context(), domain.Actor{UserID: "fixture"}
		now := time.Now().UTC()
		period := now.Format("2006-01")
		var conns []domain.ComputeConnection
		for _, environment := range []string{"staging", "production"} {
			conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
				Name: environment, Driver: domain.ComputeDriverModal, Enabled: true,
				WorkspaceID: "ta-billing", EnvironmentName: environment,
			})
			if err != nil {
				t.Fatal(err)
			}
			conns = append(conns, conn)
		}
		read := func() map[string]domain.ComputeBillingPeriodSnapshot {
			t.Helper()
			bills, err := st.ComputeBillingSnapshots(ctx, period, conns)
			if err != nil {
				t.Fatal(err)
			}
			return bills
		}
		if pending := read()[conns[0].ID]; pending.SyncState != domain.BillingPending || pending.Summary != nil {
			t.Fatalf("initial state fabricated an amount: %+v", pending)
		}
		bill := domain.ComputeBillingPeriodSnapshot{
			Driver: domain.ComputeDriverModal, BillingAccountID: "ta-billing", Period: period,
			DetailStatus: domain.BillingDetailAvailable,
			Summary:      &domain.ComputeBillingSummary{Currency: domain.USD, AmountBasis: domain.BillingAdjusted},
			Resources:    []domain.ComputeBillingResourceItem{{ResourceKind: "app", ResourceID: "ap-fixture", Environment: "staging"}},
			ComputeBillingConnectionState: domain.ComputeBillingConnectionState{
				SyncState: domain.BillingSynced, LastAttemptAt: &now, LastSyncedAt: &now,
			},
		}
		for i, conn := range conns {
			at := now.Add(time.Duration(i) * time.Second)
			bill.LastAttemptAt, bill.LastSyncedAt = &at, &at
			if err := st.SaveComputeBilling(ctx, actor, conn, bill); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.SaveComputeBilling(ctx, actor, conns[1], bill); err != nil {
			t.Fatal(err)
		}
		var count, revision int
		if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*),MAX(revision) FROM settings WHERE key LIKE 'compute_billing:%'").Scan(&count, &revision); err != nil || count != 1 || revision != 2 {
			t.Fatalf("duplicate or non-idempotent account row: %d/%d %v", count, revision, err)
		}
		at := now.Add(3 * time.Second)
		failure := domain.ComputeBillingPeriodSnapshot{
			Driver: bill.Driver, Period: period,
			ComputeBillingConnectionState: domain.ComputeBillingConnectionState{
				SyncState: domain.BillingFailed, LastAttemptAt: &at, LastError: "billing service unavailable",
			},
		}
		if err := st.SaveComputeBilling(ctx, actor, conns[0], failure); err != nil {
			t.Fatal(err)
		}
		got := read()[conns[0].ID]
		if got.SyncState != domain.BillingFailed || got.Summary == nil || got.Summary.AdjustedMicro != 0 ||
			got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(*bill.LastSyncedAt) || len(got.Resources) != 1 ||
			got.LastError != failure.LastError {
			t.Fatalf("failed sync lost the confirmed zero snapshot: %+v", got)
		}
		bill.Summary.AdjustedMicro = 99
		if err := st.SaveComputeBilling(ctx, actor, conns[1], bill); err != nil {
			t.Fatal(err)
		}
		if stale := read()[conns[0].ID]; stale.SyncState != domain.BillingFailed || stale.Summary.AdjustedMicro != 0 {
			t.Fatal("an older completion replaced the current snapshot")
		}
	}
	t.Run("sqlite", func(t *testing.T) { run(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { run(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}
