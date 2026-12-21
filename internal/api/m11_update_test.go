package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
)

func TestM11UpdateRequiresAdminCSRFAndTOTP(t *testing.T) {
	s, st := openM11TestServer(t)
	u, err := s.AuthService().CreateUser(t.Context(), "update-admin@example.test", "Test Fixture Admin Password", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := s.AuthService().Login(t.Context(), u.Email, "Test Fixture Admin Password", "", "")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserTOTP(t.Context(), domain.Actor{UserID: u.ID}, u.ID, secret, true, "fixture.enable"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"/apply", "/rollback"} {
		path := "/api/v1/admin/ops/update" + suffix
		rec := updateAPIRequest(s, "POST", path, `{}`, "", "")
		if rec.Code != 401 {
			t.Fatalf("%s anonymous = %d", suffix, rec.Code)
		}
		rec = updateAPIRequest(s, "POST", path, `{}`, token, "")
		if rec.Code != 403 {
			t.Fatalf("%s no CSRF = %d", suffix, rec.Code)
		}
		for _, code := range []string{"", "bad-code"} {
			body := map[string]string{"totp_code": code}
			if suffix == "/apply" {
				body["target_version"] = "2.0.0"
			}
			b, _ := json.Marshal(body)
			rec = updateAPIRequest(s, "POST", path, string(b), token, session.CSRFToken)
			want := "totp_required"
			if code != "" {
				want = "invalid_totp"
			}
			if rec.Code != 401 || !strings.Contains(rec.Body.String(), want) {
				t.Fatalf("%s invalid TOTP = %d %s", suffix, rec.Code, rec.Body)
			}
		}
	}
	for _, action := range []string{"ops.upgrade.started", "ops.upgrade.rollback"} {
		_, total, err := st.ListAuditLogsFiltered(t.Context(), domain.AuditLogFilter{Action: action, Limit: 10})
		if err != nil || total != 0 {
			t.Fatalf("unauthorized action audited as started: %d %v", total, err)
		}
	}
}

func TestM11ManualUpdateWithTOTPAndAudit(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
	}))
	t.Cleanup(fixture.Close)
	transport := fixture.Client().Transport.(*http.Transport)
	s, st := openM11TestServer(t, WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}, TLSConfig: transport.TLSClientConfig}),
		WithUpdateConfig(ops.UpdateConfig{Version: "1.0.0", APIBase: fixture.URL, UpdaterEndpoint: "http://127.0.0.1:1", UpdaterSecret: strings.Repeat("a", 32)}))
	u, err := s.AuthService().CreateUser(t.Context(), "manual-update@example.test", "Test Fixture Admin Password", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, sess, err := s.AuthService().Login(t.Context(), u.Email, "Test Fixture Admin Password", "", "")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserTOTP(t.Context(), domain.Actor{UserID: u.ID}, u.ID, secret, true, "fixture.enable"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1770000000, 0)
	s.AuthService().SetClockForTest(func() time.Time { return now })
	// The login session was created using the real current time.
	defer s.AuthService().SetClockForTest(time.Now)
	code, err := auth.GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/admin/ops/update"
	body := `{"target_version":"2.0.0","totp_code":"` + code + `","skip_backup":true}`
	rec := updateAPIRequest(s, "POST", path+"/apply", body, token, sess.CSRFToken)
	if rec.Code != 202 {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body)
	}
	_, total, err := st.ListAuditLogsFiltered(t.Context(), domain.AuditLogFilter{Action: "ops.upgrade.started", Limit: 10})
	if err != nil || total != 1 {
		t.Fatalf("missing audit: %d %v", total, err)
	}
	rec = updateAPIRequest(s, "GET", path+"/status", "", token, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deploy_mode":"docker_manual"`) ||
		!strings.Contains(rec.Body.String(), "docker compose pull relaymux") {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	rec = updateAPIRequest(s, "POST", path+"/rollback", `{"totp_code":"`+code+`"}`, token, sess.CSRFToken)
	if rec.Code != 401 {
		t.Fatalf("TOTP reuse = %d %s", rec.Code, rec.Body)
	}
}

func updateAPIRequest(s *Server, method, path, body, token, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
