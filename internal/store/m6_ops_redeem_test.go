package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func m6OpsCodeStatuses(t *testing.T, st *Store) map[string]string {
	t.Helper()
	rows, err := st.db.QueryContext(t.Context(), `SELECT code_hash, status FROM redeem_codes`)
	if err != nil {
		t.Fatalf("query redeem_codes: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var hash, status string
		if err := rows.Scan(&hash, &status); err != nil {
			t.Fatalf("scan redeem_codes: %v", err)
		}
		out[hash] = status
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate redeem_codes: %v", err)
	}
	return out
}

func TestM6RedeemCodesListJoinAndPurgeExpired(t *testing.T) {
	ctx := t.Context()
	st := openM6OpsStore(t)
	actor := domain.Actor{UserID: "adm_m6", IP: "127.0.0.1"}
	user, err := st.CreateUser(ctx, domain.User{Email: "m6-redeemer@example.test", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	expiredAt := now.Add(-time.Hour)
	futureAt := now.Add(24 * time.Hour)
	amount := int64(5_000_000)

	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		ID: "rdb_m6_expired", Kind: "wallet", AmountMicro: &amount, CodeCount: 3, CodeExpiresAt: &expiredAt,
	}, []RedeemCodeRecord{
		{CodeHash: "m6hash_exp_unused_1", CodeHint: "HINT-EXP-U1"},
		{CodeHash: "m6hash_exp_redeemed", CodeHint: "HINT-EXP-R1"},
		{CodeHash: "m6hash_exp_unused_2", CodeHint: "HINT-EXP-U2"},
	}); err != nil {
		t.Fatalf("create expired batch: %v", err)
	}
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		ID: "rdb_m6_future", Kind: "wallet", AmountMicro: &amount, CodeCount: 3, CodeExpiresAt: &futureAt,
	}, []RedeemCodeRecord{
		{CodeHash: "m6hash_future_unused", CodeHint: "HINT-FUT-U1"},
		{CodeHash: "m6hash_future_redeemed", CodeHint: "HINT-FUT-R1"},
		{CodeHash: "m6hash_future_revoked", CodeHint: "HINT-FUT-V1"},
	}); err != nil {
		t.Fatalf("create future batch: %v", err)
	}
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		ID: "rdb_m6_never", Kind: "wallet", AmountMicro: &amount, CodeCount: 1,
	}, []RedeemCodeRecord{
		{CodeHash: "m6hash_never_unused", CodeHint: "HINT-NEV-U1"},
	}); err != nil {
		t.Fatalf("create no-expiry batch: %v", err)
	}
	if _, err := st.RedeemCode(ctx, user.ID, "m6hash_exp_redeemed", expiredAt.Add(-time.Minute)); err != nil {
		t.Fatalf("redeem expired-batch code before expiry: %v", err)
	}
	if _, err := st.RedeemCode(ctx, user.ID, "m6hash_future_redeemed", now); err != nil {
		t.Fatalf("redeem future code: %v", err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE redeem_codes SET status = 'revoked' WHERE code_hash = 'm6hash_future_revoked'`); err != nil {
		t.Fatalf("seed revoked code: %v", err)
	}

	all, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{})
	if err != nil || total != 7 || len(all) != 7 {
		t.Fatalf("list all redeem codes total=%d len=%d err=%v", total, len(all), err)
	}
	byKey := make(map[string]domain.RedeemCodeRow, len(all))
	for _, row := range all {
		byKey[row.BatchID+"/"+row.CodeHint] = row
		if row.AmountMicro == nil || *row.AmountMicro != amount || row.PlanID != nil {
			t.Fatalf("wallet row amount/plan mismatch: %+v", row)
		}
		if row.Kind != "wallet" || row.CreatedAt.IsZero() || row.CodeHint == "" {
			t.Fatalf("row metadata mismatch: %+v", row)
		}
	}
	row := byKey["rdb_m6_expired/HINT-EXP-R1"]
	if row.Status != domain.RedeemCodeStatusRedeemed || row.RedeemedByEmail == nil || *row.RedeemedByEmail != user.Email ||
		row.RedeemedAt == nil || row.CodeExpiresAt == nil || !row.CodeExpiresAt.Equal(expiredAt) {
		t.Fatalf("redeemed expired-batch row mismatch: %+v", row)
	}
	row = byKey["rdb_m6_expired/HINT-EXP-U1"]
	if row.Status != domain.RedeemCodeStatusUnused || row.RedeemedByEmail != nil || row.RedeemedAt != nil ||
		row.CodeExpiresAt == nil || !row.CodeExpiresAt.Equal(expiredAt) {
		t.Fatalf("unused expired-batch row mismatch: %+v", row)
	}
	row = byKey["rdb_m6_future/HINT-FUT-R1"]
	if row.Status != domain.RedeemCodeStatusRedeemed || row.RedeemedByEmail == nil || *row.RedeemedByEmail != user.Email ||
		row.RedeemedAt == nil || row.CodeExpiresAt == nil || !row.CodeExpiresAt.Equal(futureAt) {
		t.Fatalf("redeemed future row mismatch: %+v", row)
	}
	row = byKey["rdb_m6_future/HINT-FUT-V1"]
	if row.Status != domain.RedeemCodeStatusRevoked || row.RedeemedByEmail != nil || row.RedeemedAt != nil {
		t.Fatalf("revoked future row mismatch: %+v", row)
	}
	row = byKey["rdb_m6_never/HINT-NEV-U1"]
	if row.Status != domain.RedeemCodeStatusUnused || row.CodeExpiresAt != nil {
		t.Fatalf("no-expiry row mismatch: %+v", row)
	}

	batchRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{BatchID: "rdb_m6_expired"})
	if err != nil || total != 3 || len(batchRows) != 3 {
		t.Fatalf("batch filter total=%d len=%d err=%v", total, len(batchRows), err)
	}
	redeemedRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{Status: domain.RedeemCodeStatusRedeemed})
	if err != nil || total != 2 || len(redeemedRows) != 2 {
		t.Fatalf("status filter total=%d len=%d err=%v", total, len(redeemedRows), err)
	}
	comboRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{BatchID: "rdb_m6_future", Status: domain.RedeemCodeStatusRevoked})
	if err != nil || total != 1 || len(comboRows) != 1 || comboRows[0].CodeHint != "HINT-FUT-V1" {
		t.Fatalf("combined filter rows=%+v total=%d err=%v", comboRows, total, err)
	}
	pageRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{Limit: 2, Offset: 1})
	if err != nil || total != 7 || len(pageRows) != 2 {
		t.Fatalf("paged list total=%d len=%d err=%v", total, len(pageRows), err)
	}
	lastRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{Limit: 2, Offset: 6})
	if err != nil || total != 7 || len(lastRows) != 1 {
		t.Fatalf("last page total=%d len=%d err=%v", total, len(lastRows), err)
	}
	emptyRows, total, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{BatchID: "missing"})
	if err != nil || total != 0 || len(emptyRows) != 0 {
		t.Fatalf("missing batch rows=%+v total=%d err=%v", emptyRows, total, err)
	}
	if _, _, err := st.ListRedeemCodes(ctx, domain.RedeemCodeFilter{Status: "bogus"}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("invalid status filter err = %v, want ErrInvalidConfig", err)
	}

	revoked, err := st.PurgeInvalidRedeemCodes(ctx, actor, now)
	if err != nil || revoked != 2 {
		t.Fatalf("purge-invalid revoked=%d err=%v, want 2", revoked, err)
	}
	statuses := m6OpsCodeStatuses(t, st)
	want := map[string]string{
		"m6hash_exp_unused_1":    domain.RedeemCodeStatusRevoked,
		"m6hash_exp_redeemed":    domain.RedeemCodeStatusRedeemed,
		"m6hash_exp_unused_2":    domain.RedeemCodeStatusRevoked,
		"m6hash_future_unused":   domain.RedeemCodeStatusUnused,
		"m6hash_future_redeemed": domain.RedeemCodeStatusRedeemed,
		"m6hash_future_revoked":  domain.RedeemCodeStatusRevoked,
		"m6hash_never_unused":    domain.RedeemCodeStatusUnused,
	}
	for hash, status := range want {
		if statuses[hash] != status {
			t.Fatalf("after purge %s status=%q want %q", hash, statuses[hash], status)
		}
	}
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "redeem_codes.purge_invalid", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("purge audit total=%d logs=%+v err=%v", total, logs, err)
	}
	if logs[0].ActorID != actor.UserID || logs[0].Target != "redeem_codes" || logs[0].IP != actor.IP {
		t.Fatalf("purge audit mismatch: %+v", logs[0])
	}
	var detail map[string]any
	if err := json.Unmarshal(logs[0].Detail, &detail); err != nil || detail["revoked"] != float64(2) {
		t.Fatalf("purge audit detail=%s err=%v", logs[0].Detail, err)
	}
	if revoked, err = st.PurgeInvalidRedeemCodes(ctx, actor, now); err != nil || revoked != 0 {
		t.Fatalf("second purge-invalid revoked=%d err=%v, want 0", revoked, err)
	}
	if got := m6OpsAuditCount(t, st, "redeem_codes.purge_invalid"); got != 2 {
		t.Fatalf("purge audit count = %d, want 2", got)
	}
}

func TestM6RedeemPurgeAuditFailureRollsBack(t *testing.T) {
	ctx := t.Context()
	st := openM6OpsStore(t)
	actor := domain.Actor{UserID: "adm_m6", IP: "127.0.0.1"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	boundaryExpiry := now
	futureExpiry := now.Add(time.Hour)
	amount := int64(1_000_000)

	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		ID: "rdb_m6_rb_exp", Kind: "wallet", AmountMicro: &amount, CodeCount: 3, CodeExpiresAt: &boundaryExpiry,
	}, []RedeemCodeRecord{
		{CodeHash: "m6hash_rb_exp_1", CodeHint: "HINT-RB-EXP-1"},
		{CodeHash: "m6hash_rb_exp_2", CodeHint: "HINT-RB-EXP-2"},
		{CodeHash: "m6hash_rb_exp_3", CodeHint: "HINT-RB-EXP-3"},
	}); err != nil {
		t.Fatalf("create boundary-expiry batch: %v", err)
	}
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{
		ID: "rdb_m6_rb_fut", Kind: "wallet", AmountMicro: &amount, CodeCount: 1, CodeExpiresAt: &futureExpiry,
	}, []RedeemCodeRecord{{CodeHash: "m6hash_rb_fut", CodeHint: "HINT-RB-FUT"}}); err != nil {
		t.Fatalf("create future-expiry batch: %v", err)
	}

	if _, err := st.SQLDB().ExecContext(ctx, `CREATE TRIGGER m6_fail_purge_audit BEFORE INSERT ON admin_audit_logs BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END;`); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	if _, err := st.PurgeInvalidRedeemCodes(ctx, actor, now); err == nil {
		t.Fatal("expected purge-invalid to fail when audit insert fails")
	}
	statuses := m6OpsCodeStatuses(t, st)
	for _, hash := range []string{"m6hash_rb_exp_1", "m6hash_rb_exp_2", "m6hash_rb_exp_3", "m6hash_rb_fut"} {
		if statuses[hash] != domain.RedeemCodeStatusUnused {
			t.Fatalf("purge update not rolled back for %s: %+v", hash, statuses)
		}
	}
	if got := m6OpsAuditCount(t, st, "redeem_codes.purge_invalid"); got != 0 {
		t.Fatalf("purge audits after rollback = %d, want 0", got)
	}

	if _, err := st.SQLDB().ExecContext(ctx, `DROP TRIGGER m6_fail_purge_audit;`); err != nil {
		t.Fatalf("drop audit failure trigger: %v", err)
	}
	revoked, err := st.PurgeInvalidRedeemCodes(ctx, actor, now)
	if err != nil || revoked != 3 {
		t.Fatalf("purge at expiry boundary revoked=%d err=%v, want 3", revoked, err)
	}
	statuses = m6OpsCodeStatuses(t, st)
	for _, hash := range []string{"m6hash_rb_exp_1", "m6hash_rb_exp_2", "m6hash_rb_exp_3"} {
		if statuses[hash] != domain.RedeemCodeStatusRevoked {
			t.Fatalf("purge status mismatch for %s after retry: %+v", hash, statuses)
		}
	}
	if statuses["m6hash_rb_fut"] != domain.RedeemCodeStatusUnused {
		t.Fatalf("future code purged after retry: %+v", statuses)
	}
	if got := m6OpsAuditCount(t, st, "redeem_codes.purge_invalid"); got != 1 {
		t.Fatalf("purge audits after retry = %d, want 1", got)
	}
}
