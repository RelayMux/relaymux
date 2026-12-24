package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM17CustomerUsageRouteMask(t *testing.T) {
	srv, st := openM1TestServer(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	defer up.Close()
	key := seedSingleRouteCustomer(t, srv, st, up.URL, "public-m17", "commandcode-private-route")
	p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"public-m17","messages":[{"role":"user","content":"hello"}],"prompt_cache_key":"private-hint"}`, 200)
	r := httptest.NewRequest("GET", "/v1/usage", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	var body struct {
		Records []map[string]any `json:"records"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Records) != 1 {
		t.Fatal("usage failed", w.Code)
	}
	row := body.Records[0]
	if row["provider_id"] != "" || row["route_id"] != "" || row["upstream_model"] != "public-m17" || strings.Contains(w.Body.String(), "session_source") || strings.Contains(w.Body.String(), "commandcode") {
		t.Error("customer usage exposes internal routing")
	}
}

func TestM17RealFailoverAndAdmin(t *testing.T) {
	srv, st := openM1TestServer(t)
	cookies, csrf := loginAdminHelper(t, srv)
	_, key := p0aUser(t, srv)
	if _, err := st.UpsertModel(t.Context(), domain.Model{ID: "m17", Enabled: true, StickyEnabled: true, InputMicroPer1M: 1000, OutputMicroPer1M: 1000}); err != nil {
		t.Fatal(err)
	}
	ids := make(chan string, 2)
	var providers []domain.Provider
	for i, proto := range []domain.ProtocolType{domain.ProtocolOpenAIChat, domain.ProtocolAnthropic} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("CommandCode-Session-Id")
			if r.Method == "GET" {
				if id != "" || r.URL.Path != "/provider/v1/models" {
					t.Error("probe polluted")
				}
				io.WriteString(w, "{}")
				return
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if id == "" || id == "private-hint" {
				t.Error("header isolation failed")
			}
			ids <- id
			if i == 0 {
				if r.URL.Path != "/provider/v1/chat/completions" || body["prompt_cache_key"] != id || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("first candidate header/body mismatch")
				}
				w.WriteHeader(503)
				return
			}
			meta, _ := body["metadata"].(map[string]any)
			if r.URL.Path != "/provider/v1/messages" || meta["user_id"] != id || body["prompt_cache_key"] != nil || r.Header.Get("x-api-key") != "fixture" {
				t.Error("second candidate header/body mismatch")
			}
			io.WriteString(w, `{"id":"msg","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":3,"cache_read_input_tokens":6,"cache_creation_input_tokens":1,"output_tokens":1}}`)
		}))
		defer up.Close()
		preset, _ := catalog.LookupOutboundPreset("commandcode")
		preset.Profile.SessionBodyIsolation = "rewrite"
		p := p0aProvider(t, st, domain.Provider{Name: string(proto), BaseURL: up.URL + "/provider/v1", APIKey: "fixture", ProtocolType: proto, OutboundProfile: preset.Profile}, "m17", "private-route", 10+i)
		providers = append(providers, p)
		if result, err := srv.catalog.ProbeProvider(t.Context(), p.ID); err != nil || !result.OK {
			t.Fatal("probe", err)
		}
	}
	w := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"m17","prompt_cache_key":"private-hint","messages":[{"role":"user","content":"private-text"}]}`, 200)
	reqID := w.Header().Get("X-RelayMux-Request-Id")
	rec, _, err := st.GetUsageByRequestID(t.Context(), reqID)
	if err != nil || rec.ProviderID != providers[1].ID || rec.SessionSource != "explicit" || len(ids) != 2 {
		t.Fatal("wrong final provider or session source", err)
	}
	for _, p := range providers {
		id := <-ids
		if id != fmt.Sprintf("%x", sha256.Sum256([]byte(p.ID+":"+rec.APIKeyID+":private-hint"))) {
			t.Error("unexpected upstream session")
		}
		var n int
		if err := st.SQLDB().QueryRow("SELECT COUNT(*) FROM usage_records WHERE session_source=? OR line_items_json LIKE ? OR line_items_json LIKE '%private-%'", id, "%"+id+"%").Scan(&n); err != nil || n != 0 {
			t.Fatal("stored sensitive data", err)
		}
	}
	admin := func(path string, want int) string {
		t.Helper()
		res := doAdminReq(t, srv, cookies, csrf, "GET", "/api/v1/admin/usage"+path, "")
		if res.Code != want {
			t.Fatalf("GET %s: status %d want %d", path, res.Code, want)
		}
		return res.Body.String()
	}
	list := admin("?session_source=explicit", 200)
	if !strings.Contains(list, `"session_source":"explicit"`) || !strings.Contains(list, `"cache_hit_bps":6000`) || !strings.Contains(list, `"total":1`) || !strings.Contains(list, `"by_session_source":[`) {
		t.Error("missing admin rollup", list)
	}
	if !strings.Contains(admin("/"+reqID, 200), `"session_source":"explicit"`) {
		t.Error("missing detail")
	}
	for _, q := range []string{"?session_source=fingerprint", "?session_source="} {
		if !strings.Contains(admin(q, 200), `"by_session_source":[]`) {
			t.Error("empty filter not applied")
		}
	}
	admin("?session_source=bad", 400)
}
