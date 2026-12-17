package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func m6ProbeOpenServer(t *testing.T, opts ...Option) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-m6-probe",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	allOpts := []Option{WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})}
	allOpts = append(allOpts, opts...)
	srv, err := NewServer(st, fstest.MapFS{}, "0.6.0-m6-probe-test", nil, allOpts...)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func m6ProbeLogin(t *testing.T, srv *Server, email, pass string) (string, string) {
	t.Helper()
	_, token, sess, err := srv.AuthService().Login(t.Context(), email, pass, "127.0.0.1", "m6-probe-test")
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return token, sess.CSRFToken
}

func m6ProbeAdmin(t *testing.T, srv *Server) (string, string) {
	t.Helper()
	const pass = "Password123!"
	admin, err := srv.AuthService().CreateUser(t.Context(), "m6-probe-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	return m6ProbeLogin(t, srv, admin.Email, pass)
}

func m6ProbeRequest(t *testing.T, srv *Server, method, path, body, token, csrf string, want int) *httptest.ResponseRecorder {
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
	if want != 0 && rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func m6ProbeProvider(t *testing.T, st *store.Store, name, baseURL, apiKey string, enabled bool) domain.Provider {
	t.Helper()
	p, err := st.CreateProvider(t.Context(), domain.Provider{
		Name:         name,
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      baseURL,
		APIKey:       apiKey,
		EgressMode:   domain.EgressDirect,
		Enabled:      enabled,
	})
	if err != nil {
		t.Fatalf("create provider %s: %v", name, err)
	}
	return p
}

func m6ProbeDecodeResults(t *testing.T, raw []byte) map[string]catalog.ProbeResult {
	t.Helper()
	var resp struct {
		Results map[string]catalog.ProbeResult `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode probe-batch response: %v body=%s", err, raw)
	}
	if resp.Results == nil {
		t.Fatalf("probe-batch response missing results object: %s", raw)
	}
	return resp.Results
}

func TestM6ProbeBatchSelectionDedupeFailuresAndAuth(t *testing.T) {
	ctx := t.Context()
	srv, st := m6ProbeOpenServer(t)
	adminTok, adminCSRF := m6ProbeAdmin(t, srv)

	var mu sync.Mutex
	hits := map[string]int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		hits[key]++
		mu.Unlock()
		if r.URL.Path != "/v1/models" || key == "sk-m6-bad" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid key"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()

	pOne := m6ProbeProvider(t, st, "m6-probe-one", upstream.URL, "sk-m6-one", true)
	pTwo := m6ProbeProvider(t, st, "m6-probe-two", upstream.URL, "sk-m6-two", true)
	pBad := m6ProbeProvider(t, st, "m6-probe-bad", upstream.URL, "sk-m6-bad", true)
	pDisabled := m6ProbeProvider(t, st, "m6-probe-disabled", upstream.URL, "sk-m6-disabled", false)

	// Absent provider_ids (empty body or {}) probes all enabled providers only.
	rec := m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", "", adminTok, adminCSRF, http.StatusOK)
	results := m6ProbeDecodeResults(t, rec.Body.Bytes())
	if len(results) != 3 {
		t.Fatalf("absent provider_ids should probe all enabled providers, got %+v", results)
	}
	if _, ok := results[pDisabled.ID]; ok {
		t.Fatalf("default batch must skip disabled provider: %+v", results)
	}
	one := results[pOne.ID]
	two := results[pTwo.ID]
	bad := results[pBad.ID]
	if !one.OK || one.StatusCode != 200 || one.ProviderID != pOne.ID || one.Error != "" {
		t.Fatalf("healthy provider one result mismatch: %+v", one)
	}
	if !two.OK || two.StatusCode != 200 || two.ProviderID != pTwo.ID {
		t.Fatalf("healthy provider two result mismatch: %+v", two)
	}
	if bad.OK || bad.StatusCode != 401 || bad.ProviderID != pBad.ID || bad.Error == "" {
		t.Fatalf("failing provider must be included in ProbeResult DTO: %+v", bad)
	}
	body := rec.Body.String()
	for _, secret := range []string{"sk-m6-one", "sk-m6-two", "sk-m6-bad", "sk-m6-disabled"} {
		if strings.Contains(body, secret) {
			t.Fatalf("probe-batch response leaked provider secret %q: %s", secret, body)
		}
	}

	// {} also means absent -> all enabled.
	rec = m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, adminTok, adminCSRF, http.StatusOK)
	if got := m6ProbeDecodeResults(t, rec.Body.Bytes()); len(got) != 3 {
		t.Fatalf("{} should probe all enabled providers, got %+v", got)
	}

	// Explicit selections are trimmed and deduped; disabled selected IDs are probed.
	mu.Lock()
	hitsBefore := map[string]int{}
	for k, v := range hits {
		hitsBefore[k] = v
	}
	mu.Unlock()
	payload := `{"provider_ids":["` + pOne.ID + `"," ` + pOne.ID + ` ","` + pTwo.ID + `","` + pOne.ID + `"]}`
	rec = m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", payload, adminTok, adminCSRF, http.StatusOK)
	selected := m6ProbeDecodeResults(t, rec.Body.Bytes())
	if len(selected) != 2 || !selected[pOne.ID].OK || !selected[pTwo.ID].OK {
		t.Fatalf("explicit deduped selection mismatch: %+v", selected)
	}
	mu.Lock()
	if hits["sk-m6-one"]-hitsBefore["sk-m6-one"] != 1 || hits["sk-m6-two"]-hitsBefore["sk-m6-two"] != 1 {
		t.Fatalf("deduped providers should each be probed once: before=%v after=%v", hitsBefore, hits)
	}
	mu.Unlock()

	rec = m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch",
		`{"provider_ids":["`+pDisabled.ID+`"]}`, adminTok, adminCSRF, http.StatusOK)
	disabledRes := m6ProbeDecodeResults(t, rec.Body.Bytes())
	if len(disabledRes) != 1 || !disabledRes[pDisabled.ID].OK {
		t.Fatalf("explicit disabled provider selection mismatch: %+v", disabledRes)
	}

	// Unknown provider is a per-provider failure inside the DTO, not a batch-wide error.
	rec = m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch",
		`{"provider_ids":["prv_m6_missing"]}`, adminTok, adminCSRF, http.StatusOK)
	missing := m6ProbeDecodeResults(t, rec.Body.Bytes())
	mres, ok := missing["prv_m6_missing"]
	if !ok || mres.OK || mres.ProviderID != "prv_m6_missing" || mres.StatusCode != http.StatusNotFound || mres.Error == "" {
		t.Fatalf("unknown provider failure DTO mismatch: %+v", missing)
	}

	// Explicit empty or blank selection is rejected.
	for _, badBody := range []string{`{"provider_ids":[]}`, `{"provider_ids":["  "]}`} {
		m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", badBody, adminTok, adminCSRF, http.StatusBadRequest)
	}
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{"provider_ids":"nope"}`, adminTok, adminCSRF, http.StatusBadRequest)
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `not-json`, adminTok, adminCSRF, http.StatusBadRequest)

	// Route is behind requireAdmin + CSRF.
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, "", "", http.StatusUnauthorized)
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, adminTok, "", http.StatusForbidden)
	const pass = "Password123!"
	customer, err := srv.AuthService().CreateUser(ctx, "m6-probe-customer@example.test", pass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create customer: %v", err)
	}
	cusTok, cusCSRF := m6ProbeLogin(t, srv, customer.Email, pass)
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, cusTok, cusCSRF, http.StatusForbidden)

	// Audit uses the existing admin_audit_logs mechanism and carries no provider secrets.
	logs, err := st.ListAuditLogs(ctx, 100)
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	audited, foundProvider := false, false
	for _, entry := range logs {
		if entry.Action != "provider.probe_batch" {
			continue
		}
		audited = true
		detail := string(entry.Detail)
		if strings.Contains(detail, pOne.ID) {
			foundProvider = true
		}
		for _, secret := range []string{"sk-m6-one", "sk-m6-two", "sk-m6-bad", "sk-m6-disabled"} {
			if strings.Contains(detail, secret) {
				t.Fatalf("probe-batch audit detail leaked provider secret %q: %s", secret, detail)
			}
		}
	}
	if !audited || !foundProvider {
		t.Fatalf("missing provider.probe_batch admin audit entry with provider ids: %+v", logs)
	}
}

func TestM6ProbeBatchBoundedConcurrencySharedSemaphore(t *testing.T) {
	srv, st := m6ProbeOpenServer(t)
	if probeBatchMaxConcurrency != 4 || cap(srv.probeSem) != 4 || probeBatchMaxTimeout != 10*time.Second || srv.probeBatchTimeout != 10*time.Second {
		t.Fatalf("unexpected probe caps: sem=%d timeout=%v", cap(srv.probeSem), srv.probeBatchTimeout)
	}
	so := serverOptions{probeBatchTimeout: probeBatchMaxTimeout}
	WithProviderProbeTimeoutForTest(30 * time.Second)(&so)
	if so.probeBatchTimeout != probeBatchMaxTimeout {
		t.Fatalf("test timeout override exceeded 10s cap: %v", so.probeBatchTimeout)
	}
	adminTok, adminCSRF := m6ProbeAdmin(t, srv)

	var active, maxActive, totalHits atomic.Int32
	started := make(chan struct{}, 32)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseAll()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalHits.Add(1)
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
		active.Add(-1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()

	ids := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		p := m6ProbeProvider(t, st, "m6-probe-conc-"+string(rune('a'+i)), upstream.URL, "sk-m6-conc", true)
		ids = append(ids, p.ID)
	}
	mkBody := func(subset []string) string {
		b, _ := json.Marshal(map[string]any{"provider_ids": subset})
		return string(b)
	}
	type batchOut struct {
		rec *httptest.ResponseRecorder
	}
	runBatch := func(body string) <-chan batchOut {
		ch := make(chan batchOut, 1)
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/providers/probe-batch", strings.NewReader(body))
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
			req.Header.Set(auth.CSRFHeaderName, adminCSRF)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			ch <- batchOut{rec: rec}
		}()
		return ch
	}
	// Two concurrent batch requests share the server-wide semaphore of 4.
	batchA := runBatch(mkBody(ids[:4]))
	batchB := runBatch(mkBody(ids[4:]))

	for i := 0; i < 4; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatalf("expected 4 concurrent probes to start, only %d started", i)
		}
	}
	select {
	case <-started:
		t.Fatal("more than 4 probes ran concurrently across shared server semaphore")
	case <-time.After(150 * time.Millisecond):
	}
	releaseAll()
	for i, ch := range []<-chan batchOut{batchA, batchB} {
		select {
		case out := <-ch:
			if out.rec.Code != http.StatusOK {
				t.Fatalf("batch %d status=%d body=%s", i, out.rec.Code, out.rec.Body.String())
			}
			results := m6ProbeDecodeResults(t, out.rec.Body.Bytes())
			if len(results) != 4 {
				t.Fatalf("batch %d results=%+v", i, results)
			}
			for id, res := range results {
				if !res.OK || res.ProviderID != id {
					t.Fatalf("batch %d provider %s result=%+v", i, id, res)
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("batch %d did not complete after release", i)
		}
	}
	if got := maxActive.Load(); got != 4 {
		t.Fatalf("max concurrent probes=%d want 4", got)
	}
	if got := totalHits.Load(); got != 8 {
		t.Fatalf("total upstream hits=%d want 8", got)
	}
}

func TestM6ProbeBatchTimeoutAfterAcquireAndCancellation(t *testing.T) {
	t.Run("timeout per provider after acquire", func(t *testing.T) {
		srv, st := m6ProbeOpenServer(t, WithProviderProbeTimeoutForTest(120*time.Millisecond))
		adminTok, adminCSRF := m6ProbeAdmin(t, srv)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()
		for i := 0; i < 5; i++ {
			m6ProbeProvider(t, st, "m6-probe-timeout-"+string(rune('a'+i)), upstream.URL, "sk-m6-timeout-secret", true)
		}
		start := time.Now()
		rec := m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, adminTok, adminCSRF, http.StatusOK)
		elapsed := time.Since(start)
		if elapsed < 180*time.Millisecond || elapsed > 2*time.Second {
			t.Fatalf("expected two timeout waves (~240ms) for 5 providers at concurrency 4, got %v", elapsed)
		}
		results := m6ProbeDecodeResults(t, rec.Body.Bytes())
		if len(results) != 5 {
			t.Fatalf("expected 5 timeout failure results, got %+v", results)
		}
		for id, res := range results {
			if res.OK || res.StatusCode != http.StatusServiceUnavailable || res.Error == "" || res.ProviderID != id {
				t.Fatalf("timeout result mismatch for %s: %+v", id, res)
			}
		}
		if strings.Contains(rec.Body.String(), "sk-m6-timeout-secret") {
			t.Fatalf("timeout response leaked provider secret: %s", rec.Body.String())
		}
	})

	t.Run("request cancellation releases semaphore", func(t *testing.T) {
		srv, st := m6ProbeOpenServer(t)
		adminTok, adminCSRF := m6ProbeAdmin(t, srv)
		started := make(chan struct{}, 16)
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			started <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer upstream.Close()
		for i := 0; i < 5; i++ {
			m6ProbeProvider(t, st, "m6-probe-cancel-"+string(rune('a'+i)), upstream.URL, "sk-m6-cancel-secret", true)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/providers/probe-batch", strings.NewReader(`{}`))
		req = req.WithContext(ctx)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminCSRF)
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		go func() {
			srv.ServeHTTP(rec, req)
			close(done)
		}()
		for i := 0; i < 4; i++ {
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatalf("cancellation test: only %d probes started", i)
			}
		}
		cancelStart := time.Now()
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("probe-batch did not stop promptly after request cancellation")
		}
		if elapsed := time.Since(cancelStart); elapsed > time.Second {
			t.Fatalf("cancellation took too long: %v", elapsed)
		}
		if got := len(srv.probeSem); got != 0 {
			t.Fatalf("semaphore slots leaked after cancellation: %d", got)
		}
		if rec.Code == http.StatusOK {
			results := m6ProbeDecodeResults(t, rec.Body.Bytes())
			if len(results) != 5 {
				t.Fatalf("canceled batch results=%+v", results)
			}
			for id, res := range results {
				if res.OK {
					t.Fatalf("canceled probe %s unexpectedly succeeded: %+v", id, res)
				}
			}
		}
		if strings.Contains(rec.Body.String(), "sk-m6-cancel-secret") {
			t.Fatalf("canceled response leaked provider secret: %s", rec.Body.String())
		}
	})
}

func TestM6ProbeBatchStrictBodyRejectsBadSelections(t *testing.T) {
	srv, st := m6ProbeOpenServer(t)
	adminTok, adminCSRF := m6ProbeAdmin(t, srv)
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer upstream.Close()
	p := m6ProbeProvider(t, st, "m6-probe-strict", upstream.URL, "sk-m6-strict", true)

	badBodies := []string{
		`null`,
		`[]`,
		`"provider"`,
		`{"provider_ids":null}`,
		`{"provider_ids":"` + p.ID + `"}`,
		`{"provider_ids":[123]}`,
		`{"provider_ids":["` + p.ID + `",2]}`,
		`{"provider_ids":{"id":"` + p.ID + `"}}`,
		`{"provider_ids":["` + p.ID + `"],"unknown_field":true}`,
		`{"provider_ids":["` + p.ID + `"]} {}`,
		`{"provider_ids":["` + p.ID + `"]} trailing`,
		`{"provider_ids":["` + p.ID + `"]`,
		`{"provider_ids":["` + p.ID + `"],"pad":"` + strings.Repeat("x", maxProbeBatchBodyBytes+64) + `"}`,
	}
	for _, body := range badBodies {
		rec := m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", body, adminTok, adminCSRF, http.StatusBadRequest)
		if strings.Contains(rec.Body.String(), p.ID) {
			t.Fatalf("rejected body leaked provider id: %s", rec.Body.String())
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("rejected probe selections must not execute probes, got %d hits", got)
	}

	// Omitted body and {} remain the explicit all-enabled contract.
	rec := m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", `{}`, adminTok, adminCSRF, http.StatusOK)
	results := m6ProbeDecodeResults(t, rec.Body.Bytes())
	if len(results) != 1 || !results[p.ID].OK {
		t.Fatalf("{} all-enabled probe mismatch: %+v", results)
	}
	m6ProbeRequest(t, srv, http.MethodPost, "/api/v1/admin/providers/probe-batch", "", adminTok, adminCSRF, http.StatusOK)
	if got := hits.Load(); got != 2 {
		t.Fatalf("valid {} and omitted bodies should probe once each, hits=%d", got)
	}
}
