package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func openAuthTestStore(t *testing.T) (*store.Store, *Service) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, NewService(st)
}

func TestWhitelistOnlyExplicitlyIgnoresBareWildcard(t *testing.T) {
	pubModel := domain.Model{ID: "gpt-5.2", AccessMode: domain.AccessPublic}
	wlModel := domain.Model{ID: "claude-opus-vip", AccessMode: domain.AccessWhitelistOnly}

	if !CheckModelAccess(pubModel, []string{"*"}, []string{"*"}) {
		t.Fatal("public model must allow wildcard tier & key")
	}
	// Bare "*" on EITHER tier OR key MUST NOT grant whitelist_only model!
	if CheckModelAccess(wlModel, []string{"*"}, []string{"*"}) {
		t.Fatal("whitelist_only must ignore bare '*' on tier & key")
	}
	if CheckModelAccess(wlModel, []string{"claude-opus-vip"}, []string{"*"}) {
		t.Fatal("whitelist_only must ignore bare '*' on key even when tier allows it")
	}
	if CheckModelAccess(wlModel, []string{"*"}, []string{"claude-opus-vip"}) {
		t.Fatal("whitelist_only must ignore bare '*' on tier even when key allows it")
	}
	if !CheckModelAccess(wlModel, []string{"claude-opus-vip"}, []string{"claude-opus-vip"}) {
		t.Fatal("whitelist_only must permit explicit match on both tier and key")
	}
	if !CheckModelAccess(wlModel, []string{"claude-opus-*"}, []string{"claude-opus-vip"}) {
		t.Fatal("whitelist_only must permit non-bare prefix match")
	}
}

func TestFourExtractorsAndKeylessProbeGuard(t *testing.T) {
	ctx := context.Background()
	st, svc := openAuthTestStore(t)

	u, err := svc.CreateUser(ctx, "dev@example.test", "secretpass123", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	keyRec, rawKey, err := svc.CreateAPIKey(ctx, u.ID, "main", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	// Keyless request MUST return ErrUnauthorized (401).
	noKeyReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if _, err := svc.AuthenticateAPIKey(ctx, noKeyReq); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("keyless request err = %v, want ErrUnauthorized", err)
	}

	cases := []struct {
		name   string
		build  func() *http.Request
		source string
	}{
		{
			name: "bearer",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				r.Header.Set("Authorization", "Bearer "+rawKey)
				return r
			},
			source: "bearer",
		},
		{
			name: "x-api-key",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
				r.Header.Set("x-api-key", rawKey)
				return r
			},
			source: "x-api-key",
		},
		{
			name: "x-goog-api-key",
			build: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini:generateContent", nil)
				r.Header.Set("x-goog-api-key", rawKey)
				return r
			},
			source: "x-goog-api-key",
		},
		{
			name: "query_key",
			build: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini:generateContent?key="+rawKey, nil)
			},
			source: "query_key",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ac, err := svc.AuthenticateAPIKey(ctx, tc.build())
			if err != nil {
				t.Fatalf("AuthenticateAPIKey failed: %v", err)
			}
			if ac.User.ID != u.ID || ac.Key.ID != keyRec.ID || ac.KeySource != tc.source {
				t.Fatalf("unexpected auth ctx: %+v", ac)
			}
		})
	}

	// Revoked key MUST fail with ErrUnauthorized.
	if err := st.RevokeAPIKey(ctx, keyRec.ID); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	reqRevoked := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqRevoked.Header.Set("Authorization", "Bearer "+rawKey)
	if _, err := svc.AuthenticateAPIKey(ctx, reqRevoked); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("revoked key err = %v, want ErrUnauthorized", err)
	}

	// Expired key MUST fail with ErrUnauthorized.
	past := time.Now().UTC().Add(-time.Minute)
	_, expRaw, err := svc.CreateAPIKey(ctx, u.ID, "exp", []string{"*"}, nil, nil, &past)
	if err != nil {
		t.Fatalf("CreateAPIKey expired: %v", err)
	}
	reqExp := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqExp.Header.Set("Authorization", "Bearer "+expRaw)
	if _, err := svc.AuthenticateAPIKey(ctx, reqExp); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expired key err = %v, want ErrUnauthorized", err)
	}
}

func TestSessionLifecycleAndBootstrapAdmin(t *testing.T) {
	ctx := context.Background()
	_, svc := openAuthTestStore(t)

	if err := svc.BootstrapAdmin(ctx, "admin@example.test", "AdminPass123!"); err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	u, rawTok, sess, err := svc.Login(ctx, "admin@example.test", "AdminPass123!", "127.0.0.1", "test")
	if err != nil || u.Role != domain.RoleAdmin || sess.CSRFToken == "" {
		t.Fatalf("Login failed: u=%+v err=%v", u, err)
	}
	gotU, gotSess, err := svc.AuthenticateSession(ctx, rawTok)
	if err != nil || gotU.ID != u.ID || gotSess.CSRFToken != sess.CSRFToken {
		t.Fatalf("AuthenticateSession failed: err=%v", err)
	}
	if err := svc.Logout(ctx, rawTok); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, _, err := svc.AuthenticateSession(ctx, rawTok); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized after logout, got %v", err)
	}
}
