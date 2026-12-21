package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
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

func TestTOTPEnrollmentCodeCannotLogIn(t *testing.T) {
	_, svc := openAuthTestStore(t)
	ctx := t.Context()
	now := time.Unix(1_800_000_000, 0)
	svc.SetClockForTest(func() time.Time { return now })
	user, err := svc.CreateUser(ctx, "enroll@example.test", "test-password", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: user.ID}
	secret, _, err := svc.SetupTOTP(ctx, actor, user, "Test")
	if err != nil {
		t.Fatal(err)
	}
	code, err := GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.EnableTOTP(ctx, actor, user.ID, code); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.LoginWithTOTP(ctx, user.Email, "test-password", code, "192.0.2.1", ""); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("login with enrollment code: %v, want invalid TOTP", err)
	}
}

func TestTOTPReplayAndReset(t *testing.T) {
	ctx := t.Context()
	cfg := store.Config{Driver: store.DriverSQLite, DSN: filepath.Join(t.TempDir(), "auth.db"), SecretKey: "test-totp-restart"}
	now := time.Unix(1_800_000_000, 0)
	open := func() (*store.Store, *Service) {
		t.Helper()
		st, err := store.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		svc := NewService(st)
		svc.SetClockForTest(func() time.Time { return now })
		return st, svc
	}
	st, svc := open()
	user, err := svc.CreateUser(ctx, "replay@example.test", "test-password", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: user.ID}
	setup := func() string {
		t.Helper()
		secret, _, err := svc.SetupTOTP(ctx, actor, user, "Test")
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	codeAt := func(secret string, at time.Time) string {
		t.Helper()
		code, err := GenerateTOTPCode(secret, at)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	if err := st.SetUserTOTP(ctx, actor, user.ID, secret, false, "auth.totp.setup"); err != nil {
		t.Fatal(err)
	}
	if err := svc.EnableTOTP(ctx, actor, user.ID, codeAt(secret, now)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	code := codeAt(secret, now)
	login := func() error {
		_, _, _, err := svc.LoginWithTOTP(ctx, user.Email, "test-password", code, "192.0.2.1", "")
		return err
	}
	results := make(chan error, 8)
	var wg sync.WaitGroup
	for range cap(results) {
		wg.Go(func() { results <- login() })
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, domain.ErrInvalidTOTP) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent logins = %d, want one", successes)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	_, svc = open()
	now = now.Add(30 * time.Second)
	if err := login(); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("replay after restart: %v", err)
	}
	if err := svc.DisableTOTP(ctx, actor, user.ID, code); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("disable with consumed code: %v", err)
	}
	code = codeAt(secret, now)
	if err := login(); err != nil {
		t.Fatalf("new code after restart: %v", err)
	}
	now = now.Add(30 * time.Second)
	if err := svc.DisableTOTP(ctx, actor, user.ID, codeAt(secret, now)); err != nil {
		t.Fatal(err)
	}
	// Restart enrollment at an earlier step to prove the prior counter was cleared.
	now = now.Add(-time.Minute)
	secret = setup()
	if err := svc.EnableTOTP(ctx, actor, user.ID, codeAt(secret, now)); err != nil {
		t.Fatalf("enrollment after reset: %v", err)
	}
}

func TestVerifyTOTPCodeStepAndCSRF(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	now := time.Unix(1_800_000_000, 0)
	for _, offset := range []time.Duration{-30 * time.Second, 0, 30 * time.Second} {
		at := now.Add(offset)
		code, err := GenerateTOTPCode(secret, at)
		if err != nil {
			t.Fatal(err)
		}
		if step, ok := VerifyTOTPCodeStep(secret, code, now); !ok || step != at.Unix()/30 {
			t.Fatalf("verify at offset %v = %d, %v", offset, step, ok)
		}
	}
	if VerifyCSRFToken("", "") || VerifyCSRFToken("fixture-a", "fixture-b") || !VerifyCSRFToken("fixture-a", "fixture-a") {
		t.Fatal("invalid CSRF comparison")
	}
}

func TestDisabledAndMissingAccountsWithWrongPassword(t *testing.T) {
	st, svc := openAuthTestStore(t)
	ctx := t.Context()
	u, err := svc.CreateUser(ctx, "disabled@example.test", "test-password", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SetUserStatus(ctx, domain.Actor{UserID: "admin"}, u.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	for _, email := range []string{u.Email, "missing@example.test"} {
		if _, _, _, err := svc.Login(ctx, email, "wrong-password", "192.0.2.1", ""); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("login with wrong password: %v, want unauthorized", err)
		}
	}
}

func TestAuthenticateAPIKeyIPAllowlist(t *testing.T) {
	st, svc := openAuthTestStore(t)
	ctx := t.Context()
	user, err := svc.CreateUser(ctx, "keys@example.test", "test-password", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	key, raw, err := svc.CreateAPIKeyWithOptions(ctx, CreateAPIKeyInput{UserID: user.ID, AllowedIPs: []string{"203.0.113.0/24"}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	r.RemoteAddr = "127.0.0.1:443"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.Header.Set("Authorization", "Bearer "+raw)
	if _, err := svc.AuthenticateAPIKey(ctx, r); !errors.Is(err, domain.ErrIPNotAllowed) {
		t.Fatalf("direct request with spoofed header: %v", err)
	}
	if saved, err := st.GetAPIKeyByID(ctx, key.ID); err != nil || saved.LastUsedAt != nil {
		t.Fatalf("rejected request modified last used: %v", err)
	}
	trusted, err := ParseTrustedProxyCIDRs("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	svc.SetTrustedProxies(trusted)
	if got, err := svc.AuthenticateAPIKey(ctx, r); err != nil || got.Key.ID != key.ID {
		t.Fatalf("trusted request: %v", err)
	}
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

func TestM11SetupPasswordAndEmailValidation(t *testing.T) {
	st, svc := openAuthTestStore(t)
	for _, password := range []string{"123456", "password", "admin123", "1234567890",
		" Password123 ", "          ", "九个中文字符呀哈哈", "short"} {
		if err := ValidateSetupPassword(password); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Error("an invalid setup password was accepted")
		}
	}
	if err := ValidateSetupPassword("长密码可以正常使用呀哈"); err != nil {
		t.Fatalf("valid Unicode password rejected: %v", err)
	}
	for _, email := range []string{"invalid", "name <someone@example.test>", "two@@example.test"} {
		_, _, _, err := svc.CompleteInitialSetup(t.Context(), InitialSetupInput{
			Email: email, Password: "Valid Setup Password!",
		})
		if !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("invalid email did not return a validation error: %v", err)
		}
	}
	if n, err := st.CountUsers(t.Context()); n != 0 || err != nil {
		t.Fatalf("invalid setup created a user: %d %v", n, err)
	}
}

func TestM11VerifyUserTOTPCodeConsumesStep(t *testing.T) {
	st, svc := openAuthTestStore(t)
	ctx := t.Context()
	user, err := svc.CreateUser(ctx, "setup-totp@example.test", "fixture-password", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.VerifyUserTOTPCode(ctx, user.ID, ""); err != nil {
		t.Fatalf("TOTP is optional for an unenrolled user: %v", err)
	}
	actor := domain.Actor{UserID: user.ID}
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserTOTP(ctx, actor, user.ID, secret, true, "fixture.enable"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_770_000_000, 0)
	svc.SetClockForTest(func() time.Time { return now })
	if err := svc.VerifyUserTOTPCode(ctx, user.ID, ""); !errors.Is(err, domain.ErrTOTPRequired) {
		t.Fatalf("missing code: %v", err)
	}
	if err := svc.VerifyUserTOTPCode(ctx, user.ID, "bad-code"); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("invalid code: %v", err)
	}
	code, err := GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.VerifyUserTOTPCode(ctx, user.ID, code); err != nil {
		t.Fatalf("valid code rejected: %v", err)
	}
	if err := svc.VerifyUserTOTPCode(ctx, user.ID, code); !errors.Is(err, domain.ErrInvalidTOTP) {
		t.Fatalf("used code was accepted: %v", err)
	}
}
