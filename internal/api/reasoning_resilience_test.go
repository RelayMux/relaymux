package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestStreamMidBreakScrubbedWarnCircuitBreakStickyEvictAndHoldRelease(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var logBuf syncBuffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv, err := NewServer(st, nil, "resilience-test", logger,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithStreamTimeouts(StreamTimeouts{Idle: 2 * time.Second, MaxDuration: 10 * time.Second}),
	)
	if err != nil {
		t.Fatal(err)
	}

	const (
		apiKeySecret = "sk-primary-secret-998877"
		proxyPass    = "px-secret-pass-665544"
		modelID      = "deepseek-v4.1-flash"
	)

	var primaryCalls, backupCalls atomic.Int32
	var primarySawMedium atomic.Bool
	primaryUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := primaryCalls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"reasoning":{"effort":"medium"}`) {
			primarySawMedium.Store(true)
		}
		if n == 1 {
			// First call succeeds so sticky affinity binds to primary.
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"warm\"}\n\n")
			_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":20,\"output_tokens\":5}}}\n\n")
			return
		}
		// Second call streams a reasoning_text delta then drops TCP connection abruptly without terminal event.
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: response.reasoning_text.delta\ndata: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"deep reasoning before drop\"}\n\n")
		w.(http.Flusher).Flush()
		if hj, ok := w.(http.Hijacker); ok {
			if conn, rw, err := hj.Hijack(); err == nil {
				_ = rw.Flush()
				_ = conn.Close()
				return
			}
		}
	}))
	defer primaryUp.Close()

	backupUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.reasoning_text.delta\ndata: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"backup thought\"}\n\n")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"backup answer\"}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":30,\"output_tokens\":120,\"output_tokens_details\":{\"reasoning_tokens\":100}}}}\n\n")
	}))
	defer backupUp.Close()

	// Seed an authenticated HTTP proxy in front of primary to prove proxy secrets are scrubbed too.
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, r.RequestURI, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		outReq.Header = r.Header.Clone()
		outReq.Header.Del("Proxy-Authorization")
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 4096)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				_, _ = w.Write(buf[:n])
				w.(http.Flusher).Flush()
			}
			if rerr != nil {
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, herr := hj.Hijack(); herr == nil {
						_ = conn.Close()
					}
				}
				return
			}
		}
	}))
	defer proxySrv.Close()

	proxyHostPort := strings.TrimPrefix(proxySrv.URL, "http://")
	host, portStr, _ := strings.Cut(proxyHostPort, ":")
	var port int
	_, _ = json.Marshal(portStr)
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	proxyRec, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "test-http-proxy", Protocol: "http", Host: host, Port: port,
		Username: "pxuser", Password: proxyPass, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: modelID, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		RoutingStrategy: domain.RoutingFailover, StickyEnabled: true, StickyTTLSec: 1800,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		CapabilitiesJSON: `{"reasoning":true}`,
	}); err != nil {
		t.Fatal(err)
	}

	primaryProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "primary-responses", ProtocolType: domain.ProtocolOpenAIResponses, BaseURL: primaryUp.URL,
		APIKey: apiKeySecret, EgressMode: domain.EgressProxyRequired, ProxyID: &proxyRec.ID, Enabled: true, TimeoutMs: 5000,
	})
	if err != nil {
		t.Fatal(err)
	}
	primaryRoute, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: modelID, ProviderID: primaryProv.ID, UpstreamModel: "deepseek-v4.1-flash-up", Priority: 10, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	backupProv, err := st.CreateProvider(ctx, domain.Provider{
		Name: "backup-responses", ProtocolType: domain.ProtocolOpenAIResponses, BaseURL: backupUp.URL,
		APIKey: "sk-backup-key", Enabled: true, TimeoutMs: 5000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: modelID, ProviderID: backupProv.ID, UpstreamModel: "deepseek-v4.1-flash-backup", Priority: 20, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	user, key := p0aUser(t, srv)
	callMessages := func() *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(
			`{"model":"deepseek-v4.1-flash","max_tokens":32000,"stream":true,"messages":[{"role":"user","content":"`+strings.Repeat("x", 800)+`"}]}`,
		))
		req.Header.Set("x-api-key", key)
		req.Header.Set("X-Session-Id", "cc-sess-1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Call 1: warms sticky affinity onto primary and verifies default medium convergence.
	warm := callMessages()
	if warm.Code != http.StatusOK || !primarySawMedium.Load() {
		t.Fatalf("warm call failed: code=%d sawMedium=%t body=%s", warm.Code, primarySawMedium.Load(), warm.Body.String())
	}
	balAfterWarm, err := st.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Call 2: primary breaks mid-stream after sending a reasoning_text delta.
	broken := callMessages()
	if broken.Code != http.StatusOK {
		t.Fatalf("expected 200 SSE header before mid-stream break, got %d %s", broken.Code, broken.Body.String())
	}
	wire := broken.Body.String()
	stopPos := strings.Index(wire, "event: content_block_stop")
	errPos := strings.Index(wire, "event: error")
	if stopPos < 0 || errPos < 0 || stopPos >= errPos || !strings.Contains(wire, `"type":"api_error"`) {
		t.Fatalf("expected valid Anthropic content_block_stop + api_error frame:\n%s", wire)
	}

	// Verify wallet balance was NOT debited (hold released) and telemetry was persisted.
	balAfterBreak, err := st.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if balAfterBreak.BalanceMicro != balAfterWarm.BalanceMicro || balAfterBreak.HeldMicro != 0 {
		t.Fatalf("5xx mid-stream break must release hold with zero debit: before=%d after=%d held=%d",
			balAfterWarm.BalanceMicro, balAfterBreak.BalanceMicro, balAfterBreak.HeldMicro)
	}
	brokenReqID := broken.Header().Get("X-RelayMux-Request-Id")
	brokenRec, _, err := st.GetUsageByRequestID(ctx, brokenReqID)
	if err != nil {
		t.Fatal(err)
	}
	if brokenRec.StatusCode != http.StatusBadGateway || brokenRec.ErrorCode != "upstream_stream_error" ||
		brokenRec.ChargeMicro != 0 || brokenRec.InputTokens <= 0 || brokenRec.ReasoningTokens <= 0 {
		t.Fatalf("unexpected 502 usage telemetry: %+v", brokenRec)
	}

	// Verify scrubbed Warn diagnostic log emitted with full fields and zero secret leakage.
	logs := logBuf.String()
	for _, want := range []string{
		`"level":"WARN"`,
		`"msg":"upstream inference stream interrupted"`,
		brokenReqID,
		primaryProv.ID,
		primaryRoute.ID,
		modelID,
		`"client_proto":"anthropic"`,
		`"upstream_proto":"openai_responses"`,
		`"error_code":"upstream_stream_error"`,
		`"last_event":"response.reasoning_text.delta"`,
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %s in diagnostic log:\n%s", want, logs)
		}
	}
	for _, secret := range []string{apiKeySecret, proxyPass} {
		if strings.Contains(logs, secret) {
			t.Fatalf("secret %q leaked into logs:\n%s", secret, logs)
		}
	}

	// Also verify credential scrubbing when an error string explicitly embeds API key and proxy URL credentials.
	scrubbed := egress.ScrubCredentials("read tcp: socks5h://pxuser:"+proxyPass+"@127.0.0.1:1080 key="+apiKeySecret, apiKeySecret, proxyPass)
	if strings.Contains(scrubbed, apiKeySecret) || strings.Contains(scrubbed, proxyPass) {
		t.Fatalf("credential scrubbing failed: %s", scrubbed)
	}

	// Call 3 immediately after with SAME session ID: primary is tripped + sticky evicted -> must route directly to backup!
	afterFailover := callMessages()
	if afterFailover.Code != http.StatusOK {
		t.Fatalf("failover call failed: %d %s", afterFailover.Code, afterFailover.Body.String())
	}
	if primaryCalls.Load() != 2 || backupCalls.Load() != 1 {
		t.Fatalf("expected primary=2, backup=1 (no retry into tripped sticky node), got primary=%d backup=%d",
			primaryCalls.Load(), backupCalls.Load())
	}
	if !strings.Contains(afterFailover.Body.String(), `"output_tokens":120`) {
		t.Fatalf("expected backup Anthropic stream output_tokens=120 (including reasoning): %s", afterFailover.Body.String())
	}
}

func TestNonStreamHeaderTimeoutFastFailover(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, nil, "header-timeout-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithNonStreamHeaderTimeout(150*time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}

	primaryCancelled := make(chan struct{}, 1)
	var primaryCalls, backupCalls atomic.Int32
	primaryUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
			primaryCancelled <- struct{}{}
		case <-time.After(5 * time.Second):
		}
	}))
	defer primaryUp.Close()

	backupUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chat_ok","object":"chat.completion","model":"backup-up","choices":[{"index":0,"message":{"role":"assistant","content":"fast failover ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":4}}`)
	}))
	defer backupUp.Close()

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "nonstream-failover", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		RoutingStrategy: domain.RoutingFailover, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	// Primary has a 10-minute (600000ms) stream-oriented timeout, yet non-stream must cap header wait at NonStreamHeaderTimeout.
	p0aProvider(t, st, domain.Provider{
		Name: "stalled-primary", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: primaryUp.URL, TimeoutMs: 600_000,
	}, "nonstream-failover", "primary-up", 10)
	backupProv := p0aProvider(t, st, domain.Provider{
		Name: "healthy-backup", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: backupUp.URL, TimeoutMs: 5000,
	}, "nonstream-failover", "backup-up", 20)

	_, key := p0aUser(t, srv)
	begin := time.Now()
	res := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"nonstream-failover","messages":[{"role":"user","content":"hi"}],"stream":false}`, http.StatusOK)
	elapsed := time.Since(begin)
	if elapsed > 2*time.Second {
		t.Fatalf("non-stream header failover took too long: %v", elapsed)
	}
	if primaryCalls.Load() != 1 || backupCalls.Load() != 1 || !strings.Contains(res.Body.String(), "fast failover ok") {
		t.Fatalf("unexpected failover result: primary=%d backup=%d body=%s", primaryCalls.Load(), backupCalls.Load(), res.Body.String())
	}
	select {
	case <-primaryCancelled:
	case <-time.After(time.Second):
		t.Fatal("stalled primary non-stream request was not cancelled")
	}
	rec, _, err := st.GetUsageByRequestID(ctx, res.Header().Get("X-RelayMux-Request-Id"))
	if err != nil || rec.ProviderID != backupProv.ID || rec.StatusCode != http.StatusOK {
		t.Fatalf("unexpected settlement record: %+v err=%v", rec, err)
	}
}

func TestClientAborted499DoesNotTripCircuitAndSettlesEmittedTokens(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, nil, "abort-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithStreamTimeouts(StreamTimeouts{Idle: 2 * time.Second, MaxDuration: 10 * time.Second}),
	)
	if err != nil {
		t.Fatal(err)
	}

	var primaryCalls, backupCalls atomic.Int32
	primaryUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := primaryCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			for range 100 {
				if _, err := io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"chunk-token-payload \"}}]}\n\n"); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
					return
				case <-time.After(15 * time.Millisecond):
				}
			}
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"still primary\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n")
	}))
	defer primaryUp.Close()

	backupUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"backup\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n")
	}))
	defer backupUp.Close()

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "abort-model", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		RoutingStrategy: domain.RoutingFailover, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	p0aProvider(t, st, domain.Provider{Name: "p1", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: primaryUp.URL, TimeoutMs: 5000}, "abort-model", "up1", 10)
	p0aProvider(t, st, domain.Provider{Name: "p2", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: backupUp.URL, TimeoutMs: 5000}, "abort-model", "up2", 20)

	user, key := p0aUser(t, srv)
	balBefore, err := st.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}

	gateway := httptest.NewServer(srv)
	defer gateway.Close()

	reqCtx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, gateway.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"abort-model","messages":[{"role":"user","content":"write a long text"}],"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	_, _ = resp.Body.Read(buf)
	cancel()
	_ = resp.Body.Close()

	reqID := resp.Header.Get("X-RelayMux-Request-Id")
	deadline := time.Now().Add(3 * time.Second)
	var rec domain.UsageRecord
	for {
		rec, _, err = st.GetUsageByRequestID(ctx, reqID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage record for 499 not written: %v", err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rec.StatusCode != 499 || rec.ErrorCode != "client_aborted" || rec.ChargeMicro <= 0 {
		t.Fatalf("expected 499 client_aborted settled with positive charge: %+v", rec)
	}
	balAfter, err := st.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if balBefore.BalanceMicro-balAfter.BalanceMicro != rec.ChargeMicro || balAfter.HeldMicro != 0 {
		t.Fatalf("expected exact debit %d, got diff=%d held=%d", rec.ChargeMicro, balBefore.BalanceMicro-balAfter.BalanceMicro, balAfter.HeldMicro)
	}

	// Next request MUST still go to primary (499 did NOT trip circuit).
	res2 := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"abort-model","messages":[{"role":"user","content":"next"}],"stream":true}`, http.StatusOK)
	if primaryCalls.Load() != 2 || backupCalls.Load() != 0 || !strings.Contains(res2.Body.String(), "still primary") {
		t.Fatalf("499 unexpectedly tripped primary circuit: primary=%d backup=%d body=%s", primaryCalls.Load(), backupCalls.Load(), res2.Body.String())
	}
}
