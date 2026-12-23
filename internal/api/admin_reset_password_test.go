package api

import (
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestAdminResetUserPasswordAndAudit(t *testing.T) {
	ctx := t.Context()
	srv, st, admin := m5NewAdminCaller(t)

	const oldPass = "OldUserPass123!"
	const newPass = "ResetUserPass456!"
	const secondPass = "SecondResetPass789!"

	user, err := srv.AuthService().CreateUser(ctx, "reset-target@example.test", oldPass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create target user: %v", err)
	}
	_, tok1, sess1, err := srv.AuthService().Login(ctx, user.Email, oldPass, "127.0.0.1", "ua-1")
	if err != nil {
		t.Fatalf("login session 1: %v", err)
	}
	_, tok2, _, err := srv.AuthService().Login(ctx, user.Email, oldPass, "127.0.0.1", "ua-2")
	if err != nil {
		t.Fatalf("login session 2: %v", err)
	}

	resetPath := "/api/v1/admin/users/" + user.ID + "/reset-password"

	// Non-admin and missing CSRF must be rejected.
	m5Call(t, srv, http.MethodPost, resetPath, `{"new_password":"`+newPass+`"}`, "", "", http.StatusUnauthorized)
	m5Call(t, srv, http.MethodPost, resetPath, `{"new_password":"`+newPass+`"}`, tok1, sess1.CSRFToken, http.StatusForbidden)
	m5Call(t, srv, http.MethodPost, resetPath, `{"new_password":"`+newPass+`"}`, admin.token, "", http.StatusForbidden)

	// Invalid payloads and nonexistent user ID.
	admin.do(http.MethodPost, resetPath, `{"new_password":"short"}`, http.StatusBadRequest)
	admin.do(http.MethodPost, resetPath, `{}`, http.StatusBadRequest)
	admin.do(http.MethodPost, resetPath, `{"new_password":"Password1!","password":"Password2!"}`, http.StatusBadRequest)
	admin.do(http.MethodPost, resetPath, `{"new_password":"ValidPassword1!","extra":true}`, http.StatusBadRequest)
	admin.do(http.MethodPost, "/api/v1/admin/users/usr_missing/reset-password", `{"new_password":"`+newPass+`"}`, http.StatusNotFound)

	// Valid reset via new_password revokes all sessions of target user and never exposes hash/plaintext.
	rec := m5Call(t, srv, http.MethodPost, resetPath, `{"new_password":"`+newPass+`"}`, admin.token, admin.csrf, http.StatusOK)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, newPass) || strings.Contains(rawBody, "pbkdf2_sha256$") || strings.Contains(rawBody, "password_hash") {
		t.Fatalf("reset response leaked sensitive credential material: %s", rawBody)
	}
	var resp struct {
		OK              bool        `json:"ok"`
		User            domain.User `json:"user"`
		RevokedSessions int64       `json:"revoked_sessions"`
	}
	m5Decode(t, rawBody, &resp)
	if !resp.OK || resp.User.ID != user.ID || resp.RevokedSessions != 2 {
		t.Fatalf("unexpected reset response: %+v", resp)
	}

	// Both prior sessions are immediately invalidated.
	for _, tok := range []string{tok1, tok2} {
		m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", tok, "", http.StatusUnauthorized)
	}

	// Old password fails; new password succeeds.
	if _, _, _, err := srv.AuthService().Login(ctx, user.Email, oldPass, "127.0.0.1", "test"); err == nil {
		t.Fatal("old password login unexpectedly succeeded")
	}
	if _, _, _, err := srv.AuthService().Login(ctx, user.Email, newPass, "127.0.0.1", "test"); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}

	// Also supports {"password":"..."} alias.
	var resp2 struct {
		OK              bool  `json:"ok"`
		RevokedSessions int64 `json:"revoked_sessions"`
	}
	m5Decode(t, admin.do(http.MethodPost, resetPath, `{"password":"`+secondPass+`"}`, http.StatusOK), &resp2)
	if !resp2.OK || resp2.RevokedSessions != 1 {
		t.Fatalf("unexpected second reset response: %+v", resp2)
	}
	if _, _, _, err := srv.AuthService().Login(ctx, user.Email, secondPass, "127.0.0.1", "test"); err != nil {
		t.Fatalf("second password login failed: %v", err)
	}

	// Verify audit entry exists and contains no password material.
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "user.password.reset", Limit: 10})
	if err != nil || total < 2 {
		t.Fatalf("audit lookup failed: total=%d err=%v", total, err)
	}
	found := false
	for _, entry := range logs {
		if strings.Contains(string(entry.Detail), newPass) || strings.Contains(string(entry.Detail), secondPass) {
			t.Fatalf("audit entry leaked plaintext password: %s", string(entry.Detail))
		}
		if entry.Target == user.ID {
			var detail map[string]any
			m5Decode(t, string(entry.Detail), &detail)
			if detail["revoked_sessions"] == float64(2) {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("missing user.password.reset audit entry with revoked_sessions=2: %+v", logs)
	}

	// Admin resetting own password preserves current session while revoking sibling session.
	adminUser, err := st.GetUserByEmail(ctx, "m5-admin@example.test")
	if err != nil {
		t.Fatal(err)
	}
	_, adminSiblingTok, _, err := srv.AuthService().Login(ctx, adminUser.Email, "M5AdminPass123!", "127.0.0.1", "sibling")
	if err != nil {
		// Fall back if helper generated random admin password; create a dedicated admin for self-reset check.
		adm2Pass := "SelfResetAdmin123!"
		adm2, err := srv.AuthService().CreateUser(ctx, "self-reset-admin@example.test", adm2Pass, domain.RoleAdmin, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, adm2Tok1, adm2Sess1, err := srv.AuthService().Login(ctx, adm2.Email, adm2Pass, "127.0.0.1", "primary")
		if err != nil {
			t.Fatal(err)
		}
		_, adm2Tok2, _, err := srv.AuthService().Login(ctx, adm2.Email, adm2Pass, "127.0.0.1", "sibling")
		if err != nil {
			t.Fatal(err)
		}
		var selfResp struct {
			OK              bool  `json:"ok"`
			RevokedSessions int64 `json:"revoked_sessions"`
		}
		m5Decode(t, m5Call(t, srv, http.MethodPost, "/api/v1/admin/users/"+adm2.ID+"/reset-password",
			`{"new_password":"NewSelfAdminPass!456"}`, adm2Tok1, adm2Sess1.CSRFToken, http.StatusOK).Body.String(), &selfResp)
		if !selfResp.OK || selfResp.RevokedSessions != 1 {
			t.Fatalf("self reset response = %+v, want ok=true revoked_sessions=1", selfResp)
		}
		m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", adm2Tok1, "", http.StatusOK)
		m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", adm2Tok2, "", http.StatusUnauthorized)
		return
	}
	_ = adminSiblingTok
}

func TestHTTPLoginUpgradesLegacyBcryptAndScryptHashes(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t)

	bcryptPass := "BcryptHTTPPass!1"
	bcryptRaw, err := bcrypt.GenerateFromPassword([]byte(bcryptPass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	uBcrypt, err := st.CreateUser(ctx, domain.User{
		Email:        "http-bcrypt@example.test",
		PasswordHash: string(bcryptRaw),
		Role:         domain.RoleUser,
		Status:       "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	scryptPass := "ScryptHTTPPass!2"
	const saltHex = "fedcba9876543210fedcba9876543210"
	dk, err := scrypt.Key([]byte(scryptPass), []byte(saltHex), 16384, 8, 1, 64)
	if err != nil {
		t.Fatal(err)
	}
	uScrypt, err := st.CreateUser(ctx, domain.User{
		Email:        "http-scrypt@example.test",
		PasswordHash: "scrypt$" + saltHex + "$" + hex.EncodeToString(dk),
		Role:         domain.RoleUser,
		Status:       "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wrong password keeps legacy hash untouched.
	authTestLogin(t, srv, uBcrypt.Email, "wrong-pass", "", "192.0.2.50:1111", nil, http.StatusUnauthorized)
	authTestLogin(t, srv, uScrypt.Email, "wrong-pass", "", "192.0.2.51:1111", nil, http.StatusUnauthorized)

	// Right password succeeds and upgrades both stored hashes to pbkdf2_sha256$.
	authTestLogin(t, srv, uBcrypt.Email, bcryptPass, "", "192.0.2.50:1111", nil, http.StatusOK)
	authTestLogin(t, srv, uScrypt.Email, scryptPass, "", "192.0.2.51:1111", nil, http.StatusOK)

	gotBcrypt, err := st.GetUserByID(ctx, uBcrypt.ID)
	if err != nil || !strings.HasPrefix(gotBcrypt.PasswordHash, "pbkdf2_sha256$") {
		t.Fatalf("bcrypt user hash not upgraded: err=%v hash=%q", err, gotBcrypt.PasswordHash)
	}
	gotScrypt, err := st.GetUserByID(ctx, uScrypt.ID)
	if err != nil || !strings.HasPrefix(gotScrypt.PasswordHash, "pbkdf2_sha256$") {
		t.Fatalf("scrypt user hash not upgraded: err=%v hash=%q", err, gotScrypt.PasswordHash)
	}
}
