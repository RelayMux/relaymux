package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const authTestPeer = "192.0.2.10:1234"

func authTestUser(t *testing.T, s *Server, email, password string, role domain.UserRole) domain.User {
	t.Helper()
	u, err := s.auth.CreateUser(t.Context(), email, password, role, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func authTestLogin(t *testing.T, s *Server, email, password, code, peer string, headers map[string]string, want int) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{"email": email, "password": password, "totp_code": code})
	if err != nil {
		t.Fatal(err)
	}
	return m5PortalRequest(t, s, "POST", "/api/v1/auth/login", string(body), "", "", peer, headers, want)
}

func TestAuthSecurityLoginAccountLockAndEnumeration(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openM5PortalTestServer(t, WithLoginGuardConfigForTest(LoginGuardTestConfig{Now: func() time.Time { return now }}))
	u := authTestUser(t, s, "account@example.test", "fixture-password", domain.RoleUser)
	for i := 0; i < 5; i++ {
		want := 401
		if i == 4 {
			want = 429
		}
		real := authTestLogin(t, s, " ACCOUNT@example.test ", "wrong-fixture", "", authTestPeer, nil, want)
		absent := authTestLogin(t, s, "unknown@example.test", "wrong-fixture", "", authTestPeer, nil, want)
		if real.Body.String() != absent.Body.String() || real.Header().Get("Retry-After") != absent.Header().Get("Retry-After") {
			t.Fatal("known and unknown accounts returned different responses")
		}
		if want == 401 && !strings.Contains(real.Body.String(), `"invalid_credentials"`) {
			t.Fatal("unexpected credential error")
		}
	}
	blocked := authTestLogin(t, s, u.Email, "fixture-password", "", "192.0.2.20:2345", nil, 429)
	if blocked.Header().Get("Retry-After") != "30" {
		t.Fatal("account lock did not return a 30-second retry")
	}
	now = now.Add(30 * time.Second)
	authTestLogin(t, s, u.Email, "fixture-password", "", "192.0.2.20:2345", nil, 200)
	authTestLogin(t, s, u.Email, "wrong-fixture", "", "192.0.2.20:2345", nil, 401)
}

func TestAuthSecurityIPLimitAndAdminActions(t *testing.T) {
	s, _ := openM5PortalTestServer(t, WithAuthActionRateLimitForTest(1, time.Minute))
	u := authTestUser(t, s, "admin@example.test", "fixture-password", domain.RoleAdmin)
	token, csrf := m5PortalLogin(t, s, u.Email, "fixture-password")
	authTestLogin(t, s, u.Email, "wrong-fixture", "", authTestPeer, nil, 401)
	for _, route := range []struct{ method, path string }{
		{"PUT", "/api/v1/admin/auth/password"}, {"POST", "/api/v1/admin/auth/totp/setup"},
		{"POST", "/api/v1/admin/auth/totp/enable"}, {"POST", "/api/v1/admin/auth/totp/disable"},
	} {
		r := m5PortalRequest(t, s, route.method, route.path, `{}`, token, csrf, authTestPeer, nil, 429)
		if r.Header().Get("Retry-After") == "" {
			t.Fatal("admin authentication throttle lacks Retry-After")
		}
	}
	authTestLogin(t, s, u.Email, "fixture-password", "", authTestPeer, map[string]string{"X-Forwarded-For": "198.51.100.1", "X-Real-IP": "198.51.100.1"}, 429)
	authTestLogin(t, s, u.Email, "fixture-password", "", "192.0.2.20:2345", nil, 200)
}

func TestAuthSecurityLoginIPFailureWindow(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	s, _ := openM5PortalTestServer(t, WithLoginGuardConfigForTest(LoginGuardTestConfig{Now: func() time.Time { return now }}))
	for i := 0; i < 15; i++ {
		want := 401
		if i == 14 {
			want = 429
		}
		authTestLogin(t, s, fmt.Sprintf("missing-%d@example.test", i), "fixture-password", "", authTestPeer, nil, want)
	}
	blocked := authTestLogin(t, s, "new@example.test", "fixture-password", "", authTestPeer, nil, 429)
	if blocked.Header().Get("Retry-After") != "300" {
		t.Fatal("failed logins across accounts did not exhaust the IP budget")
	}
	now = now.Add(5 * time.Minute)
	authTestLogin(t, s, "new@example.test", "fixture-password", "", authTestPeer, nil, 401)
}

func TestAuthSecurityTOTPReplayAndAudit(t *testing.T) {
	s, st := openM5PortalTestServer(t)
	var logs bytes.Buffer
	s.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	now := time.Unix(1_800_000_000, 0)
	s.auth.SetClockForTest(func() time.Time { return now })
	const password = "fixture-totp-password"
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	u := authTestUser(t, s, "totp@example.test", password, domain.RoleAdmin)
	token, csrf := m5PortalLogin(t, s, u.Email, password)
	actor := domain.Actor{UserID: u.ID}
	if err := st.SetUserTOTP(t.Context(), actor, u.ID, secret, false, "auth.totp.setup"); err != nil {
		t.Fatal(err)
	}
	code, err := auth.GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, header := range []string{"", "incorrect-fixture"} {
		m5PortalRequest(t, s, "POST", "/api/v1/admin/auth/totp/enable", `{"code":"`+code+`"}`, token, header, authTestPeer, nil, 403)
	}
	m5PortalRequest(t, s, "POST", "/api/v1/admin/auth/totp/enable", `{"code":"`+code+`"}`, token, csrf, authTestPeer, nil, 200)
	for range 5 {
		r := authTestLogin(t, s, u.Email, password, "", authTestPeer, nil, 401)
		if !strings.Contains(r.Body.String(), `"totp_required"`) {
			t.Fatal("missing TOTP did not return challenge")
		}
	}
	authTestLogin(t, s, u.Email, password, code, authTestPeer, nil, 401)
	now = now.Add(30 * time.Second)
	current, err := auth.GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	result := authTestLogin(t, s, u.Email, password, current, authTestPeer, nil, 200)
	for i := 0; i < 5; i++ {
		want := 401
		if i == 4 {
			want = 429
		}
		authTestLogin(t, s, u.Email, password, current, authTestPeer, nil, want)
	}
	for _, surface := range []string{"admin", "portal"} {
		m5PortalRequest(t, s, "POST", "/api/v1/"+surface+"/auth/totp/disable", `{"code":"`+current+`"}`, token, csrf, authTestPeer, nil, 401)
	}
	audits, err := st.ListAuditLogs(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]*domain.AuditEntry{}
	for i := range audits {
		seen[audits[i].Action] = &audits[i]
	}
	for _, action := range []string{"auth.login.failed", "auth.login.locked", "auth.login.succeeded", "auth.totp.failed"} {
		entry := seen[action]
		if entry == nil || entry.IP != "192.0.2.10" || !strings.Contains(logs.String(), `"msg":"`+action+`"`) {
			t.Fatalf("security event %s missing from audit or structured log", action)
		}
	}
	if seen["auth.login.failed"].ActorID != "anonymous" || seen["auth.login.succeeded"].ActorID != u.ID {
		t.Fatal("audit used incorrect actors")
	}
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	auditJSON, err := json.Marshal(audits)
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{password, code, current, secret, token, csrf, login.CSRF, result.Result().Cookies()[0].Value} {
		if sensitive == "" || strings.Contains(logs.String(), sensitive) || bytes.Contains(auditJSON, []byte(sensitive)) {
			t.Fatal("authentication material leaked or test fixture was empty")
		}
	}
}

func TestAuthSecurityTrustedProxyAndKeyAllowlist(t *testing.T) {
	trusted, err := auth.ParseTrustedProxyCIDRs("127.0.0.1,10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	s, st := openM5PortalTestServer(t, WithTrustedProxyCIDRs(trusted), WithAuthActionRateLimitForTest(1, time.Minute), WithRegisterRateLimitForTest(1, time.Minute))
	u := authTestUser(t, s, "proxy@example.test", "fixture-password", domain.RoleAdmin)
	const peer = "127.0.0.1:1234"
	chain := map[string]string{"X-Forwarded-For": "192.0.2.200, 203.0.113.7, 10.0.0.9", "X-Real-IP": "192.0.2.201"}
	login := authTestLogin(t, s, u.Email, "fixture-password", "", peer, chain, 200)
	var signedIn struct {
		CSRF string `json:"csrf_token"`
	}
	if err := json.Unmarshal(login.Body.Bytes(), &signedIn); err != nil {
		t.Fatal(err)
	}
	token := login.Result().Cookies()[0].Value
	sessions, err := st.ListActiveUserSessions(t.Context(), u.ID, time.Now())
	if err != nil || len(sessions) != 1 || sessions[0].IPAddr != "203.0.113.7" {
		t.Fatalf("session did not record resolved client IP: %v", err)
	}
	authTestLogin(t, s, u.Email, "fixture-password", "", peer, map[string]string{"X-Forwarded-For": "198.51.100.2, 203.0.113.7, 10.0.0.9"}, 429)
	authTestLogin(t, s, u.Email, "fixture-password", "", peer, map[string]string{"X-Forwarded-For": "203.0.113.8, 10.0.0.9"}, 200)
	adminCreate := fmt.Sprintf(`{"user_id":%q,"name":"restricted","allowed_ips":["203.0.113.127/25"]}`, u.ID)
	created := m5PortalRequest(t, s, "POST", "/api/v1/admin/keys", adminCreate, token, signedIn.CSRF, peer, chain, 201)
	var payload struct {
		Key    domain.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &payload); err != nil || len(payload.Key.AllowedIPs) != 1 || payload.Key.AllowedIPs[0] != "203.0.113.0/25" {
		t.Fatalf("key allowlist did not round-trip: %v", err)
	}
	adminPath := "/api/v1/admin/keys/" + payload.Key.ID
	m5PortalRequest(t, s, "PUT", adminPath, `{"name":"renamed","allowed_ips":["203.0.113.7"]}`, token, signedIn.CSRF, peer, chain, 200)
	audits, total, err := st.ListAuditLogsFiltered(t.Context(), domain.AuditLogFilter{Action: "api_key.update", Limit: 20})
	if err != nil || total != 1 || len(audits) != 1 || audits[0].IP != "203.0.113.7" {
		t.Fatalf("key update did not audit the client IP: %v", err)
	}
	m5PortalRequest(t, s, "PUT", "/api/v1/admin/settings", `{"revision":0,"base_currency":"CNY","margin_floor_bps":0,"sync_fx":false,"console_config":{"registration_enabled":true}}`, token, signedIn.CSRF, peer, chain, 200)
	var calls atomic.Int32
	seedAuthIPTestModel(t, st, &calls)
	for _, tc := range []struct{ path, keyHeader, keyPrefix, reason, body string }{
		{"/v1/chat/completions", "Authorization", "Bearer ", "ip_not_allowed", `{"model":"fixture","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", "X-API-Key", "", "ip_not_allowed", `{"model":"fixture","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1beta/models/fixture:generateContent", "X-Goog-Api-Key", "", "IP_NOT_ALLOWED", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		before := calls.Load()
		headers := map[string]string{tc.keyHeader: tc.keyPrefix + payload.Secret, "X-Forwarded-For": "203.0.113.7"}
		r := m5PortalRequest(t, s, http.MethodPost, tc.path, `{}`, "", "", authTestPeer, headers, 403)
		if !strings.Contains(r.Body.String(), tc.reason) || strings.Contains(r.Body.String(), "203.0.113.7") {
			t.Fatal("IP denial lacks a protocol-specific error or leaks the allowlist")
		}
		if calls.Load() != before {
			t.Fatal("denied request reached upstream")
		}
		headers["X-Forwarded-For"] = chain["X-Forwarded-For"]
		m5PortalRequest(t, s, http.MethodPost, tc.path, tc.body, "", "", peer, headers, 200)
		if calls.Load() != before+1 {
			t.Fatal("permitted request did not reach upstream")
		}
	}
	registered := m5PortalRequest(t, s, "POST", "/api/v1/auth/register", `{"email":"new-proxy@example.test","password":"fixture-password"}`, "", "", peer, chain, 201)
	var signup struct {
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(registered.Body.Bytes(), &signup); err != nil {
		t.Fatal(err)
	}
	sessions, err = st.ListActiveUserSessions(t.Context(), signup.User.ID, time.Now())
	if err != nil || len(sessions) != 1 || sessions[0].IPAddr != "203.0.113.7" {
		t.Fatalf("registration session did not record resolved client IP: %v", err)
	}
	m5PortalRequest(t, s, "POST", "/api/v1/auth/register", `{}`, "", "", peer, chain, 429)
	m5PortalRequest(t, s, "POST", "/api/v1/auth/register", `{"email":"other-proxy@example.test","password":"fixture-password"}`, "", "", peer,
		map[string]string{"X-Forwarded-For": "203.0.113.8"}, 201)
}

func seedAuthIPTestModel(t *testing.T, st *store.Store, calls *atomic.Int32) {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	t.Cleanup(upstream.Close)
	ctx := t.Context()
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "fixture", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: upstream.URL, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{ID: "fixture", BillingMode: domain.BillingPerCall, FixedMicro: 2_000_000, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "fixture", UpstreamModel: "fixture", ProviderID: provider.ID, Enabled: true,
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`}); err != nil {
		t.Fatal(err)
	}
}
