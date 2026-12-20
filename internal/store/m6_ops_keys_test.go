package store

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func openM6OpsStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.Context(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-key-m6-ops"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func m6OpsAuditCount(t *testing.T, st *Store, action string) int64 {
	t.Helper()
	var n int64
	if err := st.db.QueryRowContext(t.Context(), st.rebind(`SELECT COUNT(*) FROM admin_audit_logs WHERE action = ?`), action).Scan(&n); err != nil {
		t.Fatalf("count audits %q: %v", action, err)
	}
	return n
}

func TestAPIKeyAllowlistAndAdminEdit(t *testing.T) {
	ctx := t.Context()
	st := openM6OpsStore(t)
	u, err := st.CreateUser(ctx, domain.User{Email: "allowlist@example.test", PasswordHash: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	key := domain.APIKey{UserID: u.ID, KeyPrefix: "fixture-prefix", KeyHash: "fixture-hash", AllowedIPs: []string{"bad"}}
	if _, err := st.CreateAPIKey(ctx, key); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("invalid create: %v", err)
	}
	key.AllowedIPs = nil
	key, err = st.CreateAPIKey(ctx, key)
	if err != nil || key.AllowedIPs == nil || len(key.AllowedIPs) != 0 {
		t.Fatalf("empty allowlist did not round-trip: %v", err)
	}
	actor := domain.Actor{UserID: "admin", IP: "192.0.2.1"}
	key, err = st.AdminSetAPIKeyStatus(ctx, actor, key.ID, domain.APIKeyStatusDisabled)
	if err != nil {
		t.Fatal(err)
	}
	key.AllowedIPs = []string{"2001:db8::3/64"}
	if _, err := st.AdminUpdateAPIKey(ctx, domain.Actor{}, key); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("update without audit actor: %v", err)
	}
	if got, err := st.GetAPIKeyByID(ctx, key.ID); err != nil || len(got.AllowedIPs) != 0 {
		t.Fatalf("failed audit did not roll back allowlist: %v", err)
	}
	key, err = st.AdminUpdateAPIKey(ctx, actor, key)
	if err != nil || key.Status != domain.APIKeyStatusDisabled || len(key.AllowedIPs) != 1 || key.AllowedIPs[0] != "2001:db8::/64" || m6OpsAuditCount(t, st, "api_key.update") != 1 {
		t.Fatalf("admin edit did not persist normalized IPs and audit: %v", err)
	}
	key.AllowedIPs = []string{"203.0.113.5:80"}
	if _, err := st.UpdateAPIKey(ctx, key); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("invalid owner update: %v", err)
	}
	key.AllowedIPs = nil
	if got, err := st.UpdateAPIKey(ctx, key); err != nil || len(got.AllowedIPs) != 1 {
		t.Fatalf("omitting the allowlist removed the restriction: %v", err)
	}
	if err := st.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdminUpdateAPIKey(ctx, actor, key); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("admin edit of revoked key: %v", err)
	}
	if _, err := st.AdminUpdateAPIKey(ctx, actor, domain.APIKey{ID: "missing"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("admin edit of missing key: %v", err)
	}
}

func TestM6KeyStatusOwnedPauseEditResumeAndRevoked(t *testing.T) {
	ctx := t.Context()
	st := openM6OpsStore(t)
	owner, err := st.CreateUser(ctx, domain.User{Email: "m6-owner@example.test", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	other, err := st.CreateUser(ctx, domain.User{Email: "m6-other@example.test", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID: owner.ID, Name: "primary", KeyPrefix: "sk-rm-m6", KeyHash: "hash-key-owner",
	})
	if err != nil || key.Status != domain.APIKeyStatusActive {
		t.Fatalf("create key: %+v err=%v", key, err)
	}

	paused, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, domain.APIKeyStatusDisabled)
	if err != nil || paused.Status != domain.APIKeyStatusDisabled {
		t.Fatalf("pause key: %+v err=%v", paused, err)
	}

	// Paused keys remain editable and keep their disabled status.
	paused.Name = "renamed-while-paused"
	paused.RPMLimit = intPtr(7)
	edited, err := st.UpdateAPIKey(ctx, paused)
	if err != nil || edited.Name != "renamed-while-paused" || edited.Status != domain.APIKeyStatusDisabled {
		t.Fatalf("edit paused key: %+v err=%v", edited, err)
	}
	if edited.RPMLimit == nil || *edited.RPMLimit != 7 {
		t.Fatalf("paused key rpm_limit = %v, want 7", edited.RPMLimit)
	}

	// Other owners get not-found for status transitions and edits; nothing changes.
	if _, err := st.SetOwnedAPIKeyStatus(ctx, other.ID, key.ID, domain.APIKeyStatusActive); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other owner status err = %v, want ErrNotFound", err)
	}
	if _, err := st.UpdateAPIKey(ctx, domain.APIKey{ID: key.ID, UserID: other.ID, Name: "hijack"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other owner edit err = %v, want ErrNotFound", err)
	}
	check, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || check.Status != domain.APIKeyStatusDisabled || check.Name != "renamed-while-paused" {
		t.Fatalf("key mutated by other owner: %+v err=%v", check, err)
	}

	if _, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, domain.APIKeyStatusRevoked); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("revoked target err = %v, want ErrInvalidConfig", err)
	}

	resumed, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, domain.APIKeyStatusActive)
	if err != nil || resumed.Status != domain.APIKeyStatusActive {
		t.Fatalf("resume key: %+v err=%v", resumed, err)
	}

	if err := st.RevokeAPIKey(ctx, key.ID); err != nil {
		t.Fatalf("revoke key: %v", err)
	}
	actor := domain.Actor{UserID: "adm_m6", IP: "127.0.0.1"}
	for _, target := range []string{domain.APIKeyStatusActive, domain.APIKeyStatusDisabled} {
		if _, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, target); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("revoked owned transition to %s err = %v, want ErrConflict", target, err)
		}
		if _, err := st.AdminSetAPIKeyStatus(ctx, actor, key.ID, target); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("revoked admin transition to %s err = %v, want ErrConflict", target, err)
		}
	}
	if _, err := st.UpdateAPIKey(ctx, domain.APIKey{ID: key.ID, UserID: owner.ID, Name: "after-revoke"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("edit revoked key err = %v, want ErrNotFound", err)
	}

	// Admin pauses/resumes another user's key and audits each successful transition atomically.
	targetKey, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID: other.ID, Name: "admin-target", KeyPrefix: "sk-rm-m6b", KeyHash: "hash-key-other",
	})
	if err != nil {
		t.Fatalf("create target key: %v", err)
	}
	got, err := st.AdminSetAPIKeyStatus(ctx, actor, targetKey.ID, domain.APIKeyStatusDisabled)
	if err != nil || got.Status != domain.APIKeyStatusDisabled {
		t.Fatalf("admin pause: %+v err=%v", got, err)
	}
	if _, err := st.AdminSetAPIKeyStatus(ctx, actor, targetKey.ID, domain.APIKeyStatusActive); err != nil {
		t.Fatalf("admin resume: %v", err)
	}
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "api_key.status.update", Limit: 10})
	if err != nil || total != 2 || len(logs) != 2 {
		t.Fatalf("key status audits total=%d logs=%+v err=%v", total, logs, err)
	}
	for _, entry := range logs {
		if entry.ActorID != actor.UserID || entry.Target != targetKey.ID || entry.IP != actor.IP {
			t.Fatalf("key status audit mismatch: %+v", entry)
		}
		var detail map[string]any
		if err := json.Unmarshal(entry.Detail, &detail); err != nil {
			t.Fatalf("decode key audit detail: %v", err)
		}
		if detail["status"] == nil || detail["previous_status"] == nil {
			t.Fatalf("key audit detail missing status fields: %s", entry.Detail)
		}
	}
	// The revoked key never produced a successful audit row.
	for _, entry := range logs {
		if entry.Target == key.ID {
			t.Fatalf("revoked key produced audit entry: %+v", entry)
		}
	}
}

func TestM6KeyStatusRaceSafeAndAuditRollback(t *testing.T) {
	ctx := t.Context()
	st := openM6OpsStore(t)
	owner, err := st.CreateUser(ctx, domain.User{Email: "m6-race@example.test", PasswordHash: "hash"})
	if err != nil {
		t.Fatalf("create owner: %v", err)
	}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID: owner.ID, Name: "race-key", KeyPrefix: "sk-rm-race", KeyHash: "hash-key-race",
	})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			target := domain.APIKeyStatusDisabled
			if i%2 == 0 {
				target = domain.APIKeyStatusActive
			}
			if _, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, target); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent active/disabled transition failed: %v", err)
	}
	got, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || (got.Status != domain.APIKeyStatusActive && got.Status != domain.APIKeyStatusDisabled) {
		t.Fatalf("post-toggle status = %q err=%v", got.Status, err)
	}

	if _, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, domain.APIKeyStatusActive); err != nil {
		t.Fatalf("reset active: %v", err)
	}
	startRevoke := make(chan struct{})
	var wgRevoke sync.WaitGroup
	revokeErrs := make(chan error, workers+1)
	wgRevoke.Add(1)
	go func() {
		defer wgRevoke.Done()
		<-startRevoke
		revokeErrs <- st.RevokeAPIKey(ctx, key.ID)
	}()
	for i := 0; i < workers; i++ {
		wgRevoke.Add(1)
		go func(i int) {
			defer wgRevoke.Done()
			<-startRevoke
			target := domain.APIKeyStatusDisabled
			if i%2 == 0 {
				target = domain.APIKeyStatusActive
			}
			_, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, target)
			if err != nil && !errors.Is(err, domain.ErrConflict) {
				revokeErrs <- err
			}
		}(i)
	}
	close(startRevoke)
	wgRevoke.Wait()
	close(revokeErrs)
	for err := range revokeErrs {
		if err != nil {
			t.Fatalf("race with revoke failed: %v", err)
		}
	}
	final, err := st.GetAPIKeyByID(ctx, key.ID)
	if err != nil || final.Status != domain.APIKeyStatusRevoked {
		t.Fatalf("final status after revoke race = %q err=%v, want revoked", final.Status, err)
	}
	if _, err := st.SetOwnedAPIKeyStatus(ctx, owner.ID, key.ID, domain.APIKeyStatusActive); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("resume after revoke err = %v, want ErrConflict", err)
	}

	// Audit failure must roll back the admin status update.
	rollbackKey, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID: owner.ID, Name: "rollback-key", KeyPrefix: "sk-rm-rollback", KeyHash: "hash-key-rollback",
	})
	if err != nil {
		t.Fatalf("create rollback key: %v", err)
	}
	actor := domain.Actor{UserID: "adm_m6", IP: "203.0.113.9"}
	if _, err := st.SQLDB().ExecContext(ctx, `CREATE TRIGGER m6_fail_key_audit BEFORE INSERT ON admin_audit_logs BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END;`); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	if _, err := st.AdminSetAPIKeyStatus(ctx, actor, rollbackKey.ID, domain.APIKeyStatusDisabled); err == nil {
		t.Fatal("expected admin key transition to fail when audit insert fails")
	}
	afterFail, err := st.GetAPIKeyByID(ctx, rollbackKey.ID)
	if err != nil || afterFail.Status != domain.APIKeyStatusActive {
		t.Fatalf("key status after audit failure = %q err=%v, want active rollback", afterFail.Status, err)
	}
	if got := m6OpsAuditCount(t, st, "api_key.status.update"); got != 0 {
		t.Fatalf("audits after failed transition = %d, want 0", got)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `DROP TRIGGER m6_fail_key_audit;`); err != nil {
		t.Fatalf("drop audit failure trigger: %v", err)
	}
	gotKey, err := st.AdminSetAPIKeyStatus(ctx, actor, rollbackKey.ID, domain.APIKeyStatusDisabled)
	if err != nil || gotKey.Status != domain.APIKeyStatusDisabled {
		t.Fatalf("admin pause after trigger removal: %+v err=%v", gotKey, err)
	}
	if got := m6OpsAuditCount(t, st, "api_key.status.update"); got != 1 {
		t.Fatalf("audits after successful transition = %d, want 1", got)
	}
}

func intPtr(v int) *int { return &v }
