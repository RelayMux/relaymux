package store

import (
	"github.com/RelayMux/relaymux/internal/domain"
	"testing"
)

func TestUsageAtomicRecovery(t *testing.T) {
	for _, tc := range []struct {
		name                string
		release             bool
		charge, debit, debt int64
	}{
		{"refund", false, 300, 300, 0}, {"debt", false, 1300, 1000, 300}, {"release", true, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			st, err := Open(ctx, Config{DSN: ":memory:"})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			u, err := st.CreateUser(ctx, domain.User{Email: "test@example.test", PasswordHash: "unused", BalanceMicro: 1000})
			if err != nil {
				t.Fatal(err)
			}
			k, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, KeyHash: "unused", KeyPrefix: "test", Name: "test"})
			if err != nil {
				t.Fatal(err)
			}
			hold, err := st.HoldBalance(ctx, HoldRequest{RequestID: "req", UserID: u.ID, APIKeyID: k.ID, ModelID: "model", HoldMicro: 600})
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				if err := st.StartAttempt(ctx, domain.SupplierAttempt{RequestID: hold.RequestID, Attempt: i, RouteID: "r", ProviderID: "p", Revision: 1, Currency: domain.USD, Snapshot: "{}", RatePPM: 7200000}); err != nil {
					t.Fatal(err)
				}
			}
			var purchase *domain.SupplierCost
			if !tc.release {
				purchase = &domain.SupplierCost{Attempt: 2, OriginalMicro: 10, CostMicro: 72}
			}
			rec := domain.UsageRecord{SessionSource: domain.SourceFingerprint, RouteID: "r", RequestID: hold.RequestID, UserID: u.ID, APIKeyID: k.ID, ModelID: "model", ChargeMicro: tc.charge, EstimatedFields: []string{"input_tokens"}}
			if _, err = st.db.ExecContext(ctx, "CREATE TRIGGER fail_usage BEFORE INSERT ON usage_records BEGIN SELECT RAISE(ABORT,'forced usage error'); END"); err != nil {
				t.Fatal(err)
			}
			if err = st.FinalizePurchase(ctx, rec, tc.release, purchase); err == nil {
				t.Fatal("unexpected success")
			}
			if released, err := st.ReleaseHold(ctx, rec.RequestID, "stale release"); err != nil || released {
				t.Fatal("original pending settlement overwritten", err)
			}
			pending, err := st.GetHold(ctx, rec.RequestID)
			if err != nil || pending.Status != "held" {
				t.Fatal("hold must remain pending", pending, err)
			}
			after, err := st.GetUserByID(ctx, u.ID)
			if err != nil || after.BalanceMicro != 400 || after.HeldMicro != 600 {
				t.Fatal("wallet changed after failed usage insert", err)
			}
			if debt, err := st.GetUserDebt(ctx, u.ID); err != nil || debt != 0 {
				t.Fatal(debt, err)
			}
			if _, err = st.db.ExecContext(ctx, "DROP TRIGGER fail_usage"); err != nil {
				t.Fatal(err)
			}
			if err := st.RecoverUsage(ctx); err != nil {
				t.Fatal(err)
			}
			rec.ChargeMicro = 0
			for range 2 {
				if err = st.FinalizeUsage(ctx, rec, tc.release); err != nil {
					t.Fatal(err)
				}
			}
			after, err = st.GetUserByID(ctx, u.ID)
			if err != nil || after.BalanceMicro != 1000-tc.debit || after.HeldMicro != 0 {
				t.Fatal("unexpected final balance", after.BalanceMicro, after.HeldMicro, err)
			}
			rows, err := st.ListUsageRecords(ctx, u.ID, 10)
			if err != nil || len(rows) != 1 || rows[0].SessionSource != domain.SourceFingerprint || len(rows[0].EstimatedFields) != 1 || rows[0].EstimatedFields[0] != "input_tokens" {
				t.Fatal(rows, err)
			}
			var unknown, settled int
			if err = st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM supplier_attempts WHERE status='unknown' AND cost_micro IS NULL").Scan(&unknown); err != nil {
				t.Fatal(err)
			}
			if err = st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM supplier_attempts WHERE status='settled' AND original_micro=10 AND cost_micro=72 AND attempt=2").Scan(&settled); err != nil {
				t.Fatal(err)
			}
			if unknown+settled != 2 || tc.release && settled != 0 || !tc.release && settled != 1 {
				t.Fatal("attempt attribution", unknown, settled)
			}
			var debit, debt int64
			if err = st.db.QueryRowContext(ctx, "SELECT wallet_debit_micro,debt_micro FROM usage_records WHERE request_id='req'").Scan(&debit, &debt); err != nil || debit != tc.debit || debt != tc.debt {
				t.Fatal(debit, debt, err)
			}
		})
	}
}
