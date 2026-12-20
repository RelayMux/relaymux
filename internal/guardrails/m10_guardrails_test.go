package guardrails

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
	"modernc.org/sqlite"
)

func m10GuardrailStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func m10LoopbackPool() *egress.Pool {
	return egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
}

func TestM10StreamDeltasDoNotQueryRules(t *testing.T) {
	st := m10GuardrailStore(t)
	var selects atomic.Int64
	conn, err := st.SQLDB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, _, _, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthSelect {
				selects.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	ev := NewEvaluator(NewEngine(st, nil, nil), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode = domain.GuardrailsEnforce
	before := selects.Load()
	guard := ev.NewStreamGuard(t.Context(), cfg, EvalContext{})
	for range 100 {
		if err := guard("ordinary delta "); err != nil {
			t.Fatal(err)
		}
	}
	if got := selects.Load() - before; got != 0 {
		t.Fatalf("100 streaming deltas made %d SELECT statements", got)
	}
}

func TestM10StreamDeltasNeverAwaitModerator(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"results":[{"flagged":false}]}`))
	}))
	defer upstream.Close()
	defer close(release)
	ev := NewEvaluator(NewEngine(nil, m10LoopbackPool(), nil), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode = domain.GuardrailsEnforce
	cfg.ExternalURL = upstream.URL
	cfg.ExternalStage = domain.GuardrailsPostSync
	done := make(chan error, 1)
	go func() {
		guard := ev.NewStreamGuard(t.Context(), cfg, EvalContext{})
		for range 100 {
			if err := guard(strings.Repeat("a", 260)); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-started:
		t.Fatal("moderator was invoked synchronously during streaming")
	case <-time.After(time.Second):
		t.Fatal("stream delta guard stalled")
	}
}

func TestM10RegexCreationAndHistoricalExecution(t *testing.T) {
	st := m10GuardrailStore(t)
	ctx := t.Context()
	rule := domain.GuardrailRule{Name: "legacy", Kind: "regex", Pattern: "^historical$", Scope: "both", Action: "enforce", Enabled: true}
	t.Run("creation rejected", func(t *testing.T) {
		if _, err := st.CreateGuardrailRule(ctx, domain.Actor{}, rule); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("creating regex: got %v, want invalid config", err)
		}
	})
	t.Run("historical rule is inert", func(t *testing.T) {
		_, err := st.SQLDB().ExecContext(ctx, `INSERT INTO guardrail_rules
			(id,name,kind,pattern,category,scope,action,enabled,created_at,updated_at)
			VALUES ('legacy','legacy','regex','^historical$','policy','both','enforce',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
		if err != nil {
			t.Fatal(err)
		}
		e := NewEngine(st, nil, nil)
		v, err := e.CheckText(ctx, "post", domain.DefaultGuardrailsSettings(), "historical", false)
		if err != nil || !v.Allowed {
			t.Fatalf("legacy regex executed: %+v %v", v, err)
		}
	})
}

func TestM10ModerationIncludesVisionInput(t *testing.T) {
	bodies := make(chan json.RawMessage, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Input json.RawMessage }
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies <- body.Input
		_, _ = w.Write([]byte(`{"results":[{"flagged":false}]}`))
	}))
	defer upstream.Close()
	ev := NewEvaluator(NewEngine(nil, m10LoopbackPool(), nil), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode = domain.GuardrailsEnforce
	cfg.ExternalURL = upstream.URL
	req := protocol.CanonicalRequest{Messages: []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{
		{Type: "text", Text: "latest request"},
		{Type: "image", ImageURL: "https://images.example.test/sample.png"},
		{Type: "image", MediaType: "image/png", ImageBase64: "aW1hZ2U="},
	}}}}
	if err := ev.CheckPre(t.Context(), cfg, req); err != nil {
		t.Fatal(err)
	}
	select {
	case raw := <-bodies:
		var parts []struct {
			Type     string `json:"type"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		if err := json.Unmarshal(raw, &parts); err != nil || len(parts) != 3 ||
			parts[1].Type != "image_url" || parts[1].ImageURL.URL != "https://images.example.test/sample.png" ||
			parts[2].ImageURL.URL != "data:image/png;base64,aW1hZ2U=" {
			t.Fatalf("missing multimodal moderation input: %s", raw)
		}
	case <-time.After(time.Second):
		t.Fatal("expected a moderation request")
	}
}

func TestM10LatestUserAndRelatedArguments(t *testing.T) {
	req := protocol.CanonicalRequest{System: "system-context", Messages: []protocol.CanonicalMessage{
		{Role: "user", Parts: []protocol.CanonicalPart{{Text: "earlier-user"}}},
		{Role: "assistant", Parts: []protocol.CanonicalPart{{Arguments: "earlier-tool-arg"}}},
		{Role: "user", Parts: []protocol.CanonicalPart{{Text: "latest-user"}}},
		{Role: "assistant", Parts: []protocol.CanonicalPart{{Text: "assistant-narration", Arguments: "related-tool-arg"}}},
	}}
	want := "latest-user\nrelated-tool-arg\n"
	if got := requestInput(req, true).Text; got != want {
		t.Fatalf("latest context=%q want %q", got, want)
	}
	all := requestInput(req, false).Text
	for _, piece := range []string{"system-context", "earlier-user", "earlier-tool-arg", "latest-user", "assistant-narration", "related-tool-arg"} {
		if !strings.Contains(all, piece) {
			t.Fatalf("missing %q from full context", piece)
		}
	}
}

func TestM10ChatGuardAndCustomClassifierCache(t *testing.T) {
	var calls atomic.Int64
	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/chat":
			if !strings.Contains(string(body["messages"]), `"role":"assistant"`) {
				t.Errorf("post audit did not identify assistant output")
			}
			switch r.URL.Query().Get("verdict") {
			case "safe":
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Safety: Safe\nCategories: None"}}]}`))
			case "unsafe":
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"unsafe\nS10"}}]}`))
			default:
				_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Safety: Controversial\nCategories: Policy"}}]}`))
			}
		case "/classifier":
			if string(body["stage"]) != `"pre"` || string(body["text"]) != `"fixture"` ||
				string(body["images"]) != `["https://example.test/image.png"]` || string(body["model"]) != `"fixture-model"` {
				t.Errorf("unexpected classifier payload: %v", body)
			}
			_, _ = w.Write([]byte(`{"score":0.8,"threshold":0.7,"category":"policy","reason":"sample classifier"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	e := NewEngine(nil, m10LoopbackPool(), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.ExternalProvider = domain.GuardrailsOpenAIChatGuard
	cfg.ExternalModel = "fixture-model"
	cfg.ExternalURL = srv.URL + "/chat"
	check := func(cfg domain.GuardrailsSettings, stage string, images []string, verdict string, cacheHit bool) {
		t.Helper()
		got, err := e.TestModeration(t.Context(), cfg, stage, "fixture", images)
		if err != nil || got.Verdict != verdict || got.CacheHit != cacheHit || got.Source != cfg.ExternalProvider {
			t.Fatalf("test moderation: %+v %v", got, err)
		}
	}
	check(cfg, "post", nil, "allowed", false)
	check(cfg, "post", nil, "allowed", true)
	cfg.BlockControversial = true
	check(cfg, "post", nil, "blocked", false)
	cfg.ExternalURL = srv.URL + "/chat?verdict=safe"
	check(cfg, "post", nil, "allowed", false)
	cfg.ExternalURL = srv.URL + "/chat?verdict=unsafe"
	check(cfg, "post", nil, "blocked", false)
	cfg.ExternalURL = srv.URL + "/classifier"
	cfg.ExternalProvider = domain.GuardrailsCustomClassifier
	images := []string{"https://example.test/image.png"}
	check(cfg, "pre", images, "blocked", false)
	check(cfg, "pre", images, "blocked", true)
	if calls.Load() != 5 {
		t.Fatalf("backend calls=%d want 5", calls.Load())
	}
	e.InvalidateCache()
	fail.Store(true)
	for range 2 {
		if got, err := e.TestModeration(t.Context(), cfg, "pre", "fixture", images); err == nil || got.CacheHit {
			t.Fatalf("error incorrectly cached: %+v %v", got, err)
		}
	}
	fail.Store(false)
	check(cfg, "pre", images, "blocked", false)
	if calls.Load() != 8 {
		t.Fatalf("backend calls=%d want 8", calls.Load())
	}
	cfg.CacheTTLSec = 0
	check(cfg, "pre", images, "blocked", false)
	check(cfg, "pre", images, "blocked", false)
}

func TestM10CacheBoundAndExpiration(t *testing.T) {
	var cache verdictCache
	entry := func(i int) cacheEntry {
		key := verdictKey(domain.DefaultGuardrailsSettings(), "pre", moderationInput{Text: string(rune(i + 1))})
		return cacheEntry{key: key, verdict: Verdict{Allowed: true}, expires: time.Now().Add(time.Minute)}
	}
	for i := range verdictCacheLimit {
		cache.put(entry(i), 0)
	}
	if _, ok := cache.get(entry(0).key); !ok {
		t.Fatal("initial cache miss")
	}
	cache.put(entry(verdictCacheLimit), 0)
	if _, ok := cache.get(entry(0).key); !ok {
		t.Fatal("recently touched entry was evicted")
	}
	if _, ok := cache.get(entry(1).key); ok || cache.recent.Len() != verdictCacheLimit {
		t.Fatal("cache did not evict the least recently used entry")
	}
	expired := entry(0)
	expired.expires = time.Now().Add(-time.Second)
	cache.put(expired, 0)
	if _, ok := cache.get(expired.key); ok {
		t.Fatal("expired entry was served")
	}
}

func TestM10PostStagesAndBoundedAudit(t *testing.T) {
	started := make(chan struct{}, auditWorkers)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/async" {
			started <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		_, _ = w.Write([]byte(`{"flagged":true,"category":"policy"}`))
	}))
	defer srv.Close()
	defer close(release)
	e := NewEngine(nil, m10LoopbackPool(), nil)
	defer e.Close()
	ev := NewEvaluator(e, nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode, cfg.FailurePolicy, cfg.ExternalURL = domain.GuardrailsEnforce, domain.GuardrailsFailClosed, srv.URL+"/sync"
	resp := protocol.CanonicalResponse{Parts: []protocol.CanonicalPart{{Text: "fixture"}}}
	if err := ev.CheckPost(t.Context(), cfg, resp); err != nil {
		t.Fatalf("pre-only ran external post moderation: %v", err)
	}
	cfg.ExternalStage = domain.GuardrailsPostSync
	if err := ev.CheckPost(t.Context(), cfg, resp); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("synchronous non-stream output should block, got %v", err)
	}
	cfg.ExternalURL, cfg.ExternalTimeoutMs, cfg.CacheTTLSec = srv.URL+"/async", 8000, 0
	guard := ev.NewStreamGuard(t.Context(), cfg, EvalContext{})
	if err := guard("fixture"); err != nil {
		t.Fatal(err)
	}
	if e.Stats().AuditQueued != 0 {
		t.Fatal("stream audit enqueued before completion")
	}
	for range auditWorkers {
		ev.AuditStreamOutput(cfg, EvalContext{}, "fixture", "")
	}
	for range auditWorkers {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("async audit worker did not start")
		}
	}
	cfg.ExternalStage = domain.GuardrailsPostAsync
	for range auditQueueLimit + 1 {
		if err := ev.CheckPost(t.Context(), cfg, resp); err != nil {
			t.Fatal(err)
		}
	}
	stats := e.Stats()
	if stats.AuditQueued != auditWorkers+auditQueueLimit || stats.AuditQueueDepth != auditQueueLimit || stats.AuditDropped != 1 {
		t.Fatalf("unexpected bounded audit stats: %+v", stats)
	}
	e.InvalidateCache()
	e.Close()
	if stats := e.Stats(); stats.AuditQueueDepth != 0 || stats.AuditDropped != auditWorkers+auditQueueLimit+1 {
		t.Fatalf("shutdown did not account for pending audits: %+v", stats)
	}
}

func BenchmarkM10StreamKeywordDelta(b *testing.B) {
	e := NewEngine(nil, nil, nil)
	rules := make([]domain.GuardrailRule, 500)
	for i := range rules {
		rules[i] = domain.GuardrailRule{Kind: "keyword", Pattern: "keyword-" + string(rune(0x4e00+i)), Scope: "both", Action: "enforce", Enabled: true}
	}
	e.index.Store(compileKeywords(rules))
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode = domain.GuardrailsEnforce
	guard := NewEvaluator(e, nil).NewStreamGuard(context.Background(), cfg, EvalContext{})
	delta := strings.Repeat("Ordinary text 关键词. ", 12)
	b.ReportAllocs()
	for b.Loop() {
		if err := guard(delta); err != nil {
			b.Fatal(err)
		}
	}
}
