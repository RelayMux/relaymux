package multimodal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM10PollerDoesNotSerializeDueTasks(t *testing.T) {
	var submits atomic.Int64
	slowStarted, fastStarted, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST":
			_, _ = fmt.Fprintf(w, `{"request_id":"job%d"}`, submits.Add(1))
		case strings.Contains(r.URL.Path, "job1/status"):
			close(slowStarted)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			_, _ = io.WriteString(w, `{"status":"IN_PROGRESS"}`)
		case strings.Contains(r.URL.Path, "job2/status"):
			close(fastStarted)
			_, _ = io.WriteString(w, `{"status":"IN_PROGRESS"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	env := setupEnv(t, upstream.URL, "", true, 8)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	now := time.Now().UTC()
	env.svc.nowFn = func() time.Time { return now }
	for i := range 2 {
		if _, err := env.svc.Submit(ctx, SubmitRequest{RequestID: fmt.Sprintf("poll-%d", i), Model: env.model, Auth: env.authCtx,
			Endpoint: "/v1/videos", Payload: map[string]any{"prompt": "fixture", "duration": 5}, PreferAsync: true}); err != nil {
			t.Fatal(err)
		}
		if err := env.svc.ProcessOnce(ctx); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
	}
	now = now.Add(10 * time.Second)
	done := make(chan error, 1)
	go func() { done <- env.svc.ProcessOnce(ctx) }()
	defer func() {
		close(release)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("slow poll did not start")
	}
	select {
	case <-fastStarted:
	case <-time.After(time.Second):
		t.Fatal("slow poll blocked an independent due poll")
	}
}

func TestM10BackgroundSubmitsWhileEarlierPollWaits(t *testing.T) {
	var submits atomic.Int64
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	slow, queued, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			n := submits.Add(1)
			if n == 2 {
				close(queued)
			}
			_, _ = fmt.Fprintf(w, `{"request_id":"job%d"}`, n)
		case strings.Contains(r.URL.Path, "job1/status"):
			close(slow)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			_, _ = io.WriteString(w, `{"status":"IN_PROGRESS"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	env := setupEnv(t, upstream.URL, "", true, 8)
	env.svc.nowFn = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	WithPollInterval(20 * time.Millisecond)(env.svc)
	WithPollConcurrency(1)(env.svc)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	submit := func(id string) {
		t.Helper()
		if _, err := env.svc.Submit(ctx, SubmitRequest{RequestID: id, Auth: env.authCtx, Model: env.model, Endpoint: "/v1/videos", PreferAsync: true,
			Payload: map[string]any{"prompt": "fixture", "duration": 5}}); err != nil {
			t.Fatal(err)
		}
	}
	submit("older-task")
	if err := env.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	clock.Add(int64(10 * time.Second))
	done := make(chan struct{})
	go func() { defer close(done); env.svc.Run(ctx) }()
	defer func() { cancel(); close(release); <-done }()
	select {
	case <-slow:
	case <-time.After(3 * time.Second):
		t.Fatal("earlier poll did not start")
	}
	submit("later-task")
	select {
	case <-queued:
	case <-time.After(2 * time.Second):
		t.Fatal("background submit lane waited for an earlier poll")
	}
}

func TestM10AsyncAdmissionPrefersAvailableProvider(t *testing.T) {
	env := setupEnv(t, "http://127.0.0.1:1", "", true, 8)
	ctx := t.Context()
	first := env.prov
	first.MaxConcurrency = 1
	if _, err := env.st.UpdateProvider(ctx, first, true); err != nil {
		t.Fatal(err)
	}
	second, err := env.st.CreateProvider(ctx, domain.Provider{Name: "fallback", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "http://127.0.0.1:2", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	base, err := env.st.ListRoutesForModel(ctx, env.model.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	route := base[0].Route
	route.ID, route.ProviderID, route.Priority = "", second.ID, route.Priority+1
	if _, err := env.st.CreateRoute(ctx, route); err != nil {
		t.Fatal(err)
	}
	release := env.svc.router.AcquireProviderSlot(first.ID, 1)
	defer release()
	result, err := env.svc.Submit(ctx, SubmitRequest{RequestID: "slot-failover", Model: env.model, Auth: env.authCtx,
		Endpoint: "/v1/videos", Payload: map[string]any{"prompt": "fixture", "duration": 5}, PreferAsync: true})
	if err != nil {
		t.Fatal(err)
	}
	task, err := env.st.GetAsyncTask(ctx, result.Task.ID, false)
	if err != nil || task.ProviderID != second.ID {
		t.Fatalf("task did not fail over from saturated provider: %+v %v", task, err)
	}
}

func TestM10SynchronousSubmitFailsOverAndReleasesSlot(t *testing.T) {
	var submitted atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/fallback/") {
			t.Errorf("unexpected request to saturated primary: %s", r.URL.Path)
		}
		submitted.Add(1)
		_, _ = io.WriteString(w, `{"data":[{"b64_json":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jY8sAAAAASUVORK5CYII="}]}`)
	}))
	defer upstream.Close()
	env := setupEnv(t, upstream.URL+"/primary", upstream.URL, true, 8)
	ctx := t.Context()
	first := env.prov
	first.MaxConcurrency = 1
	if _, err := env.st.UpdateProvider(ctx, first, true); err != nil {
		t.Fatal(err)
	}
	second, err := env.st.CreateProvider(ctx, domain.Provider{Name: "image fallback", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: upstream.URL + "/fallback", MaxConcurrency: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	model, err := env.st.UpsertModel(ctx, domain.Model{ID: "image-slots", Modality: domain.ModalityImage,
		BillingMode: domain.BillingPerCall, FixedMicro: 50_000, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, provider := range []domain.Provider{first, second} {
		if _, e := env.st.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID,
			Priority: i, UpstreamModel: "test-image", PluginID: "openai-images", Enabled: true}); e != nil {
			t.Fatal(e)
		}
	}
	primary := env.svc.router.AcquireProviderSlot(first.ID, 1)
	defer primary()
	backup := env.svc.router.AcquireProviderSlot(second.ID, 1)
	defer backup()
	req := SubmitRequest{RequestID: "image-limited", Auth: env.authCtx, Model: model, Endpoint: "/v1/images/generations", Payload: map[string]any{"prompt": "fixture"}}
	if _, err := env.svc.Submit(ctx, req); !errors.Is(err, domain.ErrConcurrencyLimited) {
		t.Fatalf("all channels saturated: %v", err)
	}
	if _, err := env.st.GetHold(ctx, req.RequestID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("saturated request created a hold: %v", err)
	}
	backup()
	req.RequestID = "image-fallback"
	result, err := env.svc.Submit(ctx, req)
	if err != nil || result.Task.Status != domain.TaskCompleted || submitted.Load() != 1 {
		t.Fatalf("sync fallback did not settle exactly once: %+v, %v (%d submits)", result, err, submitted.Load())
	}
	if !env.svc.router.ProviderSlotAvailable(second.ID, 1) {
		t.Fatal("synchronous submission leaked its slot")
	}
}

func TestM10QueuedSaturationReleasesLeaseWithoutSubmitting(t *testing.T) {
	var submits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		submits.Add(1)
		_, _ = io.WriteString(w, `{"request_id":"retry-ok"}`)
	}))
	defer upstream.Close()
	env := setupEnv(t, upstream.URL, "", true, 8)
	ctx := t.Context()
	provider := env.prov
	provider.MaxConcurrency = 1
	if _, err := env.st.UpdateProvider(ctx, provider, true); err != nil {
		t.Fatal(err)
	}
	release := env.svc.router.AcquireProviderSlot(provider.ID, 1)
	defer release()
	out, err := env.svc.Submit(ctx, SubmitRequest{RequestID: "queued-at-capacity", Auth: env.authCtx, Model: env.model,
		Endpoint: "/v1/videos", PreferAsync: true, Payload: map[string]any{"prompt": "fixture", "duration": 5}})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	task, err := env.st.GetAsyncTask(ctx, out.Task.ID, false)
	if err != nil || task.Status != domain.TaskQueued || task.LeaseUntil != nil || submits.Load() != 0 {
		t.Fatalf("saturated queued task did not retain eligibility: %+v %v", task, err)
	}
	release()
	if err := env.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	task, err = env.st.GetAsyncTask(ctx, out.Task.ID, false)
	if err != nil || task.Status != domain.TaskInProgress || submits.Load() != 1 {
		t.Fatalf("queued submission was not retried exactly once: %+v %v", task, err)
	}
}
