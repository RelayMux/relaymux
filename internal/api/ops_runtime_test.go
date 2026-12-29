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
	"github.com/RelayMux/relaymux/internal/ratelimit"
)

type runtimeOpsPayload struct {
	GeneratedAt  string `json:"generated_at"`
	Status       string `json:"status"`
	MetaDegraded bool   `json:"meta_degraded"`
	Windows      struct {
		Last5m  runtimeOpsWindow `json:"last_5m"`
		Last60m runtimeOpsWindow `json:"last_60m"`
	} `json:"windows"`
	Series60m []runtimeOpsSeriesPoint `json:"series_60m"`
	RateLimit ratelimit.Snapshot      `json:"ratelimit"`
	Router    struct {
		OpenCircuitsCount    int    `json:"open_circuits_count"`
		CircuitTrips         uint64 `json:"circuit_trips"`
		ShapingRateSaturated uint64 `json:"shaping_rate_saturated"`
		ShapingSlotSaturated uint64 `json:"shaping_slot_saturated"`
		Queue                struct {
			Admitted  uint64 `json:"admitted"`
			TimedOut  uint64 `json:"timed_out"`
			QueueFull uint64 `json:"queue_full"`
			Canceled  uint64 `json:"canceled"`
		} `json:"queue"`
	} `json:"router"`
	Providers []runtimeOpsProviderRow `json:"providers"`
	DBPool    struct {
		Driver             string `json:"driver"`
		OpenConnections    int    `json:"open_connections"`
		InUse              int    `json:"in_use"`
		Idle               int    `json:"idle"`
		MaxOpenConns       int    `json:"max_open_conns"`
		MaxIdleConns       int    `json:"max_idle_conns"`
		ConnMaxLifetimeSec int    `json:"conn_max_lifetime_sec"`
	} `json:"db_pool"`
	EgressPool struct {
		ActiveProxyPools    int `json:"active_proxy_pools"`
		MaxPooledProxies    int `json:"max_pooled_proxies"`
		MaxIdleConns        int `json:"max_idle_conns"`
		MaxIdleConnsPerHost int `json:"max_idle_conns_per_host"`
		IdleConnTimeoutSec  int `json:"idle_conn_timeout_sec"`
	} `json:"egress_pool"`
	Process struct {
		UptimeSec      int64  `json:"uptime_sec"`
		Goroutines     int    `json:"goroutines"`
		GOMAXPROCS     int    `json:"gomaxprocs"`
		HeapAllocBytes uint64 `json:"heap_alloc_bytes"`
	} `json:"process"`
}

func fetchRuntimeOps(t *testing.T, srv *Server, adminTok string) runtimeOpsPayload {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops/runtime", nil)
	if adminTok != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/ops/runtime status=%d body=%s", w.Code, w.Body.String())
	}
	var out runtimeOpsPayload
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode runtime ops: %v", err)
	}
	return out
}

func TestOpsRuntimeCollectionAndAttribution(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	admin, err := srv.AuthService().CreateUser(ctx, "ops-admin@relaymux.test", "AdminPass123!", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, _, err := srv.AuthService().Login(ctx, admin.Email, "AdminPass123!", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	user, err := srv.AuthService().CreateUser(ctx, "ops-user@relaymux.test", "UserPass123!", domain.RoleUser, 500_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, rawKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "ops-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Upstream 1: healthy SSE + non-stream responder with RPMLimit == 0 (unrestricted).
	var okCalls atomic.Int32
	okUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		okCalls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			time.Sleep(15 * time.Millisecond)
			_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"ops-llm\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"}}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"ops-llm\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15}}\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"ops-llm","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`)
	}))
	defer okUp.Close()

	// Upstream 2: fails first with 500, then succeeds on retry.
	var flakyCalls atomic.Int32
	flakyUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if flakyCalls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":"boom"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"c2","object":"chat.completion","model":"ops-retry","choices":[{"index":0,"message":{"role":"assistant","content":"recovered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4,"total_tokens":14}}`)
	}))
	defer flakyUp.Close()

	// Upstream 3: returns upstream 429 immediately so failover switches to okUp.
	up429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":"rate limited upstream"}`)
	}))
	defer up429.Close()

	unrestrictedProv, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "Unrestricted-RPM-Prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        okUp.URL,
		APIKey:         "sk-ok",
		MaxConcurrency: 10,
		RPMLimit:       0, // Explicitly unlimited!
		TPMLimit:       0,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	shapingProv, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "Proactive-Shaping-Prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        okUp.URL,
		APIKey:         "sk-shape",
		MaxConcurrency: 10,
		RPMLimit:       1, // Hits proactive shaping on 2nd request!
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	flakyProv, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "Flaky-5xx-Prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        flakyUp.URL,
		APIKey:         "sk-flaky",
		MaxConcurrency: 10,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	rate429Prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "Upstream-429-Prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        up429.URL,
		APIKey:         "sk-429",
		MaxConcurrency: 10,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	callChat := func(modelID string, stream bool) *httptest.ResponseRecorder {
		body := `{"model":"` + modelID + `","messages":[{"role":"user","content":"hello"}]`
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

	// Model A: gateway RPM limit = 1 + unrestricted provider (RPMLimit=0) -> test unrestricted 1m RPM + gateway 429 zero usage write!
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "ops-llm", DisplayName: "Ops LLM", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		TrafficPolicyJSON: `{"user_rpm_limit":2,"user_max_concurrency":1,"user_queue_wait_ms":0}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "ops-llm", ProviderID: unrestrictedProv.ID, UpstreamModel: "ops-llm", Priority: 10, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1st call (streaming -> records TTFT sample), 2nd call (non-stream), 3rd call -> Gateway 429 RPM!
	if rec := callChat("ops-llm", true); rec.Code != http.StatusOK {
		t.Fatalf("ops-llm stream #1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callChat("ops-llm", false); rec.Code != http.StatusOK {
		t.Fatalf("ops-llm #2 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := callChat("ops-llm", false); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("ops-llm #3 expected 429, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Verify gateway 429 was NEVER written into usage_records (only 2 successful rows exist)!
	records, err := st.ListUsageRecords(ctx, user.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("gateway 429 must not write to usage_records: got %d records, want 2", len(records))
	}

	// Model B: proactive shaping failover (shapingProv RPMLimit=1 -> unrestrictedProv).
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "ops-shape", DisplayName: "Ops Shape", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []domain.ModelRoute{
		{ModelID: "ops-shape", ProviderID: shapingProv.ID, UpstreamModel: "m", Priority: 10, Weight: 100, Enabled: true},
		{ModelID: "ops-shape", ProviderID: unrestrictedProv.ID, UpstreamModel: "m", Priority: 20, Weight: 100, Enabled: true},
	} {
		if _, err := st.CreateRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if rec := callChat("ops-shape", false); rec.Code != http.StatusOK {
		t.Fatalf("ops-shape #1 status=%d", rec.Code)
	}
	if rec := callChat("ops-shape", false); rec.Code != http.StatusOK {
		t.Fatalf("ops-shape #2 status=%d", rec.Code)
	}

	// Model C: pre-first-byte retry on transient 500.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "ops-retry", DisplayName: "Ops Retry", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		TrafficPolicyJSON: `{"retry_times":1,"retry_backoff_ms":50}`, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "ops-retry", ProviderID: flakyProv.ID, UpstreamModel: "m", Priority: 10, Weight: 100, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if rec := callChat("ops-retry", false); rec.Code != http.StatusOK {
		t.Fatalf("ops-retry status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Model D: upstream 429 triggers circuit trip & failover to unrestrictedProv.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "ops-up429", DisplayName: "Ops Up429", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []domain.ModelRoute{
		{ModelID: "ops-up429", ProviderID: rate429Prov.ID, UpstreamModel: "m", Priority: 10, Weight: 100, Enabled: true},
		{ModelID: "ops-up429", ProviderID: unrestrictedProv.ID, UpstreamModel: "m", Priority: 20, Weight: 100, Enabled: true},
	} {
		if _, err := st.CreateRoute(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if rec := callChat("ops-up429", false); rec.Code != http.StatusOK {
		t.Fatalf("ops-up429 failover status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Fetch live in-memory runtime ops snapshot.
	snap := fetchRuntimeOps(t, srv, adminTok)
	if len(snap.Series60m) != 60 {
		t.Fatalf("expected 60 series buckets, got %d", len(snap.Series60m))
	}
	w5 := snap.Windows.Last5m
	if w5.Errors.Gateway429RPM < 1 || w5.Errors.Gateway429Total < 1 {
		t.Fatalf("expected gateway 429 RPM >= 1, got %+v", w5.Errors)
	}
	if w5.Errors.Upstream429 < 1 {
		t.Fatalf("expected upstream 429 >= 1, got %+v", w5.Errors)
	}
	if w5.Errors.Upstream5xx < 1 {
		t.Fatalf("expected upstream 5xx >= 1, got %+v", w5.Errors)
	}
	if w5.ProactiveShapingSwitches < 1 || snap.Router.ShapingRateSaturated < 1 {
		t.Fatalf("expected proactive shaping switch >= 1, got window=%d router=%d", w5.ProactiveShapingSwitches, snap.Router.ShapingRateSaturated)
	}
	if w5.PreFirstByteRetries < 1 {
		t.Fatalf("expected pre-first-byte retry >= 1, got %d", w5.PreFirstByteRetries)
	}
	if w5.TTFTSamples < 1 || w5.TTFTP50Ms == nil || w5.TTFTP95Ms == nil || w5.TTFTP99Ms == nil {
		t.Fatalf("expected TTFT histogram percentiles populated, got samples=%d p50=%v p95=%v p99=%v", w5.TTFTSamples, w5.TTFTP50Ms, w5.TTFTP95Ms, w5.TTFTP99Ms)
	}
	if snap.RateLimit.Denials.RPM.Model < 1 {
		t.Fatalf("expected ratelimit model RPM denial >= 1, got %+v", snap.RateLimit.Denials)
	}
	if snap.Router.OpenCircuitsCount < 1 || snap.Router.CircuitTrips < 1 {
		t.Fatalf("expected open circuit >= 1 from upstream 429, got open=%d trips=%d", snap.Router.OpenCircuitsCount, snap.Router.CircuitTrips)
	}

	// Verify unrestricted provider (RPMLimit==0) still reports accurate real 1m RPM (>= 4)!
	var foundUnrestricted, found429 *runtimeOpsProviderRow
	for i := range snap.Providers {
		switch snap.Providers[i].ProviderID {
		case unrestrictedProv.ID:
			foundUnrestricted = &snap.Providers[i]
		case rate429Prov.ID:
			found429 = &snap.Providers[i]
		}
	}
	if foundUnrestricted == nil || foundUnrestricted.RPMLimit != 0 || foundUnrestricted.RPM1m < 4 || foundUnrestricted.TPM1m <= 0 {
		t.Fatalf("unrestricted provider must still report real 1m RPM/TPM: %+v", foundUnrestricted)
	}
	if found429 == nil || !found429.CircuitOpen || found429.CircuitRemainingSec <= 0 || found429.Err4295m < 1 {
		t.Fatalf("upstream 429 provider circuit/error state mismatch: %+v", found429)
	}

	// Verify DBPool, EgressPool, and Process watermarks.
	if snap.DBPool.Driver != "sqlite" || snap.DBPool.MaxOpenConns != 1 {
		t.Fatalf("unexpected db_pool: %+v", snap.DBPool)
	}
	if snap.EgressPool.MaxPooledProxies != 256 || snap.EgressPool.MaxIdleConns != 256 || snap.EgressPool.MaxIdleConnsPerHost != 128 || snap.EgressPool.IdleConnTimeoutSec != 90 {
		t.Fatalf("unexpected egress_pool: %+v", snap.EgressPool)
	}
	if snap.Process.Goroutines <= 0 || snap.Process.HeapAllocBytes == 0 {
		t.Fatalf("unexpected process metrics: %+v", snap.Process)
	}
}

func TestOpsRuntimeQueueTimeoutDegradedFallbackAndRace(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	admin, err := srv.AuthService().CreateUser(ctx, "race-admin@relaymux.test", "AdminPass123!", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, _, err := srv.AuthService().Login(ctx, admin.Email, "AdminPass123!", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify ratelimit queue admitted + queue_timeout + queue_canceled counters.
	limits := domain.EffectiveUserLimits{TierSlug: "standard", MaxConcurrency: 1, RPMLimit: 100}
	key := domain.APIKey{ID: "k_q"}
	policy := domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 1, UserQueueWaitMs: 60}
	firstLease, err := srv.ratelimit.AcquireWithPolicy(ctx, ratelimit.AcquireRequest{
		UserID: "u_q", Limits: limits, Key: key, ModelID: "m_q", ModelPolicy: policy,
	})
	if err != nil {
		t.Fatalf("first lease failed: %v", err)
	}
	if snap := srv.ratelimit.Snapshot(); snap.ActiveInFlight != 1 {
		t.Fatalf("expected active_in_flight=1, got %d", snap.ActiveInFlight)
	}
	// Second call times out in user queue -> Reason == "queue_timeout".
	_, qErr := srv.ratelimit.AcquireWithPolicy(ctx, ratelimit.AcquireRequest{
		UserID: "u_q", Limits: limits, Key: key, ModelID: "m_q", ModelPolicy: policy,
	})
	if qErr == nil {
		t.Fatal("expected queue timeout error")
	}
	srv.runtimeOps.RecordGateway429(qErr)

	// Third call waits briefly and gets admitted when firstLease releases.
	var wg sync.WaitGroup
	wg.Add(1)
	var admittedErr error
	go func() {
		defer wg.Done()
		l, err := srv.ratelimit.AcquireWithPolicy(ctx, ratelimit.AcquireRequest{
			UserID: "u_q", Limits: limits, Key: key, ModelID: "m_q",
			ModelPolicy: domain.ResolvedModelTrafficLimits{UserMaxConcurrency: 1, UserQueueWaitMs: 500},
		})
		admittedErr = err
		if l != nil {
			l.Release()
		}
	}()
	time.Sleep(25 * time.Millisecond)
	firstLease.Release()
	wg.Wait()
	if admittedErr != nil {
		t.Fatalf("expected queued waiter admitted, got %v", admittedErr)
	}

	rlSnap := srv.ratelimit.Snapshot()
	if rlSnap.ActiveInFlight != 0 || rlSnap.QueuedWaiters != 0 {
		t.Fatalf("expected 0 in-flight and 0 waiters after release, got %+v", rlSnap)
	}
	if rlSnap.Queue.TimedOut != 1 || rlSnap.Queue.Admitted != 1 {
		t.Fatalf("expected queue timed_out=1 admitted=1, got %+v", rlSnap.Queue)
	}

	// 2. Verify degraded provider metadata fallback when DB context is already canceled.
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "Fallback-Prov", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", APIKey: "sk-x", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.runtimeOps.RecordProviderSeen(prov)
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	degraded, meta := srv.loadRuntimeProviderMeta(canceledCtx)
	if !degraded {
		t.Fatal("expected degraded=true on canceled provider meta context")
	}
	if meta[prov.ID].Name != "Fallback-Prov" {
		t.Fatalf("expected cached provider name fallback, got %+v", meta[prov.ID])
	}

	// 3. Concurrent race stress across recorders + snapshots + HTTP endpoint.
	var stressWG sync.WaitGroup
	for g := range 8 {
		stressWG.Add(1)
		go func(id int) {
			defer stressWG.Done()
			for i := range 40 {
				srv.runtimeOps.RecordRequestOutcome(200, 120+i*10)
				srv.runtimeOps.RecordUpstreamAttemptError(prov.ID, upstreamErr5xx)
				srv.runtimeOps.RecordShapingSwitch(prov.ID)
				srv.runtimeOps.RecordPreFirstByteRetry()
				if i%5 == 0 {
					_ = fetchRuntimeOps(t, srv, adminTok)
				}
				_ = id
			}
		}(g)
	}
	stressWG.Wait()

	finalSnap := fetchRuntimeOps(t, srv, adminTok)
	if finalSnap.Windows.Last5m.Errors.Gateway429QueueTO != 1 {
		t.Fatalf("expected gateway_429_queue_timeout=1, got %+v", finalSnap.Windows.Last5m.Errors)
	}
}
