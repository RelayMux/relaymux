package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestP1ModelLimitsQueueProactiveShapingAndRetryE2E(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	if err := srv.AuthService().BootstrapAdmin(ctx, "p1admin@relaymux.test", "AdminPass123!"); err != nil {
		t.Fatal(err)
	}
	tier, err := st.GetDefaultAccessTier(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tier.MaxConcurrency = 2
	tier.RPMLimit = 60
	if _, err := st.UpdateAccessTier(ctx, tier); err != nil {
		t.Fatal(err)
	}

	user, err := srv.AuthService().CreateUser(ctx, "p1user@relaymux.test", "UserPass123!", domain.RoleUser, 500_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "p1-unrestricted", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	callChat := func(modelID string, stream bool) *httptest.ResponseRecorder {
		body := `{"model":"` + modelID + `","messages":[{"role":"user","content":"hi"}]`
		if stream {
			body += `,"stream":true`
		}
		body += `}`
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+rawKey)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// 1. Burst smoothing via Provider bounded wait queue (10 concurrent hits on max_concurrency=4, max_queue_wait_ms=3000 -> 10/10 200 OK).
	var slowInFlight, slowMaxInFlight atomic.Int32
	slowUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := slowInFlight.Add(1)
		for {
			prev := slowMaxInFlight.Load()
			if cur <= prev || slowMaxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
		slowInFlight.Add(-1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"qwen-flash","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	}))
	defer slowUpstream.Close()

	slowProv, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "p1-burst-prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        slowUpstream.URL,
		APIKey:         "sk-burst",
		MaxConcurrency: 4,
		MaxQueueWaitMs: 3000,
		MaxQueueDepth:  10,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                "qwen-flash",
		DisplayName:       "Qwen Flash",
		Modality:          domain.ModalityLLM,
		InputMicroPer1M:   100_000,
		OutputMicroPer1M:  200_000,
		TrafficPolicyJSON: `{"user_max_concurrency":10,"user_rpm_limit":180}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "qwen-flash", ProviderID: slowProv.ID, UpstreamModel: "qwen-flash", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	var okBurst atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := callChat("qwen-flash", false); rec.Code == http.StatusOK {
				okBurst.Add(1)
			} else {
				t.Errorf("burst request failed: %d %s", rec.Code, rec.Body.String())
			}
		}()
	}
	wg.Wait()
	if okBurst.Load() != 10 {
		t.Fatalf("burst smoothed ok = %d, want 10", okBurst.Load())
	}
	if slowMaxInFlight.Load() > 4 {
		t.Fatalf("provider concurrency exceeded max_concurrency=4: peak=%d", slowMaxInFlight.Load())
	}

	// 2. Proactive upstream RPM shaping: primary rpm_limit=2 fails over to backup on 3rd call WITHOUT tripping primary circuit!
	var priCalls, bakCalls atomic.Int32
	priUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		priCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"p","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"primary"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":5,"total_tokens":10}}`)
	}))
	defer priUp.Close()
	bakUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bakCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"b","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"backup"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":5,"total_tokens":10}}`)
	}))
	defer bakUp.Close()

	priProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "p1-proactive-primary", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: priUp.URL, APIKey: "sk-1",
		MaxConcurrency: 5, RPMLimit: 2, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	bakProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "p1-proactive-backup", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: bakUp.URL, APIKey: "sk-2",
		MaxConcurrency: 5, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "proactive-model", DisplayName: "Proactive", Modality: domain.ModalityLLM, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "proactive-model", ProviderID: priProv.ID, UpstreamModel: "m", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "proactive-model", ProviderID: bakProv.ID, UpstreamModel: "m", Priority: 2, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if rec := callChat("proactive-model", false); rec.Code != http.StatusOK {
			t.Fatalf("proactive call %d = %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if priCalls.Load() != 2 || bakCalls.Load() != 1 {
		t.Fatalf("expected primary=2 backup=1, got primary=%d backup=%d", priCalls.Load(), bakCalls.Load())
	}
	savedPri, err := st.GetProvider(ctx, priProv.ID, false)
	if err != nil || savedPri.HealthStatus == "circuit_open" {
		t.Fatalf("proactive shaping must NOT trip circuit breaker: %+v %v", savedPri, err)
	}

	// 3. Pre-first-byte retry with monotonic attemptSeq (1st 502, 2nd 200 OK -> succeeds with 2 supplier_attempts rows!).
	var flakyCalls atomic.Int32
	flakyUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := flakyCalls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ok","object":"chat.completion","model":"flaky","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":4,"total_tokens":12}}`)
	}))
	defer flakyUp.Close()

	flakyProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "p1-flaky-prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: flakyUp.URL, APIKey: "sk-f",
		MaxConcurrency: 4, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                "flaky-model",
		DisplayName:       "Flaky",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"retry_times":1,"retry_backoff_ms":50}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "flaky-model", ProviderID: flakyProv.ID, UpstreamModel: "flaky", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	rec := callChat("flaky-model", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("retryable 502 failed: %d %s", rec.Code, rec.Body.String())
	}
	if flakyCalls.Load() != 2 {
		t.Fatalf("expected 2 upstream attempts on retry_times=1, got %d", flakyCalls.Load())
	}
	reqID := rec.Header().Get("X-RelayMux-Request-Id")
	var attemptCount int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM supplier_attempts WHERE request_id = ?`, reqID).Scan(&attemptCount); err != nil || attemptCount != 2 {
		t.Fatalf("expected 2 monotonic supplier_attempts rows for %s, got %d (%v)", reqID, attemptCount, err)
	}

	// 4. Streaming post-first-byte drop MUST NOT retry!
	var streamCalls atomic.Int32
	streamDropUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: {\"id\":\"s1\",\"object\":\"chat.completion.chunk\",\"model\":\"sdrop\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"}}]}\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		// Close abruptly without [DONE]
	}))
	defer streamDropUp.Close()
	streamProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "p1-stream-drop", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: streamDropUp.URL, APIKey: "sk-s",
		MaxConcurrency: 4, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                "stream-drop-model",
		DisplayName:       "StreamDrop",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"retry_times":2,"retry_backoff_ms":50}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "stream-drop-model", ProviderID: streamProv.ID, UpstreamModel: "sdrop", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	_ = callChat("stream-drop-model", true)
	if streamCalls.Load() != 1 {
		t.Fatalf("post-first-byte streaming drop was retried (%d calls, want 1)", streamCalls.Load())
	}

	// 4b. Queue timeout MUST NOT trigger cross-round retry_times!
	qTimeoutProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "p1-qtimeout-prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: priUp.URL, APIKey: "sk-qt",
		MaxConcurrency: 1, MaxQueueWaitMs: 40, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:                "qtimeout-model",
		DisplayName:       "QueueTimeout",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"retry_times":2,"retry_backoff_ms":1000}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "qtimeout-model", ProviderID: qTimeoutProv.ID, UpstreamModel: "qt", Priority: 1, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	heldPermit, _ := srv.router.AcquireProviderPermit(qTimeoutProv, 0)
	qtStart := time.Now()
	qtRec := callChat("qtimeout-model", false)
	heldPermit.Release()
	if qtRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("queue timeout expected 503, got %d %s", qtRec.Code, qtRec.Body.String())
	}
	// If retry_times=2 with 1000ms backoff had fired on queue timeout, elapsed would be >= 1600ms!
	if elapsed := time.Since(qtStart); elapsed > 400*time.Millisecond {
		t.Fatalf("queue timeout appears to have triggered retry backoff: elapsed=%v", elapsed)
	}

	// Verify zero leaked held balance across all P1 scenarios.
	finalUser, err := st.GetUserByID(ctx, user.ID)
	if err != nil || finalUser.HeldMicro != 0 {
		t.Fatalf("expected zero leaked held_micro after P1 scenarios, got %+v %v", finalUser, err)
	}

	// 5. Admin API partial-update preservation for traffic_policy_json & provider shaping columns.
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, "p1admin@relaymux.test", "AdminPass123!", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	adminCall := func(method, path string, body any, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d (want %d): %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}

	// Partial model update omitting traffic_policy_json preserves existing traffic policy.
	curModel, err := st.GetModel(ctx, "qwen-flash")
	if err != nil {
		t.Fatal(err)
	}
	adminCall(http.MethodPut, "/api/v1/admin/models/qwen-flash", map[string]any{
		"id":                  "qwen-flash",
		"display_name":        "Qwen Flash Updated",
		"modality":            "llm",
		"input_micro_per_1m":  100_000,
		"output_micro_per_1m": 200_000,
		"retail_revision":     curModel.RetailRevision,
	}, http.StatusOK)
	afterModel, err := st.GetModel(ctx, "qwen-flash")
	if err != nil || !strings.Contains(afterModel.TrafficPolicyJSON, `"user_max_concurrency":10`) {
		t.Fatalf("omitted traffic_policy_json was wiped on partial model PUT: %+v %v", afterModel, err)
	}

	// Invalid traffic policy returns 400.
	adminCall(http.MethodPut, "/api/v1/admin/models/qwen-flash", map[string]any{
		"id":                  "qwen-flash",
		"display_name":        "Qwen Flash Bad",
		"modality":            "llm",
		"input_micro_per_1m":  100_000,
		"output_micro_per_1m": 200_000,
		"retail_revision":     afterModel.RetailRevision,
		"traffic_policy_json": `{"retry_times":9}`,
	}, http.StatusBadRequest)

	// Partial provider update omitting rpm_limit/max_queue_* preserves saved values.
	adminCall(http.MethodPut, "/api/v1/admin/providers/"+slowProv.ID, map[string]any{
		"name":            "p1-burst-prov-renamed",
		"protocol_type":   "openai_chat",
		"base_url":        slowUpstream.URL,
		"max_concurrency": 4,
	}, http.StatusOK)
	afterProv, err := st.GetProvider(ctx, slowProv.ID, false)
	if err != nil || afterProv.MaxQueueWaitMs != 3000 || afterProv.MaxQueueDepth != 10 {
		t.Fatalf("omitted provider shaping fields were wiped on partial PUT: %+v %v", afterProv, err)
	}
}
