package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func openM6APITestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-m6-api",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, fstest.MapFS{}, "0.6.0-m6-test", nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func m6APICall(t *testing.T, srv *Server, method, path, body, token, csrf string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func m6APIUser(t *testing.T, srv *Server, email string, role domain.UserRole) (domain.User, string, string) {
	t.Helper()
	pass := rand.Text() + "aA1!"
	u, err := srv.AuthService().CreateUser(t.Context(), email, pass, role, 0)
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	_, token, sess, err := srv.AuthService().Login(t.Context(), u.Email, pass, "127.0.0.1", "m6-test")
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return u, token, sess.CSRFToken
}

func m6APIKey(t *testing.T, srv *Server, userID, name string) (domain.APIKey, string) {
	t.Helper()
	rec, secret, err := srv.AuthService().CreateAPIKey(t.Context(), userID, name, []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create api key: %v", err)
	}
	return rec, secret
}

func m6APIDataUsageStatus(t *testing.T, srv *Server, rawKey string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	req.Header.Set("Authorization", "Bearer "+rawKey)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec.Code
}

func m6APIJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(raw)
}
