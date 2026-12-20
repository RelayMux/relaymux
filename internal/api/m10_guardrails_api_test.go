package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/guardrails"
)

func TestM10GuardrailsAdminRulesAndStats(t *testing.T) {
	srv, st, c := m5NewAdminCaller(t)
	const base = "/api/v1/admin/guardrails"
	raw := c.do("POST", base+"/rules", `{"name":"regular expression","kind":"regex","pattern":"^sample$","scope":"both","action":"enforce"}`, http.StatusBadRequest)
	if !strings.Contains(raw, `"code":"invalid_request"`) || !strings.Contains(raw, "deprecated") {
		t.Fatalf("incorrect rejection: %s", raw)
	}
	if _, err := st.SQLDB().ExecContext(t.Context(), `INSERT INTO guardrail_rules
		(id,name,kind,pattern,category,scope,action,enabled,created_at,updated_at)
		VALUES ('old','legacy','regex','historical','policy','both','enforce',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	var batch struct {
		Count int                    `json:"created_count"`
		Data  []domain.GuardrailRule `json:"data"`
	}
	const input = `{"keywords":"  MixedCase  \n\nmixedcase\r\nsecond","scope":"both","action":"enforce"}`
	if err := json.Unmarshal([]byte(c.do("POST", base+"/rules/batch", input, http.StatusCreated)), &batch); err != nil || batch.Count != 2 || len(batch.Data) != 2 {
		t.Fatalf("batch: %+v %v", batch, err)
	}
	if reply := c.do("POST", base+"/rules/batch", input, http.StatusCreated); !strings.Contains(reply, `"created_count":0`) {
		t.Fatalf("batch import did not deduplicate stored keywords: %s", reply)
	}
	if list := c.do("GET", base+"/rules", "", http.StatusOK); !strings.Contains(list, `"kind":"regex"`) {
		t.Fatal("historical rule missing from admin list")
	}
	c.do("PUT", base+"/rules/old", `{"enabled":true}`, http.StatusBadRequest)
	c.do("PUT", base+"/rules/old", `{"enabled":false,"pattern":"changed"}`, http.StatusBadRequest)
	c.do("PUT", base+"/rules/old", `{"enabled":false,"kind":"keyword"}`, http.StatusBadRequest)
	var legacy domain.GuardrailRule
	if err := json.Unmarshal([]byte(c.do("PUT", base+"/rules/old", `{"enabled":false}`, http.StatusOK)), &legacy); err != nil ||
		legacy.Enabled || legacy.Kind != "regex" || legacy.Pattern != "historical" {
		t.Fatalf("legacy disable: %+v %v", legacy, err)
	}
	c.do("DELETE", base+"/rules/old", "", http.StatusOK)
	var stats guardrails.Stats
	if err := json.Unmarshal([]byte(c.do("GET", base+"/stats", "", http.StatusOK)), &stats); err != nil ||
		!stats.RulesReady || stats.KeywordCount != 2 {
		t.Fatalf("unexpected stats: %+v %v", stats, err)
	}
	if v := c.do("POST", base+"/test", `{"stage":"pre","text":"mixedcase"}`, http.StatusOK); !strings.Contains(v, `"verdict":"blocked"`) {
		t.Fatalf("snapshot did not reflect import: %s", v)
	}
	c.do("DELETE", base+"/rules/"+batch.Data[0].ID, "", http.StatusOK)
	if v := c.do("POST", base+"/test", `{"stage":"pre","text":"mixedcase"}`, http.StatusOK); !strings.Contains(v, `"verdict":"allowed"`) {
		t.Fatalf("deleted keyword remained in memory: %s", v)
	}
	unauthorized := httptest.NewRecorder()
	srv.ServeHTTP(unauthorized, httptest.NewRequest("GET", base+"/stats", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("guardrail stats leaked without authorization: HTTP %d", unauthorized.Code)
	}
}

func TestM10GuardrailsLegacySettingsAndCacheInvalidation(t *testing.T) {
	_, st, c := m5NewAdminCaller(t)
	const settings = "/api/v1/admin/settings"
	_, err := st.SQLDB().ExecContext(t.Context(), `INSERT INTO settings (key,value_json,revision,updated_by,updated_at)
		VALUES ('guardrails','{"mode":"shadow","failure_policy":"fail_open"}',1,'fixture',CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	getSettings := func() domain.GuardrailsSettings {
		t.Helper()
		var response m5SettingsSnapshot
		if err := json.Unmarshal([]byte(c.do("GET", settings, "", http.StatusOK)), &response); err != nil {
			t.Fatal(err)
		}
		return response.Guardrails
	}
	if cfg := getSettings(); cfg.ExternalProvider != domain.GuardrailsOpenAIModeration ||
		cfg.ExternalStage != domain.GuardrailsPreOnly || cfg.CacheTTLSec != 300 || !cfg.CheckLatestUserOnly || cfg.BlockControversial {
		t.Fatalf("legacy settings missing safe defaults: %+v", cfg)
	}
	c.do("PUT", settings, `{"guardrails":{"cache_ttl_sec":0,"check_latest_user_only":false,"block_controversial":true}}`, http.StatusOK)
	c.do("PUT", settings, `{"guardrails":{"mode":"enforce"}}`, http.StatusOK)
	if cfg := getSettings(); cfg.CacheTTLSec != 0 || cfg.CheckLatestUserOnly || !cfg.BlockControversial {
		t.Fatalf("partial update overwrote explicit zero/false: %+v", cfg)
	}
	for _, payload := range []string{`{"cache_ttl_sec":3601}`, `{"external_provider":"unknown"}`, `{"external_stage":"post"}`} {
		c.do("PUT", settings, `{"guardrails":`+payload+`}`, http.StatusBadRequest)
	}

	var hits atomic.Int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"results":[{"flagged":false}]}`))
	}))
	defer up.Close()
	patch := map[string]any{"guardrails": map[string]any{"external_url": up.URL, "cache_ttl_sec": 300}}
	reply := c.do("PUT", settings, m5JSON(t, patch), http.StatusOK)
	if strings.Contains(reply, "external_api_key_enc") {
		t.Fatal("encrypted key leaked in API response")
	}
	testModeration := func() guardrails.ModerationTestResult {
		t.Helper()
		var v guardrails.ModerationTestResult
		if err := json.Unmarshal([]byte(c.do("POST", "/api/v1/admin/guardrails/test", `{"stage":"pre","text":"local fixture"}`, http.StatusOK)), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if first, second := testModeration(), testModeration(); first.CacheHit || !second.CacheHit || hits.Load() != 1 {
		t.Fatalf("cache not hit: %+v %+v, upstream calls %d", first, second, hits.Load())
	}
	c.do("PUT", settings, `{"guardrails":{"failure_policy":"fail_closed"}}`, http.StatusOK)
	if next := testModeration(); next.CacheHit || hits.Load() != 2 {
		t.Fatalf("settings update did not clear cache: %+v, upstream calls %d", next, hits.Load())
	}
	patch = map[string]any{"guardrails": map[string]any{"external_api_key": "fixture-key", "external_url": up.URL + "/new-path"}}
	if reply := c.do("PUT", settings, m5JSON(t, patch), http.StatusOK); strings.Contains(reply, "fixture-key") {
		t.Fatal("moderator key leaked")
	}
	if !getSettings().HasExternalAPIKey {
		t.Fatal("key was not stored")
	}
	c.do("PUT", settings, `{"guardrails":{"external_url":"https://other-origin.example.test/classify"}}`, http.StatusOK)
	if getSettings().HasExternalAPIKey {
		t.Fatal("old credential was retained for a different moderator origin")
	}
}
