package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/guardrails"
)

func TestM102GuardrailsAdminPool(t *testing.T) {
	_, _, c := m5NewAdminCaller(t)
	const (
		settings = "/api/v1/admin/settings"
		stats    = "/api/v1/admin/guardrails/stats"
		test     = "/api/v1/admin/guardrails/test"
		key      = "moderation-api-fixture"
	)
	var primaryCalls, backupCalls atomic.Int32
	var primaryReady atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/primary" {
			primaryCalls.Add(1)
			if !primaryReady.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(r.Header.Get("Authorization") + r.Host))
				return
			}
			if r.Header.Get("Authorization") != "Bearer "+key+"-new" {
				t.Error("updated endpoint did not use the replacement key")
				w.WriteHeader(http.StatusForbidden)
				return
			}
		} else {
			backupCalls.Add(1)
		}
		_, _ = w.Write([]byte(`{"flagged":false}`))
	}))
	defer up.Close()
	endpoints := []map[string]any{
		{"id": "primary", "name": "Primary", "url": up.URL + "/primary", "provider": "openai_moderation", "api_key": key, "enabled": true, "priority": 0},
		{"id": "backup", "name": "Backup", "url": up.URL + "/backup", "provider": "custom_classifier", "enabled": true},
	}
	readStats := func() []guardrails.EndpointStats {
		t.Helper()
		raw := c.do("GET", stats, "", http.StatusOK)
		if strings.Contains(raw, key) || strings.Contains(raw, up.URL) || strings.Contains(raw, "api_key") {
			t.Fatal("stats leaked endpoint credentials or URL")
		}
		var response guardrails.Stats
		if err := json.Unmarshal([]byte(raw), &response); err != nil || response.Endpoints == nil {
			t.Fatalf("missing endpoint stats array: %v", err)
		}
		return response.Endpoints
	}
	if len(readStats()) != 0 {
		t.Fatal("fresh installation returned endpoints")
	}
	save := func() {
		t.Helper()
		body := m5JSON(t, map[string]any{"guardrails": map[string]any{"external_endpoints": endpoints, "cache_ttl_sec": 300}})
		for _, raw := range []string{c.do("PUT", settings, body, http.StatusOK), c.do("GET", settings, "", http.StatusOK)} {
			if strings.Contains(raw, key) || strings.Contains(raw, `"api_key"`) || strings.Contains(raw, "api_key_enc") {
				t.Fatal("settings echoed endpoint secret")
			}
			var snap m5SettingsSnapshot
			if err := json.Unmarshal([]byte(raw), &snap); err != nil || len(snap.Guardrails.ExternalEndpoints) != len(endpoints) {
				t.Fatalf("settings pool payload: %v", err)
			}
			if len(endpoints) == 2 && (!snap.Guardrails.ExternalEndpoints[0].HasAPIKey || snap.Guardrails.ExternalEndpoints[0].Priority != 0 || snap.Guardrails.ExternalEndpoints[1].Priority != 10) {
				t.Fatal("settings did not preserve explicit zero priority or apply defaults")
			}
		}
	}
	save()
	moderate := func(id string, wantStatus int) guardrails.ModerationTestResult {
		t.Helper()
		raw := c.do("POST", test, m5JSON(t, map[string]string{"stage": "pre", "text": "fixture", "endpoint_id": id}), wantStatus)
		if strings.Contains(raw, key) || strings.Contains(raw, up.URL) {
			t.Fatal("moderation endpoint test leaked secrets or URL")
		}
		var result guardrails.ModerationTestResult
		if err := json.Unmarshal([]byte(raw), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if v := moderate("", http.StatusOK); v.EndpointID != "backup" || v.EndpointName != "Backup" || v.CacheHit {
		t.Fatalf("pool selection = %+v", v)
	}
	if v := moderate("backup", http.StatusOK); v.EndpointID != "backup" || v.CacheHit || backupCalls.Load() != 2 {
		t.Fatalf("targeted test = %+v", v)
	}
	moderate("unknown", http.StatusBadRequest)
	if state := readStats()[0]; state.Status != "circuit_open" || state.LastError != "external moderation returned HTTP 401" || primaryCalls.Load() != 1 {
		t.Fatalf("failed primary = %+v", state)
	}
	c.do("PUT", settings, `{"guardrails":{"rule_categories":["  Review  ","Review"]}}`, http.StatusOK)
	if state := readStats()[0]; state.Status != "circuit_open" {
		t.Fatal("unmodified endpoint lost its health state")
	}
	primaryReady.Store(true)
	endpoints[0]["api_key"] = key + "-new"
	save()
	if state := readStats()[0]; state.Status != "healthy" || state.ConsecutiveFailures != 0 {
		t.Fatalf("changed endpoint key did not reset circuit: %+v", state)
	}
	if v := moderate("", http.StatusOK); v.EndpointID != "primary" || v.CacheHit || primaryCalls.Load() != 2 {
		t.Fatalf("settings did not restore primary or clear cache: %+v", v)
	}
	endpoints = endpoints[1:]
	save()
	if remaining := readStats(); len(remaining) != 1 || remaining[0].ID != "backup" {
		t.Fatalf("removed endpoint still in stats: %+v", remaining)
	}
	moderate("primary", http.StatusBadRequest)
	for _, fields := range []string{`"unknown_field":true`, `"weight":0`, `"priority":-1`, `"timeout_ms":0`, `"timeout_ms":15001`, `"egress_mode":"proxy_required"`, `"name":"control\u0001"`, `"url":"https://user@example.test/"`, `"url":"https://example.test/#"`, `"provider":"openai_chat_guard"`} {
		c.do("PUT", settings, `{"guardrails":{"external_endpoints":[{"name":"Fixture","url":"https://example.test","provider":"openai_moderation",`+fields+`}]}}`, http.StatusBadRequest)
	}
	var many []map[string]any
	for range 17 {
		many = append(many, endpoints[0])
	}
	c.do("PUT", settings, m5JSON(t, map[string]any{"guardrails": map[string]any{"external_endpoints": many}}), http.StatusBadRequest)
	c.do("PUT", settings, m5JSON(t, map[string]any{"guardrails": map[string]any{"external_endpoints": many[:2]}}), http.StatusBadRequest)
}

func TestM102PublicAnnouncementUpdatedAt(t *testing.T) {
	srv, st, c := m5NewAdminCaller(t)
	const path = "/api/v1/admin/announcements"
	var created domain.Announcement
	if err := json.Unmarshal([]byte(c.do("POST", path, `{"title":"First","body":"Body","level":"info"}`, http.StatusCreated)), &created); err != nil {
		t.Fatal(err)
	}
	initial := created.CreatedAt.Add(-time.Hour)
	stamp := initial.Format(time.RFC3339Nano)
	if _, err := st.SQLDB().ExecContext(t.Context(), `UPDATE announcements SET created_at = ?, updated_at = ? WHERE id = ?`, stamp, stamp, created.ID); err != nil {
		t.Fatal(err)
	}
	var updated domain.Announcement
	if err := json.Unmarshal([]byte(c.do("PUT", path+"/"+created.ID, `{"title":"Edited","body":"Body","level":"info"}`, http.StatusOK)), &updated); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/public/announcements", nil))
	var public struct {
		Data []publicAnnouncementView `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &public); err != nil || w.Code != http.StatusOK || len(public.Data) != 1 {
		t.Fatalf("public announcements status=%d, decode=%v", w.Code, err)
	}
	a := public.Data[0]
	if a.ID != created.ID || a.Title != "Edited" || !a.CreatedAt.Equal(initial) || !a.UpdatedAt.Equal(updated.UpdatedAt) || !a.UpdatedAt.After(initial) {
		t.Fatalf("public announcement did not expose edited version: %+v", a)
	}
}
