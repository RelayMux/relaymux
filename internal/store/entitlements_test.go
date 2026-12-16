package store

import (
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestEntitlementTransactions(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{
		"INSERT INTO users(id,email,password_hash) VALUES ('test','user@example.test','unused')",
		"INSERT INTO user_debts(user_id,debt_micro) VALUES ('test',15)",
		"INSERT INTO subscription_plans(id,revision,name,price_micro,duration_days,model_scope_json,quota_5h_micro) VALUES ('p',1,'first',100,30,'[]',100),('p',2,'next',100,45,'[]',200)",
	} {
		if _, err = st.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	for _, rollback := range []bool{true, false} {
		tx, err := st.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := st.adjustBalanceTx(ctx, tx, domain.Actor{UserID: "system"}, "test", 25, "topup", "", "payment:test")
		if err != nil || result.Duplicate || result.NetCreditedMicro != 10 || result.RepaidDebtMicro != 15 {
			tx.Rollback()
			t.Fatal(result, err)
		}
		if _, err = st.grantPlanTx(ctx, tx, "test", "p", 1, "payment", "test", now); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if rollback {
			if err = tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			if debt, err := st.GetUserDebt(ctx, "test"); err != nil || debt != 15 {
				t.Fatal(debt, err)
			}
		} else if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	var end any
	var opt bool
	if err = st.db.QueryRowContext(ctx, "SELECT expires_at,wallet_opt_in FROM user_subscriptions WHERE user_id='test'").Scan(&end, &opt); err != nil || opt || !parseSQLTime(end).Equal(now.AddDate(0, 0, 30)) {
		t.Fatal(end, opt, err)
	}
	if _, err = st.AdjustUserBalance(ctx, "test", 26, "topup", "", "payment:test"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("different amount reused the same key", err)
	}
	tx, err := st.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = st.grantPlanTx(ctx, tx, "test", "p", 2, "redeem", "code", now); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("overlapping plan", err)
	}
}
