package store

import (
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestHeadlessStoreLedgerGenerationAndMaintenanceGuards(t *testing.T) {
	ctx := t.Context()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "adm_1", IP: "127.0.0.1"}
	amt := int64(2_000_000)
	batch, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		Kind:        "wallet",
		AmountMicro: &amt,
		CodeCount:   2,
	}, []RedeemCodeRecord{
		{CodeHash: "hash_gen_a", CodeHint: "RMX-AAAA-...-1111"},
		{CodeHash: "hash_gen_b", CodeHint: "RMX-BBBB-...-2222"},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	// Advance ledger generation to 2 without migrating batch -> inspect reports ledger_generation_mismatch,
	// provision and admin redeem return ErrInvalidRedeemCode with zero users created.
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE ledger_maintenance SET generation = 2 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	insp, err := st.InspectRedeemCode(ctx, "hash_gen_a", now)
	if err != nil {
		t.Fatal(err)
	}
	if insp.Valid || insp.Status != "ledger_generation_mismatch" {
		t.Fatalf("expected ledger_generation_mismatch, got %+v", insp)
	}
	if _, err := st.ProvisionWithRedeemCode(ctx, actor, ProvisionWithRedeemCodeInput{
		CodeHash:     "hash_gen_a",
		Email:        "gen-mismatch@example.test",
		PasswordHash: "locked$001122",
		KeyName:      "k",
		KeyPrefix:    "sk-rm-test...1234",
		KeyHash:      "kh_gen_a",
		RawSecret:    "sk-rm-raw-a",
		Now:          now,
	}); !errors.Is(err, domain.ErrInvalidRedeemCode) {
		t.Fatalf("expected ErrInvalidRedeemCode on unmigrated generation, got %v", err)
	}
	if n, err := st.CountUsers(ctx); err != nil || n != 0 {
		t.Fatalf("expected 0 users after generation mismatch rollback, got %d (%v)", n, err)
	}

	// Register migrated_redemptions row for generation 2 -> inspect now valid with migrated amount!
	if _, err := st.SQLDB().ExecContext(ctx, `
		INSERT INTO migrated_redemptions (batch_id, ledger_generation, amount_micro, plan_revision)
		VALUES (?, 2, 280000, NULL)
	`, batch.ID); err != nil {
		t.Fatal(err)
	}
	insp, err = st.InspectRedeemCode(ctx, "hash_gen_a", now)
	if err != nil || !insp.Valid || insp.Status != "unused" || insp.AmountMicro == nil || *insp.AmountMicro != 280_000 {
		t.Fatalf("expected migrated inspect valid with 280000, got %+v err=%v", insp, err)
	}

	// Maintenance mode ('draining') must block provision and revoke with ErrLedgerMaintenance.
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE ledger_maintenance SET mode = 'draining', batch_id = 'maint_test', generation = 1 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ProvisionWithRedeemCode(ctx, actor, ProvisionWithRedeemCodeInput{
		CodeHash:     "hash_gen_b",
		Email:        "maint@example.test",
		PasswordHash: "locked$001122",
		KeyName:      "k",
		KeyPrefix:    "sk-rm-test...5678",
		KeyHash:      "kh_gen_b",
		RawSecret:    "sk-rm-raw-b",
		Now:          now,
	}); !errors.Is(err, domain.ErrLedgerMaintenance) {
		t.Fatalf("expected ErrLedgerMaintenance during draining, got %v", err)
	}
	if _, err := st.RevokeSingleRedeemCode(ctx, actor, "hash_gen_b"); !errors.Is(err, domain.ErrLedgerMaintenance) {
		t.Fatalf("expected ErrLedgerMaintenance on revoke during draining, got %v", err)
	}
}
