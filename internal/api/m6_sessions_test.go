package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM6SessionSecurityListsOwnActiveSessionsForPortalAndAdmin(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	admin := m6SessionLogin(t, srv, st, "m6-admin-list@example.test", rand.Text()+"A1!", domain.RoleAdmin, "198.51.100.10:43111", "M6-Admin-Browser/1.0")
	customer := m6SessionLogin(t, srv, st, "m6-customer-list@example.test", rand.Text()+"U1!", domain.RoleUser, "198.51.100.20:43112", "M6-Portal-Browser/2.0")
	if admin.session.IPAddr != "198.51.100.10" || customer.session.IPAddr != "198.51.100.20" {
		t.Fatalf("login ip_addr not normalized from RemoteAddr: admin=%q customer=%q", admin.session.IPAddr, customer.session.IPAddr)
	}
	if admin.session.IPAddr == "203.0.113.250" || customer.session.IPAddr == "203.0.113.250" {
		t.Fatalf("login trusted forwarded header for ip_addr")
	}

	now := time.Now().UTC()
	adminSibHash, adminSibCSRF := "hash-admin-sib-"+rand.Text(), "csrf-admin-sib-"+rand.Text()
	adminExpHash, adminExpCSRF := "hash-admin-exp-"+rand.Text(), "csrf-admin-exp-"+rand.Text()
	custSibHash, custSibCSRF := "hash-cust-sib-"+rand.Text(), "csrf-cust-sib-"+rand.Text()
	custExpHash, custExpCSRF := "hash-cust-exp-"+rand.Text(), "csrf-cust-exp-"+rand.Text()

	adminSibling := m6SeedSession(t, st, admin.user.ID, "ses_m6_admin_sibling", "203.0.113.11", "Admin-Sibling-UA/1.0", now.Add(2*time.Hour), adminSibHash, adminSibCSRF)
	_ = m6SeedSession(t, st, admin.user.ID, "ses_m6_admin_expired", "203.0.113.12", "Admin-Expired-UA/1.0", now.Add(-time.Hour), adminExpHash, adminExpCSRF)
	custSibling := m6SeedSession(t, st, customer.user.ID, "ses_m6_cust_sibling", "203.0.113.21", "Customer-Sibling-UA/2.0", now.Add(3*time.Hour), custSibHash, custSibCSRF)
	_ = m6SeedSession(t, st, customer.user.ID, "ses_m6_cust_expired", "203.0.113.22", "Customer-Expired-UA/2.0", now.Add(-2*time.Hour), custExpHash, custExpCSRF)

	// Portal list: customer sees only own active sessions, never tokens/hashes/CSRF.
	rec := m6SessionCall(t, srv, http.MethodGet, "/api/v1/portal/sessions", "", customer.token, "", http.StatusOK)
	m6AssertNoStore(t, rec)
	views := m6DecodeSessionList(t, rec)
	if len(views) != 2 {
		t.Fatalf("portal list len=%d views=%+v, want 2", len(views), views)
	}
	cur := m6FindSessionView(views, customer.session.ID)
	if cur == nil || !cur.IsCurrent || cur.IPAddr != "198.51.100.20" || cur.UserAgent != "M6-Portal-Browser/2.0" || !cur.ExpiresAt.Equal(customer.session.ExpiresAt) {
		t.Fatalf("portal current view = %+v, session=%+v", cur, customer.session)
	}
	sib := m6FindSessionView(views, custSibling.ID)
	if sib == nil || sib.IsCurrent || sib.IPAddr != "203.0.113.21" || sib.UserAgent != "Customer-Sibling-UA/2.0" || !sib.ExpiresAt.Equal(custSibling.ExpiresAt) {
		t.Fatalf("portal sibling view = %+v, session=%+v", sib, custSibling)
	}
	if m6FindSessionView(views, adminSibling.ID) != nil || m6FindSessionView(views, "ses_m6_cust_expired") != nil {
		t.Fatalf("portal list leaked foreign or expired session: %+v", views)
	}
	m6AssertNoSessionSecrets(t, rec.Body.String(),
		"token_hash", "csrf_token", `"user_id"`,
		customer.token, customer.session.TokenHash, customer.csrf,
		custSibHash, custSibCSRF, custExpHash, custExpCSRF, adminSibHash, adminSibCSRF,
	)

	// Portal route also works for an admin caller, scoped to the admin's own sessions.
	rec = m6SessionCall(t, srv, http.MethodGet, "/api/v1/portal/sessions", "", admin.token, "", http.StatusOK)
	m6AssertNoStore(t, rec)
	views = m6DecodeSessionList(t, rec)
	if len(views) != 2 {
		t.Fatalf("admin portal list len=%d views=%+v, want 2", len(views), views)
	}
	cur = m6FindSessionView(views, admin.session.ID)
	if cur == nil || !cur.IsCurrent || cur.IPAddr != "198.51.100.10" || cur.UserAgent != "M6-Admin-Browser/1.0" {
		t.Fatalf("admin portal current view = %+v", cur)
	}
	if m6FindSessionView(views, adminSibling.ID) == nil || m6FindSessionView(views, custSibling.ID) != nil || m6FindSessionView(views, "ses_m6_admin_expired") != nil {
		t.Fatalf("admin portal list mismatch: %+v", views)
	}

	// Admin route: admin sees only own active sessions; no secret leakage.
	rec = m6SessionCall(t, srv, http.MethodGet, "/api/v1/admin/auth/sessions", "", admin.token, "", http.StatusOK)
	m6AssertNoStore(t, rec)
	views = m6DecodeSessionList(t, rec)
	if len(views) != 2 {
		t.Fatalf("admin list len=%d views=%+v, want 2", len(views), views)
	}
	cur = m6FindSessionView(views, admin.session.ID)
	if cur == nil || !cur.IsCurrent || cur.IPAddr != "198.51.100.10" || cur.UserAgent != "M6-Admin-Browser/1.0" || !cur.ExpiresAt.Equal(admin.session.ExpiresAt) {
		t.Fatalf("admin current view = %+v", cur)
	}
	sib = m6FindSessionView(views, adminSibling.ID)
	if sib == nil || sib.IsCurrent || sib.IPAddr != "203.0.113.11" || sib.UserAgent != "Admin-Sibling-UA/1.0" {
		t.Fatalf("admin sibling view = %+v", sib)
	}
	if m6FindSessionView(views, custSibling.ID) != nil || m6FindSessionView(views, "ses_m6_admin_expired") != nil {
		t.Fatalf("admin list leaked foreign or expired session: %+v", views)
	}
	m6AssertNoSessionSecrets(t, rec.Body.String(),
		"token_hash", "csrf_token", `"user_id"`,
		admin.token, admin.session.TokenHash, admin.csrf,
		adminSibHash, adminSibCSRF, adminExpHash, adminExpCSRF, custSibHash, custSibCSRF,
	)

	// Sanity: expired seed row is actually persisted but filtered from active lists.
	if _, err := st.GetSessionByTokenHash(ctx, custExpHash); err != nil {
		t.Fatalf("expired seed row missing: %v", err)
	}
}

func TestM6SessionGuardsCSRFCurrentAndOwnershipForPortalAndAdmin(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	admin := m6SessionLogin(t, srv, st, "m6-admin-guard@example.test", rand.Text()+"A1!", domain.RoleAdmin, "198.51.100.30:43113", "Admin-Guard-UA")
	customer := m6SessionLogin(t, srv, st, "m6-customer-guard@example.test", rand.Text()+"U1!", domain.RoleUser, "198.51.100.40:43114", "Customer-Guard-UA")

	now := time.Now().UTC()
	adminSibHash, adminSibCSRF := "hash-admin-guard-"+rand.Text(), "csrf-admin-guard-"+rand.Text()
	custSibHash, custSibCSRF := "hash-cust-guard-"+rand.Text(), "csrf-cust-guard-"+rand.Text()
	adminSibling := m6SeedSession(t, st, admin.user.ID, "ses_m6_admin_guard_sib", "203.0.113.31", "Admin-Sibling", now.Add(2*time.Hour), adminSibHash, adminSibCSRF)
	custSibling := m6SeedSession(t, st, customer.user.ID, "ses_m6_cust_guard_sib", "203.0.113.41", "Customer-Sibling", now.Add(2*time.Hour), custSibHash, custSibCSRF)

	// Guards: unauthenticated gets 401; non-admin on admin route gets 403.
	m6SessionCall(t, srv, http.MethodGet, "/api/v1/portal/sessions", "", "", "", http.StatusUnauthorized)
	m6SessionCall(t, srv, http.MethodGet, "/api/v1/admin/auth/sessions", "", "", "", http.StatusUnauthorized)
	m6SessionCall(t, srv, http.MethodGet, "/api/v1/admin/auth/sessions", "", customer.token, "", http.StatusForbidden)
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/"+adminSibling.ID, "", customer.token, customer.csrf, http.StatusForbidden)

	// CSRF: mutations without a matching CSRF header are rejected with 403 and no deletion.
	rec := m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/"+custSibling.ID, "", customer.token, "", http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "csrf_invalid") {
		t.Fatalf("missing CSRF response = %s", rec.Body.String())
	}
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/"+custSibling.ID, "", customer.token, "wrong-csrf", http.StatusForbidden)
	m6SessionCall(t, srv, http.MethodPost, "/api/v1/portal/sessions/revoke-others", "", customer.token, "", http.StatusForbidden)
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/"+adminSibling.ID, "", admin.token, "", http.StatusForbidden)
	m6SessionCall(t, srv, http.MethodPost, "/api/v1/admin/auth/sessions/revoke-others", "", admin.token, "wrong-csrf", http.StatusForbidden)
	if _, err := st.GetSessionByTokenHash(ctx, custSibHash); err != nil {
		t.Fatalf("portal sibling changed despite CSRF rejection: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); err != nil {
		t.Fatalf("admin sibling changed despite CSRF rejection: %v", err)
	}

	// Deleting the current session returns 400 (both roles) and keeps it active.
	rec = m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/"+customer.session.ID, "", customer.token, customer.csrf, http.StatusBadRequest)
	m6AssertNoStore(t, rec)
	if !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("current delete response = %s", rec.Body.String())
	}
	rec = m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/"+admin.session.ID, "", admin.token, admin.csrf, http.StatusBadRequest)
	m6AssertNoStore(t, rec)
	if _, err := st.GetSessionByTokenHash(ctx, customer.session.TokenHash); err != nil {
		t.Fatalf("current customer session deleted on 400: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, admin.session.TokenHash); err != nil {
		t.Fatalf("current admin session deleted on 400: %v", err)
	}

	// Foreign session ids return 404 from both surfaces and never delete.
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/"+adminSibling.ID, "", customer.token, customer.csrf, http.StatusNotFound)
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/ses_m6_missing_foreign", "", customer.token, customer.csrf, http.StatusNotFound)
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/"+custSibling.ID, "", admin.token, admin.csrf, http.StatusNotFound)
	m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/ses_m6_missing_foreign", "", admin.token, admin.csrf, http.StatusNotFound)
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); err != nil {
		t.Fatalf("admin sibling deleted by foreign caller: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, custSibHash); err != nil {
		t.Fatalf("customer sibling deleted by foreign caller: %v", err)
	}

	// Single owner-scoped delete via portal removes only the customer's sibling.
	rec = m6SessionCall(t, srv, http.MethodDelete, "/api/v1/portal/sessions/"+custSibling.ID, "", customer.token, customer.csrf, http.StatusOK)
	m6AssertNoStore(t, rec)
	var okResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &okResp); err != nil || okResp["ok"] != true {
		t.Fatalf("delete response = %s err=%v, want {ok:true}", rec.Body.String(), err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, custSibHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("customer sibling lookup err=%v, want ErrNotFound", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, customer.session.TokenHash); err != nil {
		t.Fatalf("customer current session affected by sibling delete: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); err != nil {
		t.Fatalf("admin sibling affected by customer delete: %v", err)
	}

	// Single owner-scoped delete via admin route mirrors the behavior.
	rec = m6SessionCall(t, srv, http.MethodDelete, "/api/v1/admin/auth/sessions/"+adminSibling.ID, "", admin.token, admin.csrf, http.StatusOK)
	m6AssertNoStore(t, rec)
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("admin sibling lookup err=%v, want ErrNotFound", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, admin.session.TokenHash); err != nil {
		t.Fatalf("admin current session affected by sibling delete: %v", err)
	}
	adminList := m6DecodeSessionList(t, m6SessionCall(t, srv, http.MethodGet, "/api/v1/admin/auth/sessions", "", admin.token, "", http.StatusOK))
	if len(adminList) != 1 || adminList[0].ID != admin.session.ID || !adminList[0].IsCurrent {
		t.Fatalf("admin list after owner delete = %+v", adminList)
	}
	custList := m6DecodeSessionList(t, m6SessionCall(t, srv, http.MethodGet, "/api/v1/portal/sessions", "", customer.token, "", http.StatusOK))
	if len(custList) != 1 || custList[0].ID != customer.session.ID || !custList[0].IsCurrent {
		t.Fatalf("customer list after owner delete = %+v", custList)
	}
}

func TestM6SessionRevokeOthersOwnerScopedForPortalAndAdmin(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()

	admin := m6SessionLogin(t, srv, st, "m6-admin-revoke@example.test", rand.Text()+"A1!", domain.RoleAdmin, "198.51.100.50:43115", "Admin-Revoke-UA")
	customer := m6SessionLogin(t, srv, st, "m6-customer-revoke@example.test", rand.Text()+"U1!", domain.RoleUser, "198.51.100.60:43116", "Customer-Revoke-UA")

	now := time.Now().UTC()
	custSib1Hash, custSib1CSRF := "hash-cust-rev1-"+rand.Text(), "csrf-cust-rev1-"+rand.Text()
	custSib2Hash, custSib2CSRF := "hash-cust-rev2-"+rand.Text(), "csrf-cust-rev2-"+rand.Text()
	adminSibHash, adminSibCSRF := "hash-admin-rev-"+rand.Text(), "csrf-admin-rev-"+rand.Text()
	_ = m6SeedSession(t, st, customer.user.ID, "ses_m6_cust_rev1", "203.0.113.51", "Customer-Revoke-1", now.Add(2*time.Hour), custSib1Hash, custSib1CSRF)
	_ = m6SeedSession(t, st, customer.user.ID, "ses_m6_cust_rev2", "203.0.113.52", "Customer-Revoke-2", now.Add(3*time.Hour), custSib2Hash, custSib2CSRF)
	adminSibling := m6SeedSession(t, st, admin.user.ID, "ses_m6_admin_rev", "203.0.113.61", "Admin-Revoke-Sibling", now.Add(4*time.Hour), adminSibHash, adminSibCSRF)

	// Portal revoke-others: removes both customer siblings, preserves current and admin sessions.
	rec := m6SessionCall(t, srv, http.MethodPost, "/api/v1/portal/sessions/revoke-others", "", customer.token, customer.csrf, http.StatusOK)
	m6AssertNoStore(t, rec)
	var rawResp map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rawResp); err != nil {
		t.Fatalf("decode revoke-others response: %v body=%s", err, rec.Body.String())
	}
	if len(rawResp) != 1 || rawResp["revoked"] == nil {
		t.Fatalf("revoke-others body=%s, want exactly {revoked:number}", rec.Body.String())
	}
	var revokedResp struct {
		Revoked int64 `json:"revoked"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &revokedResp); err != nil || revokedResp.Revoked != 2 {
		t.Fatalf("revoke-others revoked=%d err=%v, want 2", revokedResp.Revoked, err)
	}
	for _, hash := range []string{custSib1Hash, custSib2Hash} {
		if _, err := st.GetSessionByTokenHash(ctx, hash); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("sibling %q lookup err=%v, want ErrNotFound", hash, err)
		}
	}
	if _, err := st.GetSessionByTokenHash(ctx, customer.session.TokenHash); err != nil {
		t.Fatalf("customer current session revoked by revoke-others: %v", err)
	}
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); err != nil {
		t.Fatalf("admin sibling revoked by customer revoke-others: %v", err)
	}
	custList := m6DecodeSessionList(t, m6SessionCall(t, srv, http.MethodGet, "/api/v1/portal/sessions", "", customer.token, "", http.StatusOK))
	if len(custList) != 1 || custList[0].ID != customer.session.ID || !custList[0].IsCurrent {
		t.Fatalf("customer list after revoke-others = %+v", custList)
	}
	m6SessionCall(t, srv, http.MethodGet, "/api/v1/auth/me", "", customer.token, "", http.StatusOK)

	// Admin revoke-others: removes only the admin's sibling and keeps customer intact.
	rec = m6SessionCall(t, srv, http.MethodPost, "/api/v1/admin/auth/sessions/revoke-others", "", admin.token, admin.csrf, http.StatusOK)
	m6AssertNoStore(t, rec)
	revokedResp = struct {
		Revoked int64 `json:"revoked"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &revokedResp); err != nil || revokedResp.Revoked != 1 {
		t.Fatalf("admin revoke-others revoked=%d err=%v body=%s, want 1", revokedResp.Revoked, err, rec.Body.String())
	}
	if _, err := st.GetSessionByTokenHash(ctx, adminSibHash); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("admin sibling lookup err=%v, want ErrNotFound", err)
	}
	if adminSibling.ID == admin.session.ID {
		t.Fatalf("seed collision with current admin session")
	}
	adminList := m6DecodeSessionList(t, m6SessionCall(t, srv, http.MethodGet, "/api/v1/admin/auth/sessions", "", admin.token, "", http.StatusOK))
	if len(adminList) != 1 || adminList[0].ID != admin.session.ID || !adminList[0].IsCurrent {
		t.Fatalf("admin list after revoke-others = %+v", adminList)
	}
	if _, err := st.GetSessionByTokenHash(ctx, customer.session.TokenHash); err != nil {
		t.Fatalf("customer current session revoked by admin revoke-others: %v", err)
	}
	m6SessionCall(t, srv, http.MethodGet, "/api/v1/auth/me", "", customer.token, "", http.StatusOK)
}

func TestM6SessionFromContextValidated(t *testing.T) {
	if got := sessionFromContext(context.Background()); got.ID != "" || got.UserID != "" || got.TokenHash != "" || got.CSRFToken != "" {
		t.Fatalf("empty context session = %+v, want zero", got)
	}
	want := domain.Session{ID: "ses_ctx", UserID: "usr_ctx", TokenHash: "hash_ctx", CSRFToken: "csrf_ctx"}
	ctx := context.WithValue(context.Background(), ctxKeySession, want)
	got := sessionFromContext(ctx)
	if got.ID != want.ID || got.UserID != want.UserID || got.TokenHash != want.TokenHash || got.CSRFToken != want.CSRFToken {
		t.Fatalf("sessionFromContext = %+v, want %+v", got, want)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/portal/sessions", nil)
	req = req.WithContext(context.WithValue(req.Context(), ctxKeyUser, domain.User{ID: want.UserID}))
	req = req.WithContext(context.WithValue(req.Context(), ctxKeySession, want))
	if u, sess, ok := sessionContext(req); !ok || u.ID != want.UserID || sess.ID != want.ID {
		t.Fatalf("sessionContext validation failed: u=%+v sess=%+v ok=%v", u, sess, ok)
	}
	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/portal/sessions", nil)
	badReq = badReq.WithContext(context.WithValue(badReq.Context(), ctxKeyUser, domain.User{ID: want.UserID}))
	badReq = badReq.WithContext(context.WithValue(badReq.Context(), ctxKeySession, domain.Session{ID: want.ID, UserID: "usr_other", TokenHash: "hash"}))
	if _, _, ok := sessionContext(badReq); ok {
		t.Fatalf("sessionContext accepted mismatched user/session")
	}
}
