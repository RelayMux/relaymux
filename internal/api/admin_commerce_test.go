package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestCommerceAdminSettings(t *testing.T) {
	srv, st := openM1TestServer(t)
	pass := rand.Text() + "1z!"
	user, err := srv.AuthService().CreateUser(t.Context(), "commerce@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := srv.AuthService().Login(t.Context(), user.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/admin/settings"
	const input = `{"base_currency":"USD","margin_floor_bps":150,"sync_fx":false,"revision":0}`
	call := func(method, url, body string, cookie, csrf bool, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		if cookie {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		}
		if csrf {
			req.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		}
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d %s", method, url, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	call("GET", path, "", false, false, 401)
	call("POST", "/api/v1/admin/fx/sync", "", true, false, 403)
	call("PUT", path, input, true, false, 403)
	call("PUT", path, input+" {}", true, true, 400)
	call("PUT", path, strings.Replace(input, "USD", "foo", 1), true, true, 400)
	call("PUT", path, input, true, true, 200)
	call("PUT", path, input, true, true, 409)
	var out struct {
		Settings domain.CommerceSettings `json:"settings"`
		FX       string                  `json:"fx_status"`
	}
	if err = json.Unmarshal([]byte(call("GET", path, "", true, false, 200)), &out); err != nil || out.Settings.Revision != 1 || out.Settings.BaseCurrency != domain.USD || out.FX != "missing" {
		t.Fatal(out, err)
	}
	for range 2 {
		call("POST", "/api/v1/admin/users/"+user.ID+"/adjust", `{"delta_micro":123,"idempotency_key":"test-adjust"}`, true, true, 200)
	}
	call("GET", "/api/v1/admin/audit-logs?limit=201", "", true, false, 400)
	if result := call("GET", "/api/v1/admin/audit-logs", "", true, false, 200); !strings.Contains(result, "settings.update") {
		t.Fatal(result)
	}
	logs, err := st.ListAuditLogs(t.Context(), 50)
	if err != nil || len(logs) != 2 || logs[0].ActorID != user.ID {
		t.Fatal(logs, err)
	}
}
