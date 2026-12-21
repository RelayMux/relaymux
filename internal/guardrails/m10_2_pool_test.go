package guardrails

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

func moderationFixture(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"flagged":false}`)) }

func poolEndpoint(id, url string, priority, weight int) domain.GuardrailsExternalEndpoint {
	return domain.GuardrailsExternalEndpoint{ID: id, Name: id, URL: url, Priority: priority, Weight: weight,
		TimeoutMs: 1000, Provider: domain.GuardrailsOpenAIModeration, Enabled: true}
}

func TestM102PoolFailoverAndHalfOpen(t *testing.T) {
	var primaryCalls, backupCalls, status atomic.Int32
	status.Store(http.StatusInternalServerError)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/backup" {
			backupCalls.Add(1)
			moderationFixture(w)
			return
		}
		primaryCalls.Add(1)
		switch status.Load() {
		case 0:
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			moderationFixture(w)
		case http.StatusOK:
			moderationFixture(w)
		default:
			w.WriteHeader(int(status.Load()))
		}
	}))
	defer up.Close()
	e := NewEngine(nil, m10LoopbackPool(), nil)
	now := time.Now()
	e.pool.now = func() time.Time { return now }
	cfg := domain.DefaultGuardrailsSettings()
	cfg.CacheTTLSec = 0
	cfg.ExternalEndpoints = []domain.GuardrailsExternalEndpoint{poolEndpoint("backup", up.URL+"/backup", 20, 100), poolEndpoint("primary", up.URL, 0, 100)}
	check := func(want string) {
		t.Helper()
		if v, err := e.TestModeration(t.Context(), cfg, "pre", "fixture", nil); err != nil || v.EndpointID != want {
			t.Fatalf("verdict = %+v, err = %v, want endpoint %s", v, err, want)
		}
	}
	for range 3 {
		check("backup")
	}
	if got := e.StatsForConfig(cfg).Endpoints[1]; got.Status != "circuit_open" || got.RetryAfterSec != 30 || got.ConsecutiveFailures != 3 {
		t.Fatalf("open state = %+v", got)
	}
	for range 4 {
		check("backup")
	}
	if primaryCalls.Load() != 3 || backupCalls.Load() != 7 {
		t.Fatal("open endpoint consumed a network attempt")
	}
	now = now.Add(30 * time.Second)
	status.Store(http.StatusTooManyRequests)
	check("backup")
	if got := e.StatsForConfig(cfg).Endpoints[1]; got.RetryAfterSec != 30 || got.ConsecutiveFailures != 4 {
		t.Fatalf("failed half-open probe did not reopen circuit: %+v", got)
	}
	now = now.Add(30 * time.Second)
	status.Store(0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan error, 1)
	go func() {
		_, err := e.TestModeration(ctx, cfg, "pre", "fixture", nil)
		canceled <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not reach primary")
	}
	check("backup")
	if primaryCalls.Load() != 5 {
		t.Fatal("a second concurrent probe reached the primary")
	}
	cancel()
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe: %v", err)
	}
	close(release)
	status.Store(http.StatusOK)
	check("primary")
	check("primary")
	if got := e.StatsForConfig(cfg).Endpoints[1]; got.Status != "healthy" || got.ConsecutiveFailures != 0 || got.LastError != "" {
		t.Fatalf("recovered state = %+v", got)
	}
}

func TestM102PoolFailurePolicyAndAttemptCap(t *testing.T) {
	for _, failure := range []string{"timeout", "parse", "401", "403"} {
		t.Run(failure, func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/ok" {
					moderationFixture(w)
					return
				}
				calls.Add(1)
				switch failure {
				case "timeout":
					_, _ = io.Copy(io.Discard, r.Body)
					<-r.Context().Done()
				case "parse":
					_, _ = w.Write([]byte("invalid response"))
				default:
					code, _ := strconv.Atoi(failure)
					w.WriteHeader(code)
				}
			}))
			defer up.Close()
			e := NewEngine(nil, m10LoopbackPool(), nil)
			now := time.Now()
			e.pool.now = func() time.Time { return now }
			cfg := domain.DefaultGuardrailsSettings()
			cfg.CacheTTLSec = 0
			cfg.ExternalEndpoints = []domain.GuardrailsExternalEndpoint{poolEndpoint("primary", up.URL, 0, 100), poolEndpoint("backup", up.URL+"/ok", 1, 100)}
			cfg.ExternalEndpoints[0].TimeoutMs = 200
			if v, err := e.TestModeration(t.Context(), cfg, "pre", "fixture", nil); err != nil || v.EndpointID != "backup" {
				t.Fatalf("failure did not select backup: %+v %v", v, err)
			}
			if failure == "401" || failure == "403" {
				state := e.StatsForConfig(cfg).Endpoints[0]
				if state.RetryAfterSec != 60 || state.ConsecutiveFailures != 1 || state.Status != "circuit_open" {
					t.Fatalf("authorization circuit = %+v", state)
				}
				if v, err := e.TestModeration(t.Context(), cfg, "pre", "fixture", nil); err != nil || v.EndpointID != "backup" || calls.Load() != 1 {
					t.Fatalf("authorization circuit did not skip primary: %+v %v", v, err)
				}
			}
		})
	}

	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer up.Close()
	e := NewEngine(nil, m10LoopbackPool(), nil)
	ev := NewEvaluator(e, nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode, cfg.CacheTTLSec = domain.GuardrailsEnforce, 0
	for i := range 4 {
		cfg.ExternalEndpoints = append(cfg.ExternalEndpoints, poolEndpoint(fmt.Sprint(i), up.URL, i, 100))
	}
	req := protocol.CanonicalRequest{Messages: []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{{Text: "fixture"}}}}}
	if err := ev.CheckPre(t.Context(), cfg, req); err != nil || calls.Load() != 3 {
		t.Fatalf("fail-open or attempt cap failed: %v, calls=%d", err, calls.Load())
	}
	cfg.FailurePolicy = domain.GuardrailsFailClosed
	if err := ev.CheckPre(t.Context(), cfg, req); !errors.Is(err, domain.ErrContentBlocked) || calls.Load() != 6 {
		t.Fatalf("fail-closed or attempt cap failed: %v, calls=%d", err, calls.Load())
	}
	for _, ep := range cfg.ExternalEndpoints {
		_, _ = e.TestModeration(t.Context(), cfg, "pre", "fixture", nil, ep.ID)
	}
	for range 2 {
		_, _ = e.TestModeration(t.Context(), cfg, "pre", "fixture", nil, "3")
	}
	before := calls.Load()
	if err := ev.CheckPre(t.Context(), cfg, req); !errors.Is(err, domain.ErrContentBlocked) || calls.Load() != before {
		t.Fatalf("all-open pool unexpectedly contacted an endpoint: %v", err)
	}
}

func TestM102PoolSharesOneTimeoutBudget(t *testing.T) {
	var third atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/third" {
			third.Add(1)
			moderationFixture(w)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer up.Close()
	e := NewEngine(nil, m10LoopbackPool(), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.ExternalEndpoints = []domain.GuardrailsExternalEndpoint{poolEndpoint("first", up.URL, 0, 100), poolEndpoint("second", up.URL, 1, 100), poolEndpoint("third", up.URL+"/third", 2, 100)}
	for i := range cfg.ExternalEndpoints {
		cfg.ExternalEndpoints[i].TimeoutMs = 200
	}
	if _, err := e.TestModeration(t.Context(), cfg, "pre", "fixture", nil); !errors.Is(err, context.DeadlineExceeded) || third.Load() != 0 {
		t.Fatalf("pool restarted the deadline for each attempt: err=%v, third calls=%d", err, third.Load())
	}
}

func TestM102WeightedPoolSharesVerdicts(t *testing.T) {
	var primary, secondary atomic.Int32
	var fail atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/primary" {
			primary.Add(1)
			if fail.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		} else {
			secondary.Add(1)
		}
		moderationFixture(w)
	}))
	defer up.Close()
	e := NewEngine(nil, m10LoopbackPool(), nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.ExternalEndpoints = []domain.GuardrailsExternalEndpoint{poolEndpoint("primary", up.URL+"/primary", 0, 300), poolEndpoint("secondary", up.URL, 0, 100)}
	check := func(text, target string, hit bool) ModerationTestResult {
		t.Helper()
		v, err := e.TestModeration(t.Context(), cfg, "pre", text, nil, target)
		if err != nil || v.CacheHit != hit {
			t.Fatalf("verdict = %+v, err = %v, want cache hit %t", v, err, hit)
		}
		return v
	}
	for i := range 8 {
		check(fmt.Sprint(i), "", false)
	}
	if primary.Load() != 6 || secondary.Load() != 2 {
		t.Fatalf("weighted calls = %d:%d, want 6:2", primary.Load(), secondary.Load())
	}
	if v := check("0", "", true); v.EndpointID != "primary" || primary.Load() != 6 || secondary.Load() != 2 {
		t.Fatal("cache was partitioned by round-robin endpoint")
	}
	if v := check("0", "secondary", false); v.EndpointID != "secondary" || secondary.Load() != 3 {
		t.Fatal("targeted test did not bypass shared cache")
	}
	fail.Store(true)
	if v := check("failover", "", false); v.EndpointID != "secondary" {
		t.Fatal("primary failure did not reach secondary")
	}
	fail.Store(false)
	if v := check("failover", "", true); v.EndpointID != "secondary" || primary.Load() != 7 || secondary.Load() != 4 {
		t.Fatal("cache did not reuse a failover verdict")
	}
	key := verdictKey(cfg, "pre", moderationInput{Text: "0"})
	cfg.ExternalEndpoints[0].URL, cfg.ExternalEndpoints[1].APIKey = up.URL+"/another", "replacement"
	if verdictKey(cfg, "pre", moderationInput{Text: "0"}) != key {
		t.Fatal("pool cache key depends on URLs or credentials")
	}
	cfg.ExternalEndpoints[0].Model = "other-model"
	if verdictKey(cfg, "pre", moderationInput{Text: "0"}) == key {
		t.Fatal("pool cache key ignored endpoint moderation policy")
	}
}

func TestM102ModerationProxyFailClosed(t *testing.T) {
	var proxyCalls, directCalls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/proxied" {
			directCalls.Add(1)
		}
		moderationFixture(w)
	}))
	defer up.Close()
	p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyCalls.Add(1)
		if r.URL.String() != up.URL+"/proxied" || r.Header.Get("Proxy-Authorization") == "" {
			t.Error("proxy did not receive expected target and proxy authentication")
		}
		moderationFixture(w)
	}))
	defer p.Close()
	host, port, err := net.SplitHostPort(p.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	portNum, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	st := m10GuardrailStore(t)
	proxy, err := st.CreateProxy(t.Context(), domain.EgressProxy{Name: "Loopback", Protocol: "http", Host: host, Port: portNum, Username: "fixture", Password: "proxy-fixture", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := domain.DefaultGuardrailsSettings()
	cfg.CacheTTLSec = 0
	cfg.ExternalEndpoints = []domain.GuardrailsExternalEndpoint{poolEndpoint("proxy", up.URL+"/proxied", 0, 100), poolEndpoint("backup", up.URL+"/backup", 1, 100)}
	cfg.ExternalEndpoints[0].EgressMode, cfg.ExternalEndpoints[0].ProxyID = domain.EgressProxyRequired, proxy.ID
	e := NewEngine(st, m10LoopbackPool(), nil)
	check := func(engine *Engine, want string) {
		t.Helper()
		if v, err := engine.TestModeration(t.Context(), cfg, "pre", "fixture", nil); err != nil || v.EndpointID != want || directCalls.Load() != 0 || proxyCalls.Load() != 1 {
			t.Fatalf("proxy selection failed: endpoint=%q err=%v proxy=%d direct=%d", v.EndpointID, err, proxyCalls.Load(), directCalls.Load())
		}
	}
	check(e, "proxy")
	proxy.Enabled = false
	if _, err := st.UpdateProxy(t.Context(), proxy, true); err != nil {
		t.Fatal(err)
	}
	check(e, "backup")
	proxy.ID, proxy.Name, proxy.Enabled = "corrupt-fixture", "Corrupt fixture", true
	if _, err := st.CreateProxy(t.Context(), proxy); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(t.Context(), `UPDATE egress_proxies SET password_enc = 'v1:invalid' WHERE id = ?`, proxy.ID); err != nil {
		t.Fatal(err)
	}
	cfg.ExternalEndpoints[0].ProxyID = proxy.ID
	check(e, "backup")
	cfg.ExternalEndpoints[0].ProxyID = "missing"
	check(e, "backup")
	check(NewEngine(nil, m10LoopbackPool(), nil), "backup")
}
