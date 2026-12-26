package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18StatusRequestOutcomes(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { srv, st := openM1TestServer(t); exerciseStatusOutcomes(t, srv, st) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { srv, st := openM18PostgresServer(t, dsn); exerciseStatusOutcomes(t, srv, st) })
	}
}

func exerciseStatusOutcomes(t *testing.T, srv *Server, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\n")
			w.(http.Flusher).Flush()
			if strings.Contains(string(body), "interruption") {
				return
			}
			time.Sleep(5 * time.Millisecond)
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\ndata: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	defer upstream.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(503) }))
	defer bad.Close()
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "public-test", "private-upstream")
	model, err := st.GetModel(ctx, "public-test")
	if err != nil {
		t.Fatal(err)
	}
	model.VisibleInStorefront = true
	model.DisplayName = "Test model"
	model, err = st.UpsertModel(ctx, model)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.CreateProvider(ctx, domain.Provider{Name: "internal-test", BaseURL: bad.URL, ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: first.ID, Priority: 1, UpstreamModel: "hidden-route", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.UpsertModel(ctx, domain.Model{ID: "unavailable", Enabled: true, VisibleInStorefront: true, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1}); err != nil {
		t.Fatal(err)
	}
	call := func(body string) int {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		return w.Code
	}
	if code := call(`{"model":"unavailable","messages":[{"role":"user","content":"test"}]}`); code != 503 {
		t.Fatal(code)
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected probe")
	}
	if code := call(`{"model":"public-test","messages":[{"role":"user","content":"ok"}]}`); code != 200 || calls.Load() != 2 {
		t.Fatal(code, calls.Load())
	}
	for _, text := range []string{"interruption", "complete"} {
		if code := call(`{"model":"public-test","stream":true,"messages":[{"role":"user","content":"` + text + `"}]}`); code != 200 {
			t.Fatal(code)
		}
	}
	var site string
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT site FROM public_status_requests LIMIT 1").Scan(&site); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(time.Minute).Truncate(time.Minute)
	samples, err := st.StatusSamples(ctx, site, at)
	if err != nil || len(samples) != 4 {
		t.Fatal(samples, err)
	}
	var failures, generated int
	for _, v := range samples {
		if v.Failed {
			failures++
		}
		if v.GenerationMS > 0 {
			generated++
		}
	}
	if failures != 2 || generated != 1 {
		t.Fatal(samples)
	}
	if other, err := st.StatusSamples(ctx, "another.example.test", at); err != nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	image, err := st.UpsertModel(ctx, domain.Model{ID: "image-test", Enabled: true, VisibleInStorefront: true, Modality: domain.ModalityImage, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: image.ID, ProviderID: first.ID, UpstreamModel: "hidden-route", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	user := mustUserIDForKey(t, srv, key)
	keys, err := st.ListAPIKeys(ctx, user)
	if err != nil || len(keys) != 1 {
		t.Fatal(err)
	}
	for i, state := range []domain.AsyncTaskStatus{domain.TaskFailed, domain.TaskCancelled, domain.TaskCompleted} {
		req := []string{"failed", "cancelled", "complete"}[i]
		task, _, err := st.AdmitAsyncTask(store.WithStatusSite(ctx, site), store.AdmitTaskRequest{Task: domain.AsyncTask{UserID: user, APIKeyID: keys[0].ID, ModelID: image.ID, ProviderID: first.ID, RouteID: route.ID, Modality: image.Modality, Endpoint: "/v1/images/generations"}, Hold: store.HoldRequest{RequestID: req, UserID: user, APIKeyID: keys[0].ID, ModelID: image.ID, HoldMicro: 1}, MaxAsyncTasks: 10})
		if err != nil {
			t.Fatal(err)
		}
		if state == domain.TaskCompleted {
			if ok, err := st.TransitionTaskSubmitting(ctx, task.ID, time.Now().Add(time.Minute)); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		code := []int{504, 499, 200}[i]
		failure := []string{"task_timeout", "task_cancelled", ""}[i]
		rec := domain.UsageRecord{RequestID: req, UserID: user, APIKeyID: keys[0].ID, ModelID: image.ID, RouteID: route.ID, ProviderID: first.ID, Protocol: domain.ProtocolOpenAIChat, StatusCode: code, ErrorCode: failure, DurationMs: 800}
		if ok, err := st.FinalizeAsyncTask(ctx, store.FinalizeTaskRequest{TaskID: task.ID, Usage: rec, ReleaseHold: state != domain.TaskCompleted, Status: state}); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	at = time.Now().UTC().Add(time.Minute).Truncate(time.Minute)
	samples, err = st.StatusSamples(ctx, site, at)
	if err != nil || len(samples) != 6 {
		t.Fatal(samples, err)
	}
	var asyncFailed, asyncSuccess int
	for _, sample := range samples {
		if sample.ModelID != image.ID {
			continue
		}
		if sample.Failed {
			asyncFailed++
		} else if sample.Duration == 800 {
			asyncSuccess++
		}
	}
	if asyncFailed != 1 || asyncSuccess != 1 {
		t.Fatal(samples)
	}
	before := calls.Load()
	if err := srv.gatherStatus(ctx, at); err != nil {
		t.Fatal(err)
	}
	snap, err := st.StatusSnapshot(ctx, site)
	if err != nil || snap.Policy != domain.StatusPolicy {
		t.Fatal(snap.Policy, err)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-upstream", "internal-test", "hidden-route", "upstream_stream_error", "sk-up-secret"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("private field leaked")
		}
	}
	if before != calls.Load() {
		t.Fatal("status probe invoked paid inference")
	}
	model.VisibleInStorefront = false
	if _, err := st.UpsertModel(ctx, model); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/v1/public/status/v1", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"id":"gateway"`) || !strings.Contains(w.Body.String(), `"id":"model:image-test"`) {
		t.Fatal("withdrawal lost remaining status")
	}
	if strings.Contains(w.Body.String(), "Test model") {
		t.Fatal("withdrawn model in status snapshot")
	}
	etag := w.Header().Get("ETag")
	if etag == "" || w.Header().Get("Cache-Control") != "private, no-cache" || !strings.Contains(w.Header().Get("Vary"), "Host") {
		t.Fatalf("unexpected cache headers: etag=%q cc=%q vary=%q", etag, w.Header().Get("Cache-Control"), w.Header().Get("Vary"))
	}
	r304 := httptest.NewRequest("GET", "/api/v1/public/status/v1", nil)
	r304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	srv.ServeHTTP(w304, r304)
	if w304.Code != http.StatusNotModified || w304.Body.Len() != 0 {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d len=%d", w304.Code, w304.Body.Len())
	}
}

func TestM18StatusReplayThresholds(t *testing.T) {
	samples := make([]store.StatusSample, 10)
	for i := range samples {
		samples[i] = store.StatusSample{ModelID: "text", Modality: domain.ModalityLLM, Streaming: true, TTFT: 200, Output: 4, GenerationMS: 100}
	}
	baseline := make([]int64, 30)
	for i := range baseline {
		baseline[i] = 100
	}
	check := func(input []store.StatusSample, prior []int64, want string) {
		t.Helper()
		c := inferenceStatus("model:text", "Text", "llm", input, prior)
		if c.State != want {
			t.Fatalf("status %s, expected %s", c.State, want)
		}
	}
	check(samples[:9], baseline, domain.StatusUnknown)
	check(samples, baseline[:29], domain.StatusNormal)
	check(samples, baseline, domain.StatusDegraded)
	samples[0].Failed = true
	check(samples, nil, domain.StatusDegraded)
	for i := range samples {
		samples[i].Failed = true
	}
	check(samples, nil, domain.StatusOutage)
	for i := range samples {
		samples[i].Failed = false
	}
	samples[0].GenerationMS = 0
	c := inferenceStatus("model:text", "Text", "llm", samples, nil)
	if c.Metrics.OutputTPS == nil || *c.Metrics.OutputTPS != 40 || *c.Metrics.FirstTokenMS != 200 {
		t.Fatal(c.Metrics)
	}
	for i := range samples {
		samples[i].GenerationMS = 0
	}
	if c := inferenceStatus("model:text", "Text", "llm", samples, nil); c.Metrics.OutputTPS != nil {
		t.Fatal("invented generation speed")
	}
}

func TestM18StatusGroupReaggregation(t *testing.T) {
	models := []domain.PublicModelStatus{{ID: "a", Modality: domain.ModalityLLM}, {ID: "b", Modality: domain.ModalityLLM}}
	samples := []store.StatusSample{}
	for i := range 110 {
		sample := store.StatusSample{ModelID: "a", Modality: domain.ModalityLLM, Streaming: true, TTFT: 500}
		if i >= 10 {
			sample.ModelID = "b"
			sample.TTFT = 100
		}
		samples = append(samples, sample)
	}
	components := statusComponents(nil, models, samples, nil)
	if group := components[2]; group.Metrics.FirstTokenMS == nil || *group.Metrics.FirstTokenMS != 100 {
		t.Fatal(group)
	}
	for i := range 10 {
		samples[i].Failed = true
	}
	components = statusComponents(nil, models, samples, nil)
	if components[0].State != domain.StatusOutage || components[1].State != domain.StatusNormal || components[2].State != domain.StatusDegraded {
		t.Fatal(components)
	}
}
