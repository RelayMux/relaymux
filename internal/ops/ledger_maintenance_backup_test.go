package ops

import (
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestFrozenLedgerSQLiteRecoveryPoint(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: filepath.Join(dir, "ledger.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	actor := domain.Actor{UserID: "local-rehearsal"}
	if _, err := db.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	user, err := db.CreateUser(ctx, domain.User{Email: "recovery@example.test", PasswordHash: "fixture", Role: domain.RoleUser,
		BalanceMicro: 72_000_000})
	if err != nil {
		t.Fatal(err)
	}
	transition := func(mode string) {
		t.Helper()
		current, err := db.LedgerMaintenance(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.SetLedgerMaintenance(ctx, actor, current, mode, "rehearsal"); err != nil {
			t.Fatal(err)
		}
	}
	transition("draining")
	transition("frozen")
	snapshot := filepath.Join(dir, "frozen.sqlite")
	size, digest, err := NewBackupService(db, nil, nil).BackupSQLiteLocal(ctx, snapshot)
	if err != nil || size == 0 || len(digest) != 64 {
		t.Fatalf("frozen backup size=%d digest=%q: %v", size, digest, err)
	}
	source, err := store.ReadLedgerPreflight(ctx, store.DriverSQLite, snapshot, 7_200_000, "rehearsal")
	if err != nil || source.Totals["wallet"].USDMicro != "10000000" {
		t.Fatalf("frozen backup preflight %+v: %v", source, err)
	}
	transition("normal")
	if _, err := db.AdjustBalanceAs(ctx, actor, user.ID, 1, "adjust", "source after snapshot", "source-after"); err != nil {
		t.Fatal(err)
	}
	recovered, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	state, err := recovered.LedgerMaintenance(ctx)
	if err != nil || state.Mode != "frozen" || state.Generation != 1 {
		t.Fatalf("restore did not preserve freeze: %+v %v", state, err)
	}
	original, err := recovered.GetUserByID(ctx, user.ID)
	if err != nil || original.BalanceMicro != 72_000_000 {
		t.Fatalf("restore lost the CNY balance: %+v %v", original, err)
	}
}
