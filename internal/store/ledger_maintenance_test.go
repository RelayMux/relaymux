package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestLedgerMaintenanceParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseLedgerMaintenance(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseLedgerMaintenance(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseLedgerMaintenance(t *testing.T, st *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "test-operator"}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: "m1", Name: "fixture", KeyPrefix: "m18key", KeyHash: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	hold := HoldRequest{RequestID: "stream-before-drain", UserID: "m1", APIKeyID: key.ID, ModelID: "text", HoldMicro: 25}
	if _, err := st.HoldBalance(ctx, hold); err != nil {
		t.Fatal(err)
	}
	state, err := st.LedgerMaintenance(ctx)
	if err != nil || state.Mode != "normal" || state.Generation != 1 {
		t.Fatalf("unexpected maintenance state: %+v %v", state, err)
	}
	transition := func(mode string) {
		t.Helper()
		if err := st.SetLedgerMaintenance(ctx, actor, state, mode, "fixture-batch"); err != nil {
			t.Fatalf("transition to %s: %v", mode, err)
		}
		var err error
		state, err = st.LedgerMaintenance(ctx)
		if err != nil || state.Mode != mode {
			t.Fatalf("state after transition %+v: %v", state, err)
		}
	}
	transition("draining")
	if err := st.SetLedgerMaintenance(ctx, actor, state, "frozen", "fixture-batch"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("active hold did not block freeze: %v", err)
	}
	hold.RequestID = "during-drain"
	if _, err := st.HoldBalance(ctx, hold); !errors.Is(err, domain.ErrLedgerMaintenance) {
		t.Fatalf("draining allowed new hold: %v", err)
	}
	if _, err := st.SettleHold(ctx, "stream-before-drain", 25, "finished during drain"); err != nil {
		t.Fatal(err)
	}
	transition("frozen")
	for _, mode := range []string{"frozen", "verifying"} {
		if state.Mode != mode {
			transition(mode)
		}
		// Simulate a pre-M18 writer that issues its usual SQL without checking
		// the new state. Reads remain usable and mutations cannot commit.
		if _, err := st.db.ExecContext(ctx, `UPDATE users SET balance_micro = balance_micro + 1 WHERE id = 'm1'`); err == nil {
			t.Fatalf("old writer bypassed %s", mode)
		}
		if _, err := st.GetActiveSubscription(ctx, "m1", time.Now()); err != nil {
			t.Fatalf("read-only subscription lookup: %v", err)
		}
		st.TouchAPIKeyLastUsed(ctx, key.ID)
		var unchanged bool
		if err := st.db.QueryRowContext(ctx, st.rebind(`SELECT last_used_at IS NULL FROM api_keys WHERE id = ?`), key.ID).Scan(&unchanged); err != nil || !unchanged {
			t.Fatalf("key read mutated data during %s: %v", mode, err)
		}
	}
	transition("normal")
	if _, err := st.AdjustBalanceAs(ctx, actor, "m1", 1, "adjust", "test", "after-maintenance"); err != nil {
		t.Fatal(err)
	}
}
