package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type m6SessionActor struct {
	user    domain.User
	token   string
	csrf    string
	session domain.Session
}

func m6SessionCall(t *testing.T, srv *Server, method, path, body, token, csrf string, want int) *httptest.ResponseRecorder {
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

func m6SessionLogin(t *testing.T, srv *Server, st *store.Store, email, password string, role domain.UserRole, remoteAddr, ua string) m6SessionActor {
	t.Helper()
	ctx := t.Context()
	user, err := srv.AuthService().CreateUser(ctx, email, password, role, 0)
	if err != nil {
		t.Fatalf("create user %s: %v", email, err)
	}
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	req.RemoteAddr = remoteAddr
	req.Header.Set("User-Agent", ua)
	req.Header.Set("X-Forwarded-For", "203.0.113.250")
	req.Header.Set("X-Real-IP", "203.0.113.251")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s status=%d body=%s", email, rec.Code, rec.Body.String())
	}
	var payload struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	var rawToken string
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			rawToken = c.Value
			break
		}
	}
	if rawToken == "" || payload.CSRFToken == "" || payload.User.ID != user.ID {
		t.Fatalf("incomplete login response cookie=%q csrf=%q user=%q", rawToken, payload.CSRFToken, payload.User.ID)
	}
	sess, err := st.GetSessionByTokenHash(ctx, auth.HashSecret(rawToken))
	if err != nil {
		t.Fatalf("load login session: %v", err)
	}
	if sess.CSRFToken != payload.CSRFToken {
		t.Fatalf("login csrf=%q session csrf=%q", payload.CSRFToken, sess.CSRFToken)
	}
	return m6SessionActor{user: user, token: rawToken, csrf: payload.CSRFToken, session: sess}
}

func m6SeedSession(t *testing.T, st *store.Store, userID, id, ip, ua string, expiresAt time.Time, tokenHash, csrf string) domain.Session {
	t.Helper()
	sess, err := st.CreateSession(t.Context(), domain.Session{
		ID:        id,
		UserID:    userID,
		TokenHash: tokenHash,
		CSRFToken: csrf,
		ExpiresAt: expiresAt,
		IPAddr:    ip,
		UserAgent: ua,
	})
	if err != nil {
		t.Fatalf("seed session %s: %v", id, err)
	}
	return sess
}

func m6AssertNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q want no-store", got)
	}
}

func m6DecodeSessionList(t *testing.T, rec *httptest.ResponseRecorder) []domain.SessionView {
	t.Helper()
	body := rec.Body.Bytes()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		t.Fatalf("decode session list: %v body=%s", err, body)
	}
	dataRaw, ok := top["data"]
	if !ok || len(top) != 1 {
		t.Fatalf("session list top-level keys=%v, want only data body=%s", top, body)
	}
	var rawItems []map[string]any
	if err := json.Unmarshal(dataRaw, &rawItems); err != nil {
		t.Fatalf("decode session list data: %v body=%s", err, body)
	}
	wantKeys := []string{"id", "ip_addr", "user_agent", "created_at", "expires_at", "is_current"}
	for i, item := range rawItems {
		if len(item) != len(wantKeys) {
			t.Fatalf("session[%d] keys=%v want exactly %v", i, item, wantKeys)
		}
		for _, key := range wantKeys {
			if _, exists := item[key]; !exists {
				t.Fatalf("session[%d] missing key %q: %v", i, key, item)
			}
		}
	}
	var typed struct {
		Data []domain.SessionView `json:"data"`
	}
	if err := json.Unmarshal(body, &typed); err != nil {
		t.Fatalf("decode typed session list: %v", err)
	}
	return typed.Data
}

func m6FindSessionView(views []domain.SessionView, id string) *domain.SessionView {
	for i := range views {
		if views[i].ID == id {
			return &views[i]
		}
	}
	return nil
}

func m6AssertNoSessionSecrets(t *testing.T, body string, forbidden ...string) {
	t.Helper()
	for _, needle := range forbidden {
		if needle == "" {
			continue
		}
		if strings.Contains(body, needle) {
			t.Errorf("session response leaked %q: %s", needle, body)
		}
	}
}
