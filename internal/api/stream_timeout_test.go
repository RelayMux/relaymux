package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestStreamTimeoutActiveStreamOutlivesProviderBudget(t *testing.T) {
	srv, st := openM1TestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for range 8 {
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"tick\"}}]}\n\n")
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(40 * time.Millisecond):
			}
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":8}}\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "long-stream", "private")
	if _, err := st.SQLDB().ExecContext(t.Context(), "UPDATE providers SET timeout_ms=180"); err != nil {
		t.Fatal(err)
	}
	reply := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"long-stream","messages":[{"role":"user","content":"hi"}],"stream":true}`, 200)
	if strings.Count(reply.Body.String(), `"content":"tick"`) != 8 || !strings.Contains(reply.Body.String(), "[DONE]") ||
		strings.Contains(reply.Body.String(), "upstream_stream_error") {
		t.Fatal(reply.Body.String())
	}
}

const timeoutFixtureModel = "timeout-fixture"
const timeoutFixtureDelta = "data: {\"choices\":[{\"delta\":{\"content\":\"tick\"}}]}\n\n"

type timeoutFixture struct {
	srv      *Server
	st       *store.Store
	provider domain.Provider
	route    domain.ModelRoute
	key      string
}

func newTimeoutFixture(t *testing.T, upstream string, upstreamProtocol domain.ProtocolType, limits StreamTimeouts, budget int, managed bool) timeoutFixture {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, nil, "timeout-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}), WithStreamTimeouts(limits))
	if err != nil {
		t.Fatal(err)
	}
	_, key := p0aUser(t, srv)
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: timeoutFixtureModel, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		RoutingStrategy: domain.RoutingFailover, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
	}); err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{
		Name: "primary", ProtocolType: upstreamProtocol, BaseURL: upstream, Enabled: true, TimeoutMs: budget, MaxConcurrency: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: timeoutFixtureModel, ProviderID: provider.ID, UpstreamModel: "private", Priority: 10, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if managed {
		actor := domain.Actor{UserID: "fixture"}
		connection, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
			Name: "test-conn", Driver: domain.ComputeDriverFake, CredentialJSON: `{"token":"fixture"}`, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		artifact, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
			ID: "art-fake-timeout", Name: "timeout", Version: "1", ArtifactSHA256: strings.Repeat("a", 64),
			Driver: domain.ComputeDriverFake, Modality: domain.ModalityLLM, Enabled: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
			Slug: "test-worker", AppName: "test-worker", Driver: domain.ComputeDriverFake, ConnectionID: connection.ID,
			ArtifactID: artifact.ID, BaseURL: upstream,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = st.SQLDB().ExecContext(ctx, "UPDATE compute_deployments SET published_route_id=? WHERE id=?", route.ID, dep.ID); err != nil {
			t.Fatal(err)
		}
	}
	return timeoutFixture{srv: srv, st: st, provider: provider, route: route, key: key}
}

func (f timeoutFixture) call(t *testing.T, client *http.Client, base, path, body string, ctx context.Context) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func (f timeoutFixture) usage(t *testing.T, id string) domain.UsageRecord {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		usage, _, err := f.st.GetUsageByRequestID(ctx, id)
		if err == nil {
			return usage
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("usage %q was not recorded: %v", id, err)
		}
	}
}

func (f timeoutFixture) assertReleased(t *testing.T, id string) {
	t.Helper()
	var rows int
	if err := f.st.SQLDB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM compute_calls WHERE request_id=?", id).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("route pin was not removed: %d %v", rows, err)
	}
	release := f.srv.router.AcquireProviderSlot(f.provider.ID, 1)
	if release == nil {
		t.Fatal("provider slot was not released")
	}
	release()
}

const timeoutFixtureRequest = `{"model":"timeout-fixture","messages":[{"role":"user","content":"hi"}],"stream":true}`

func TestStreamTimeoutHeaderFailover(t *testing.T) {
	var failed atomic.Int32
	cancelled := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		failed.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
			cancelled <- struct{}{}
		case <-time.After(3 * time.Second):
		}
	}))
	defer up.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, timeoutFixtureDelta+"data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":8,\"completion_tokens\":1}}\n\ndata: [DONE]\n\n")
	}))
	defer backup.Close()
	f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIChat, StreamTimeouts{}, 150, true)
	alt := p0aProvider(t, f.st, domain.Provider{Name: "backup", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: backup.URL}, timeoutFixtureModel, "private-backup", 20)
	res := p0aCall(t, f.srv, f.key, "/v1/chat/completions", timeoutFixtureRequest, http.StatusOK)
	if failed.Load() != 1 || !strings.Contains(res.Body.String(), "[DONE]") {
		t.Fatal(failed.Load(), res.Body.String())
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("stalled primary was not cancelled")
	}
	rec := f.usage(t, res.Header().Get("X-RelayMux-Request-Id"))
	if rec.ProviderID != alt.ID || rec.InputTokens != 8 || rec.ErrorCode != "" {
		t.Fatalf("backup settlement: %+v", rec)
	}
	f.assertReleased(t, rec.RequestID)
}

func TestStreamTimeoutIdleAndMaximum(t *testing.T) {
	for _, tc := range []struct{ name, frame, reason string }{
		{"silent", "", "upstream_idle_timeout"},
		{"keepalive", ": heartbeat\n\ndata:   \n\nevent: ping\ndata: {\"type\":\"ping\"}\n\n", "upstream_idle_timeout"},
		{"active-limit", timeoutFixtureDelta, "upstream_stream_duration"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cancelled := make(chan struct{})
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(cancelled)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, timeoutFixtureDelta)
				w.(http.Flusher).Flush()
				ticker := time.NewTicker(25 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-r.Context().Done():
						return
					case <-ticker.C:
						if tc.frame != "" {
							if _, err := io.WriteString(w, tc.frame); err != nil {
								return
							}
							w.(http.Flusher).Flush()
						}
					}
				}
			}))
			defer up.Close()
			f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIChat, StreamTimeouts{
				Idle: 180 * time.Millisecond, MaxDuration: 540 * time.Millisecond,
			}, 1000, true)
			gateway := httptest.NewServer(f.srv)
			defer gateway.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			start := time.Now()
			resp := f.call(t, gateway.Client(), gateway.URL, "/v1/chat/completions", timeoutFixtureRequest, ctx)
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), "upstream_stream_error") ||
				time.Since(start) > 2*time.Second {
				t.Fatalf("response: %d %s %v", resp.StatusCode, body, err)
			}
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("upstream was not closed")
			}
			rec := f.usage(t, resp.Header.Get("X-RelayMux-Request-Id"))
			if rec.StatusCode != http.StatusGatewayTimeout || rec.ErrorCode != tc.reason {
				t.Fatalf("stream settlement: %d %s", rec.StatusCode, rec.ErrorCode)
			}
			f.assertReleased(t, rec.RequestID)
		})
	}
}

func TestStreamTimeoutRenewsLeaseUntilClientDisconnects(t *testing.T) {
	cancelled := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(cancelled)
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			if _, err := io.WriteString(w, timeoutFixtureDelta); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(30 * time.Millisecond):
			}
		}
	}))
	defer up.Close()
	f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIChat, StreamTimeouts{
		Idle: 500 * time.Millisecond, LeaseTTL: 300 * time.Millisecond, MaxDuration: 3 * time.Second,
	}, 200, true)
	gateway := httptest.NewServer(f.srv)
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	resp := f.call(t, gateway.Client(), gateway.URL, "/v1/chat/completions", timeoutFixtureRequest, ctx)
	// Keep reading while the call outlives its original header budget plus TTL.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = io.Copy(io.Discard, resp.Body)
	}()
	<-time.After(850 * time.Millisecond)
	if n, err := f.st.CountActiveRouteTasks(t.Context(), f.route.ID); err != nil || n != 1 {
		t.Fatalf("long stream lost its active route lease: %d %v", n, err)
	}
	if slot := f.srv.router.AcquireProviderSlot(f.provider.ID, 1); slot != nil {
		slot()
		t.Fatal("provider slot released while the stream was active")
	}
	cancel()
	select {
	case <-readDone:
	case <-time.After(time.Second):
		t.Fatal("downstream did not close after disconnect")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("upstream did not close after disconnect")
	}
	rec := f.usage(t, resp.Header.Get("X-RelayMux-Request-Id"))
	if rec.StatusCode != 499 || rec.ErrorCode != "client_aborted" {
		t.Fatalf("client disconnect: %d %s", rec.StatusCode, rec.ErrorCode)
	}
	f.assertReleased(t, rec.RequestID)
}

func TestStreamTimeoutSlowTCPClient(t *testing.T) {
	stopped := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)
		w.Header().Set("Content-Type", "text/event-stream")
		frame := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("x", 32*1024) + "\"}}]}\n\n"
		controller := http.NewResponseController(w)
		for r.Context().Err() == nil {
			if _, err := io.WriteString(w, frame); err != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
		}
	}))
	defer up.Close()
	f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIChat, StreamTimeouts{
		Idle: 2 * time.Second, Write: 160 * time.Millisecond, MaxDuration: 4 * time.Second,
	}, 1000, true)
	gateway := httptest.NewUnstartedServer(f.srv)
	gateway.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		_ = conn.(*net.TCPConn).SetWriteBuffer(4096)
		return ctx
	}
	gateway.Start()
	defer gateway.Close()
	conn, err := net.DialTimeout("tcp", gateway.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(4096)
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	req, err := http.NewRequest(http.MethodPost, gateway.URL+"/v1/chat/completions", strings.NewReader(timeoutFixtureRequest))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.key)
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected stream headers: %v %v", resp, err)
	}
	// Leave the socket open and never consume the response body.
	select {
	case <-stopped:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("blocked write did not cancel the upstream")
	}
	rec := f.usage(t, resp.Header.Get("X-RelayMux-Request-Id"))
	if rec.StatusCode != http.StatusGatewayTimeout || rec.ErrorCode != "downstream_write_timeout" {
		t.Fatalf("blocked write: %d %s", rec.StatusCode, rec.ErrorCode)
	}
	f.assertReleased(t, rec.RequestID)
}

func TestStreamTimeoutNonStreamKeepsProviderBudget(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer up.Close()
	f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIChat, StreamTimeouts{}, 160, false)
	begin := time.Now()
	res := p0aCall(t, f.srv, f.key, "/v1/chat/completions", strings.Replace(timeoutFixtureRequest, "true", "false", 1), 502)
	if time.Since(begin) > time.Second || !strings.Contains(res.Body.String(), "failed reading upstream response") {
		t.Fatalf("nonstream budget no longer applies: %s", res.Body.String())
	}
}

func TestResponsesTerminalHTTPAccounting(t *testing.T) {
	for _, tc := range []struct {
		event, status, reason string
		failed                bool
	}{
		{event: "response.completed", status: "completed"},
		{event: "response.done", status: "completed"},
		{event: "response.incomplete", status: "incomplete", reason: "max_output_tokens"},
		{event: "response.incomplete", status: "incomplete", reason: "content_filter"},
		{event: "response.failed", status: "failed", failed: true},
		{event: "response.cancelled", status: "cancelled", failed: true},
		{event: "response.canceled", status: "canceled", failed: true},
		{event: "error", failed: true},
	} {
		for _, stream := range []bool{false, true} {
			for _, client := range []domain.ProtocolType{domain.ProtocolOpenAIResponses, domain.ProtocolOpenAIChat} {
				t.Run(fmt.Sprintf("%s/%s/%s/stream=%t", tc.event, tc.reason, client, stream), func(t *testing.T) {
					up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						usage := map[string]any{
							"input_tokens": 23, "output_tokens": 11,
							"input_tokens_details":  map[string]int{"cached_tokens": 5},
							"output_tokens_details": map[string]int{"reasoning_tokens": 3},
						}
						payload := map[string]any{"status": tc.status, "model": "private", "usage": usage, "output": []any{}}
						if tc.reason != "" {
							payload["incomplete_details"] = map[string]string{"reason": tc.reason}
						}
						if tc.event == "error" {
							payload = map[string]any{"error": map[string]any{"code": "provider_error", "message": "upstream failed", "usage": usage}}
						} else if stream || tc.event == "response.done" {
							payload = map[string]any{"type": tc.event, "response": payload}
						}
						if !stream {
							w.Header().Set("Content-Type", "application/json")
							_ = json.NewEncoder(w).Encode(payload)
							return
						}
						w.Header().Set("Content-Type", "text/event-stream")
						if tc.event != "error" {
							_, _ = fmt.Fprintf(w, "event: %s\n", tc.event)
						}
						raw, _ := json.Marshal(payload)
						_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
						w.(http.Flusher).Flush()
						// An explicit terminal must close the upstream without waiting for EOF.
						select {
						case <-r.Context().Done():
						case <-time.After(3 * time.Second):
							t.Error("upstream terminal did not close the response body")
						}
					}))
					defer up.Close()
					f := newTimeoutFixture(t, up.URL, domain.ProtocolOpenAIResponses, StreamTimeouts{
						Idle: 2 * time.Second, MaxDuration: 4 * time.Second,
					}, 1000, false)
					path, request := "/v1/responses", fmt.Sprintf(`{"model":"timeout-fixture","input":"hi","stream":%t}`, stream)
					if client == domain.ProtocolOpenAIChat {
						path = "/v1/chat/completions"
						request = fmt.Sprintf(`{"model":"timeout-fixture","messages":[{"role":"user","content":"hi"}],"stream":%t}`, stream)
					}
					begin := time.Now()
					reply := p0aCall(t, f.srv, f.key, path, request, http.StatusOK)
					body := reply.Body.String()
					if time.Since(begin) >= 1500*time.Millisecond || strings.Contains(body, "upstream_stream_error") {
						t.Fatalf("unexpected terminal delay or duplicate gateway error: %s", body)
					}
					if client == domain.ProtocolOpenAIResponses && stream && tc.event != "error" &&
						!strings.Contains(body, "event: "+tc.event) {
						t.Fatalf("missing terminal event %s: %s", tc.event, body)
					}
					if client == domain.ProtocolOpenAIChat {
						want := `"finish_reason":"stop"`
						switch {
						case tc.failed:
							want = `"code":"upstream_error"`
						case tc.reason == "max_output_tokens":
							want = `"finish_reason":"length"`
						case tc.reason == "content_filter":
							want = `"finish_reason":"content_filter"`
						}
						if !strings.Contains(body, want) {
							t.Fatalf("missing %s: %s", want, body)
						}
					}
					rec := f.usage(t, reply.Header().Get("X-RelayMux-Request-Id"))
					wantStatus, wantError := http.StatusOK, ""
					if tc.failed {
						wantStatus, wantError = http.StatusBadGateway, "upstream_terminal_error"
					}
					if rec.StatusCode != wantStatus || rec.ErrorCode != wantError ||
						rec.InputTokens != 18 || rec.CachedInputTokens != 5 || rec.OutputTokens != 8 ||
						rec.ReasoningTokens != 3 || len(rec.EstimatedFields) != 0 {
						t.Fatalf("terminal usage: %+v", rec)
					}
				})
			}
		}
	}
}
