package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM6StoreSessionsActiveListOwnerDeleteAndRevokeOthers(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		st, err := Open(t.Context(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "m6-session-store-test"})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		exerciseM6StoreSessions(t, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			exerciseM6StoreSessions(t, openM6SessionPostgresStore(t, dsn))
		})
	}
}

// openM6SessionPostgresStore isolates the Postgres test in a throwaway schema on a single connection.
func openM6SessionPostgresStore(t *testing.T, dsn string) *Store {
	t.Helper()
	ctx := t.Context()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open postgres: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	schema := newID("m6_sessions_test")
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema %s: %v", schema, err)
	}
	if _, err := db.ExecContext(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatalf("set search_path %s: %v", schema, err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.ExecContext(dropCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})
	st := &Store{db: db, driver: DriverPostgres}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate postgres schema %s: %v", schema, err)
	}
	return st
}

func exerciseM6StoreSessions(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	tag := newID("m6")

	userA, err := st.CreateUser(ctx, domain.User{
		Email: tag + "-a@example.test", PasswordHash: "m6-hash-a", Role: domain.RoleUser, Status: "active",
	})
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	userB, err := st.CreateUser(ctx, domain.User{
		Email: tag + "-b@example.test", PasswordHash: "m6-hash-b", Role: domain.RoleUser, Status: "active",
	})
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}

	base := time.Now().UTC().Truncate(time.Second)
	future := base.Add(2 * time.Hour)
	past := base.Add(-2 * time.Hour)
	seed := func(userID, ip, ua string, expires time.Time) domain.Session {
		t.Helper()
		sess, err := st.CreateSession(ctx, domain.Session{
			ID:        newID("ses"),
			UserID:    userID,
			TokenHash: "hash-" + newID("tok"),
			CSRFToken: "csrf-" + newID("tok"),
			ExpiresAt: expires,
			IPAddr:    ip,
			UserAgent: ua,
		})
		if err != nil {
			t.Fatalf("create session for %s: %v", userID, err)
		}
		return sess
	}

	a1 := seed(userA.ID, "203.0.113.1", "A1-UA/1.0", future)
	a2 := seed(userA.ID, "203.0.113.2", "A2-UA/1.0", future.Add(time.Hour))
	b1 := seed(userB.ID, "203.0.113.3", "B1-UA/1.0", future)

	listA, err := st.ListActiveUserSessions(ctx, userA.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("list A: %v", err)
	}
	if len(listA) != 2 || !m6HasSession(listA, a1.ID) || !m6HasSession(listA, a2.ID) || m6HasSession(listA, b1.ID) {
		t.Fatalf("active list A = %+v, want only a1 and a2", listA)
	}
	gotA1 := m6FindSession(listA, a1.ID)
	if gotA1 == nil || gotA1.IPAddr != a1.IPAddr || gotA1.UserAgent != a1.UserAgent || !gotA1.ExpiresAt.Equal(future) || gotA1.IsCurrent {
		t.Fatalf("listed session a1 = %+v, want safe view with ip/ua/expires and is_current false", gotA1)
	}
	listB, err := st.ListActiveUserSessions(ctx, userB.ID, time.Now().UTC())
	if err != nil || len(listB) != 1 || listB[0].ID != b1.ID {
		t.Fatalf("active list B = %+v err=%v, want only b1", listB, err)
	}

	// Foreign and missing deletes are indistinguishable and leave rows intact.
	if err := st.DeleteUserSession(ctx, userA.ID, b1.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign delete err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, b1.TokenHash); err != nil {
		t.Fatalf("foreign session was deleted: %v", err)
	}
	if err := st.DeleteUserSession(ctx, userA.ID, "ses_missing_"+tag); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing delete err = %v, want ErrNotFound", err)
	}

	// Owner-scoped single delete removes only the target session.
	if err := st.DeleteUserSession(ctx, userA.ID, a2.ID); err != nil {
		t.Fatalf("delete a2: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, a2.TokenHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted a2 lookup err = %v, want ErrNotFound", err)
	}
	listA, err = st.ListActiveUserSessions(ctx, userA.ID, time.Now().UTC())
	if err != nil || len(listA) != 1 || listA[0].ID != a1.ID {
		t.Fatalf("after deleting a2 list A = %+v err=%v", listA, err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, b1.TokenHash); err != nil {
		t.Fatalf("b1 removed by owner-scoped delete: %v", err)
	}

	// Revoke-others keeps only the supplied token hash for that user.
	a3 := seed(userA.ID, "203.0.113.4", "A3-UA/1.0", future)
	revoked, err := st.DeleteUserSessionsExcept(ctx, userA.ID, a1.TokenHash)
	if err != nil || revoked != 1 {
		t.Fatalf("DeleteUserSessionsExcept = %d err=%v, want 1", revoked, err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, a3.TokenHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a3 lookup err = %v, want ErrNotFound", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, a1.TokenHash); err != nil {
		t.Fatalf("kept session a1 missing: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, b1.TokenHash); err != nil {
		t.Fatalf("other user's b1 removed by revoke-others: %v", err)
	}

	// Expired sessions are never returned in the active list.
	_ = seed(userA.ID, "203.0.113.5", "A-Expired-UA/1.0", past)
	listA, err = st.ListActiveUserSessions(ctx, userA.ID, time.Now().UTC())
	if err != nil || len(listA) != 1 || listA[0].ID != a1.ID {
		t.Fatalf("active list with expired row = %+v err=%v, want only a1", listA, err)
	}
	empty, err := st.ListActiveUserSessions(ctx, "usr_missing_"+tag, time.Now().UTC())
	if err != nil || len(empty) != 0 {
		t.Fatalf("missing user list = %+v err=%v, want empty", empty, err)
	}
}

func m6HasSession(list []domain.SessionView, id string) bool {
	return m6FindSession(list, id) != nil
}

func m6FindSession(list []domain.SessionView, id string) *domain.SessionView {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}
