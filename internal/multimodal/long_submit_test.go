package multimodal

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestLongSubmitRenewsLeaseBeyondPollPass(t *testing.T) {
	t.Run("adapter requires async", func(t *testing.T) {
		testLongSubmitLease(t, "async:true,long_submit:true", false, false)
	})
	t.Run("caller opts into async", func(t *testing.T) {
		testLongSubmitLease(t, "async:false", true, false)
	})
	t.Run("synchronous adapter", func(t *testing.T) {
		testLongSubmitLease(t, "async:false", false, true)
	})
}

func testLongSubmitLease(t *testing.T, submitMode string, preferAsync, inline bool) {
	t.Helper()
	var calls atomic.Int32
	entered := make(chan struct{}, 1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
		}
		select {
		case <-time.After(850 * time.Millisecond):
			_, _ = io.WriteString(w, "{}")
		case <-r.Context().Done():
			t.Error("upstream cancelled before finishing")
		}
	}))
	defer up.Close()
	e := setupEnv(t, up.URL, "", true, 8)
	e.svc.leaseDuration = 450 * time.Millisecond
	ctx := t.Context()
	source := `module.exports = {
	  manifest: function(){return {id:"long-fixture",version:"1",modality:"audio",endpoints:["/v1/audio/generations"],` + submitMode + `,submit_timeout_sec:2,timeout_sec:5}},
	  submit: function(ctx){
	    host.http.request({method:"POST", url:ctx.provider.base_url, timeout_ms:1800});
	    return {status:"completed", result:{ok:true}, usage:{audio_ms:12}};
	  },
	  normalizeUsage: function(ctx){return ctx.raw_usage}
	};`
	if _, err := e.st.UpsertPlugin(ctx, domain.Actor{UserID: "fixture"}, domain.PluginBundle{
		ID: "long-fixture", Version: "1", Modality: domain.ModalityAudio, ManifestJSON: "{}", SourceJS: source, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	m, err := e.st.UpsertModel(ctx, domain.Model{ID: "lease-audio", Modality: domain.ModalityAudio, Enabled: true,
		BillingMode: domain.BillingItems, RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1,"tiers":[{"price_micro":3}]}]}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: e.prov.ID, UpstreamModel: "test", PluginID: "long-fixture", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	req := SubmitRequest{
		RequestID: "lease-fixture", Auth: e.authCtx, Model: m, Endpoint: "/v1/audio/generations", Payload: map[string]any{"input": "test"},
		PreferAsync: preferAsync,
	}
	var taskID string
	inlineResult := make(chan error, 1)
	if inline {
		go func() {
			res, err := e.svc.Submit(ctx, req)
			if err == nil && (res.Async || res.Task.Status != domain.TaskCompleted) {
				err = domain.ErrConflict
			}
			inlineResult <- err
		}()
	} else {
		res, err := e.svc.Submit(ctx, req)
		if err != nil || !res.Async {
			t.Fatal("expected queued task", err)
		}
		taskID = res.Task.ID
		tick, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		err = e.svc.processOnce(tick, ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("long submit did not start")
	}
	if inline {
		tasks, err := e.st.ListAsyncTasks(ctx, req.Auth.User.ID, "", 1)
		if err != nil || len(tasks) != 1 {
			t.Fatal("inline task missing", err)
		}
		taskID = tasks[0].ID
	}
	get := func() domain.AsyncTask {
		t.Helper()
		task, err := e.st.GetAsyncTask(ctx, taskID, false)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first := get()
	if first.LeaseUntil == nil || first.Status != domain.TaskSubmitting {
		t.Fatal("no submitting lease")
	}
	renewed := false
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		task := get()
		if task.LeaseUntil != nil && task.LeaseUntil.After(*first.LeaseUntil) {
			renewed = true
		}
		if task.Status.IsTerminal() {
			if !renewed || task.Status != domain.TaskCompleted || calls.Load() != 1 {
				t.Fatalf("lease lifecycle: renewed=%t status=%s calls=%d", renewed, task.Status, calls.Load())
			}
			if inline {
				select {
				case err := <-inlineResult:
					if err != nil {
						t.Fatal("inline completion failed", err)
					}
				case <-time.After(time.Second):
					t.Fatal("inline completion did not return")
				}
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("long task did not complete")
}
