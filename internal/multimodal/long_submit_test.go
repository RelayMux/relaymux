package multimodal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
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
	"github.com/RelayMux/relaymux/internal/router"
)

func TestGeminiImageSubmitHostsPNGAfterOldBudget(t *testing.T) {
	for _, tc := range []struct {
		name, budget string
	}{{"new manifest", "90"}, {"installed manifest without budget", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			testImageAfterOldBudget(t, tc.budget)
		})
	}
}

func testImageAfterOldBudget(t *testing.T, budget string) {
	t.Helper()
	fixture := newImageSubmitFixture(t, 23*time.Second, 3500*time.Millisecond, http.StatusOK)
	if budget == "" {
		fixture.setBudget(t, budget)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	started := time.Now()
	result, err := fixture.env.svc.Submit(ctx, fixture.req)
	if err != nil || result.Task.Status != domain.TaskCompleted {
		usage, _, _ := fixture.env.st.GetUsageByRequestID(ctx, fixture.req.RequestID)
		var staging int
		_ = fixture.env.st.SQLDB().QueryRowContext(ctx,
			"SELECT COUNT(*) FROM media_assets WHERE status='staging' AND size_bytes=0 AND sha256=''").Scan(&staging)
		t.Fatalf("image submit failed: err=%v HTTP=%d code=%s unfinalized staging=%d", err, usage.StatusCode, usage.ErrorCode, staging)
	}
	if time.Since(started) <= 25*time.Second {
		t.Fatal("fixture did not cross the old shared I/O limit")
	}
	assets, err := fixture.env.st.ListMediaAssetsByTask(ctx, fixture.req.Auth.User.ID, result.Task.ID, time.Now())
	if err != nil || len(assets) != 1 {
		t.Fatalf("expected one deliverable asset: count=%d err=%v", len(assets), err)
	}
	opened, err := fixture.env.media.OpenAssetForUser(ctx, assets[0].ID, fixture.req.Auth.User.ID)
	if err != nil {
		t.Fatal("could not download deliverable", err)
	}
	defer opened.Stream.Body.Close()
	data, err := io.ReadAll(opened.Stream.Body)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatal("hosted PNG is not fully decodable", err)
	}
	if assets[0].SizeBytes != int64(len(data)) || assets[0].SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) ||
		!bytes.Equal(data, fixture.png) {
		t.Fatal("hosted bytes and metadata do not match")
	}
	fixture.assertBilling(t, 17, http.StatusOK, "")
}

type imageSubmitFixture struct {
	env     *testEnv
	req     SubmitRequest
	png     []byte
	calls   *atomic.Int64
	puts    *atomic.Int64
	deletes *atomic.Int64
	started <-chan struct{}
}

const mediaLogCanary = "private-fixture-credential https://example.test/object?sig=fixture-signature inline-image-canary"

func newImageSubmitFixture(t *testing.T, upstreamDelay, putDelay time.Duration, putStatus int) imageSubmitFixture {
	t.Helper()
	var imageBytes bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 30, G: 60, B: 90, A: 255})
	if err := png.Encode(&imageBytes, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := imageBytes.Bytes()
	var calls, puts, deletes atomic.Int64
	started := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(upstreamDelay):
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"%s"}}]}}]}`, base64.StdEncoding.EncodeToString(pngBytes))
	}))
	t.Cleanup(upstream.Close)
	var mu sync.Mutex
	objects := map[string][]byte{}
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			puts.Add(1)
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			objects[r.URL.Path] = data // Simulate an object accepted before the response arrives.
			mu.Unlock()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(putDelay):
			}
			if putStatus >= 400 {
				http.Error(w, mediaLogCanary, putStatus)
				return
			}
			w.WriteHeader(putStatus)
		case http.MethodGet:
			mu.Lock()
			data, ok := objects[r.URL.Path]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(data)
		case http.MethodDelete:
			deletes.Add(1)
			mu.Lock()
			delete(objects, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(s3.Close)
	e := setupEnv(t, upstream.URL, s3.URL, true, 10)
	model, err := e.st.UpsertModel(t.Context(), domain.Model{
		ID: "nano-banana-3", Modality: domain.ModalityImage, Enabled: true,
		BillingMode: domain.BillingItems, RetailSpecJSON: `{"v":1,"items":[{"meter":"images","basis":1,"tiers":[{"price_micro":17}]}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateRoute(t.Context(), domain.ModelRoute{
		ModelID: model.ID, ProviderID: e.prov.ID, UpstreamModel: "gemini-image-fixture", PluginID: "gemini-image", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	return imageSubmitFixture{env: e, png: pngBytes, calls: &calls, puts: &puts, deletes: &deletes, started: started, req: SubmitRequest{
		RequestID: "image-budget-fixture", Auth: e.authCtx, Model: model,
		Endpoint: "/v1/images/generations", Payload: map[string]any{"prompt": "test image"},
	}}
}

func (f imageSubmitFixture) setBudget(t *testing.T, budget string) {
	t.Helper()
	bundle, err := f.env.st.GetPlugin(t.Context(), "gemini-image")
	if err != nil {
		t.Fatal(err)
	}
	replacement := ""
	if budget != "" {
		replacement = `,"submit_timeout_sec":` + budget
	}
	updated := strings.Replace(bundle.SourceJS, `,"submit_timeout_sec":90`, replacement, 1)
	if updated == bundle.SourceJS {
		t.Fatal("expected the bundled submit budget")
	}
	version := "1.0.0"
	if budget != "" {
		version = "test-short-budget"
	}
	bundle.SourceJS = strings.Replace(updated, `"version":"`+bundle.Version+`"`, `"version":"`+version+`"`, 1)
	bundle.Version = version
	if _, err := f.env.st.UpsertPlugin(t.Context(), domain.Actor{UserID: "fixture"}, bundle); err != nil {
		t.Fatal(err)
	}
}

func (f imageSubmitFixture) assertBilling(t *testing.T, charge int64, status int, code string) {
	t.Helper()
	usage, _, err := f.env.st.GetUsageByRequestID(t.Context(), f.req.RequestID)
	user, userErr := f.env.st.GetUserByID(t.Context(), f.req.Auth.User.ID)
	if err != nil || userErr != nil || usage.ChargeMicro != charge || user.BalanceMicro != 50_000_000-charge ||
		usage.StatusCode != status || usage.ErrorCode != code {
		t.Fatalf("billing mismatch: charged=%d wallet=%d HTTP=%d code=%s err=%v userErr=%v",
			usage.ChargeMicro, user.BalanceMicro, usage.StatusCode, usage.ErrorCode, err, userErr)
	}
}

func TestGeminiImageStagingFailuresRecordPhaseAndReleaseHold(t *testing.T) {
	for _, tc := range []struct {
		name, phase, category, code, status string
		putStatus, usageStatus              int
		timeout                             bool
	}{
		{"upload error", "object_upload", "storage", "media_stage_failed", "expired", 503, 502, false},
		{"database error", "db_mark_ready", "database", "media_stage_failed", "deleted", 200, 502, false},
		{"submit budget exhausted", "object_upload", "timeout", "task_timeout", "expired", 200, 504, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			putDelay := 35 * time.Millisecond
			if tc.timeout {
				putDelay = 3 * time.Second
			}
			f := newImageSubmitFixture(t, 25*time.Millisecond, putDelay, tc.putStatus)
			if tc.timeout {
				f.setBudget(t, "1")
			}
			if tc.phase == "db_mark_ready" {
				_, err := f.env.st.SQLDB().ExecContext(t.Context(), `CREATE TRIGGER reject_ready BEFORE UPDATE OF status ON media_assets
					WHEN NEW.status = 'ready' BEGIN SELECT RAISE(ABORT, '`+mediaLogCanary+`'); END`)
				if err != nil {
					t.Fatal(err)
				}
			}
			var logs bytes.Buffer
			f.env.svc.logger = slog.New(slog.NewJSONHandler(&logs, nil))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			start := time.Now()
			if _, err := f.env.svc.Submit(ctx, f.req); !errors.Is(err, domain.ErrPluginError) {
				t.Fatalf("expected failed submission, got %v", err)
			}
			if tc.timeout {
				elapsed := time.Since(start)
				if elapsed < time.Second || elapsed > 2500*time.Millisecond {
					t.Fatalf("submit did not respect its finite budget: %s", elapsed)
				}
			}
			tasks, err := f.env.st.ListAsyncTasks(ctx, f.req.Auth.User.ID, "", 2)
			if err != nil || len(tasks) != 1 || tasks[0].Status != domain.TaskFailed || tasks[0].ErrorCode != tc.code {
				t.Fatal("failed submission did not reach its expected terminal state", err)
			}
			wantPuts, wantDeletes := int64(1), int64(1)
			wantAttempts := float64(1)
			wantHTTP := float64(0)
			if tc.putStatus == http.StatusServiceUnavailable {
				// Transient S3 5xx executes exactly one Seek(0) retry with a fresh key and cleans up both attempts.
				wantPuts, wantDeletes = 2, 2
				wantAttempts = 2
				wantHTTP = float64(http.StatusServiceUnavailable)
			}
			var assetCount int
			if err := f.env.st.SQLDB().QueryRowContext(ctx,
				"SELECT COUNT(*) FROM media_assets WHERE task_id=? AND status=?", tasks[0].ID, tc.status).Scan(&assetCount); err != nil || int64(assetCount) != wantPuts {
				t.Fatalf("asset cleanup rows mismatch: count=%d want=%d status=%s err=%v", assetCount, wantPuts, tc.status, err)
			}
			var assetID string
			if err := f.env.st.SQLDB().QueryRowContext(ctx,
				"SELECT id FROM media_assets WHERE task_id=? ORDER BY rowid DESC LIMIT 1", tasks[0].ID).Scan(&assetID); err != nil {
				t.Fatalf("query final asset id: %v", err)
			}
			if f.puts.Load() != wantPuts || f.deletes.Load() != wantDeletes {
				t.Fatalf("unexpected put/delete counts: puts=%d (want %d) deletes=%d (want %d)", f.puts.Load(), wantPuts, f.deletes.Load(), wantDeletes)
			}
			f.assertBilling(t, 0, tc.usageStatus, tc.code)
			assertImageStageLog(t, logs.Bytes(), f, tasks[0].ID, assetID, tc.phase, tc.category, wantAttempts, wantHTTP)
		})
	}
}

func assertImageStageLog(t *testing.T, logs []byte, f imageSubmitFixture, taskID, assetID, phase, category string, wantAttempts, wantHTTP float64) {
	t.Helper()
	for _, secret := range []string{"private-fixture-credential", "sig=fixture-signature", "inline-image-canary",
		"fal-test-secret", "SECRET", base64.StdEncoding.EncodeToString(f.png)} {
		if bytes.Contains(logs, []byte(secret)) {
			t.Fatal("staging logs disclosed protected data")
		}
	}
	var event map[string]any
	if err := json.Unmarshal(logs, &event); err != nil {
		t.Fatal("expected one structured staging failure", err)
	}
	for k, want := range map[string]string{"msg": "media staging failed", "request_id": f.req.RequestID,
		"task_id": taskID, "asset_id": assetID, "phase": phase, "error_category": category} {
		if event[k] != want {
			t.Fatalf("unexpected staging event field %s: got=%v want=%v", k, event[k], want)
		}
	}
	for field, minimum := range map[string]float64{"upstream_ms": 20, "download_ms": 0, "upload_ms": 30, "mark_ready_ms": 0} {
		if got, ok := event[field].(float64); !ok || got < minimum {
			t.Fatalf("missing or invalid phase duration %s: got=%v", field, event[field])
		}
	}
	if event["attempts"] != wantAttempts || event["http_status"] != wantHTTP {
		t.Fatalf("unexpected retry/status log fields: attempts=%v (want %v) http_status=%v (want %v)",
			event["attempts"], wantAttempts, event["http_status"], wantHTTP)
	}
}

func TestGeminiImageConcurrentReentrySubmitsAndSettlesOnce(t *testing.T) {
	f := newImageSubmitFixture(t, 400*time.Millisecond, 0, http.StatusOK)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	f.req.PreferAsync = true
	admitted, err := f.env.svc.Submit(ctx, f.req)
	if err != nil || !admitted.Async {
		t.Fatal("fixture task was not queued", err)
	}
	task, err := f.env.st.GetAsyncTask(ctx, admitted.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := f.env.st.GetPlugin(ctx, task.PluginID)
	if err != nil {
		t.Fatal(err)
	}
	route, err := f.env.st.GetRoute(ctx, task.RouteID)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := f.env.svc.plugins.Manifest(ctx, bundle.ID, bundle.SourceJS)
	if err != nil {
		t.Fatal(err)
	}
	submit := func() (domain.AsyncTask, error) {
		return f.env.svc.submitClaimedTask(ctx, task, bundle, router.Candidate{Provider: f.env.prov, Route: route}, manifest, f.req.Payload)
	}
	done := make(chan error, 1)
	go func() {
		got, err := submit()
		if err == nil && got.Status != domain.TaskCompleted {
			err = fmt.Errorf("unexpected original task status %s", got.Status)
		}
		done <- err
	}()
	select {
	case <-f.started:
	case <-ctx.Done():
		t.Fatal("original submission never reached the upstream")
	}
	if duplicate, err := submit(); err != nil || duplicate.ID != task.ID {
		t.Fatal("concurrent worker did not observe the existing task", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if duplicate, err := submit(); err != nil || duplicate.Status != domain.TaskCompleted {
		t.Fatal("terminal task could not be safely reread", err)
	}
	assets, err := f.env.st.ListMediaAssetsByTask(ctx, task.UserID, task.ID, time.Now())
	if err != nil || len(assets) != 1 || f.calls.Load() != 1 || f.puts.Load() != 1 {
		t.Fatal("duplicate processing produced another submission or asset", err)
	}
	f.assertBilling(t, 17, http.StatusOK, "")
}

func TestImagePendingMediaDecoupledFromSubmitTimeout(t *testing.T) {
	t.Run("succeeds beyond submit_timeout_sec using remaining task budget", func(t *testing.T) {
		f := newImageSubmitFixture(t, 150*time.Millisecond, 1500*time.Millisecond, http.StatusOK)
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(f.png)
		}))
		t.Cleanup(source.Close)
		f.req.Payload["fixture_media_url"] = source.URL
		bundle, err := f.env.st.GetPlugin(t.Context(), "gemini-image")
		if err != nil {
			t.Fatal(err)
		}
		bundle.ID = "pending-decoupled-fixture"
		bundle.Version = "pending-decoupled-fixture"
		bundle.SourceJS = `
			module.exports.manifest = function() { return {id:"pending-decoupled-fixture",version:"pending-decoupled-fixture",
				modality:"image",endpoints:["/v1/images/generations"],timeout_sec:60,submit_timeout_sec:1}; };
			module.exports.submit = function(ctx) {
				host.http.request({url:ctx.provider.base_url});
				return {status:"completed",pending_media:[{result_key:"image",url:ctx.request.fixture_media_url,content_type:"image/png"}],
					usage:{images:1}};
			};
			module.exports.normalizeUsage = function(ctx) { return ctx.raw_usage; };
		`
		if _, err := f.env.st.UpsertPlugin(t.Context(), domain.Actor{UserID: "fixture"}, bundle); err != nil {
			t.Fatal(err)
		}
		if _, err := f.env.st.SQLDB().ExecContext(t.Context(), `UPDATE model_routes SET plugin_id=? WHERE model_id=?`, bundle.ID, f.req.Model.ID); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		started := time.Now()
		res, err := f.env.svc.Submit(ctx, f.req)
		if err != nil || res.Task.Status != domain.TaskCompleted {
			t.Fatalf("expected pending media to finish beyond submit_timeout_sec=1s: res=%+v err=%v", res, err)
		}
		if elapsed := time.Since(started); elapsed <= time.Second {
			t.Fatalf("fixture did not exceed submit_timeout_sec: %s", elapsed)
		}
		if f.puts.Load() != 1 || f.deletes.Load() != 0 {
			t.Fatalf("unexpected put/delete counts: puts=%d deletes=%d", f.puts.Load(), f.deletes.Load())
		}
		f.assertBilling(t, 17, http.StatusOK, "")
	})

	t.Run("fails with task_timeout when task.TimeoutAt expires", func(t *testing.T) {
		f := newImageSubmitFixture(t, 150*time.Millisecond, 3*time.Second, http.StatusOK)
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(f.png)
		}))
		t.Cleanup(source.Close)
		f.req.Payload["fixture_media_url"] = source.URL
		bundle, err := f.env.st.GetPlugin(t.Context(), "gemini-image")
		if err != nil {
			t.Fatal(err)
		}
		bundle.Version = "pending-task-timeout-fixture"
		bundle.SourceJS = `
			module.exports.manifest = function() { return {id:"gemini-image",version:"pending-task-timeout-fixture",
				modality:"image",endpoints:["/v1/images/generations"],timeout_sec:1,submit_timeout_sec:1}; };
			module.exports.submit = function(ctx) {
				host.http.request({url:ctx.provider.base_url});
				return {status:"completed",pending_media:[{result_key:"image",url:ctx.request.fixture_media_url,content_type:"image/png"}],
					usage:{images:1}};
			};
		`
		if _, err := f.env.st.UpsertPlugin(t.Context(), domain.Actor{UserID: "fixture"}, bundle); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		defer cancel()
		if _, err := f.env.svc.Submit(ctx, f.req); !errors.Is(err, domain.ErrPluginError) {
			t.Fatalf("expected pending media to exhaust task timeout, got %v", err)
		}
		if f.puts.Load() != 1 || f.deletes.Load() != 1 {
			t.Fatalf("pending media did not enter custody and detached cleanup: puts=%d deletes=%d", f.puts.Load(), f.deletes.Load())
		}
		f.assertBilling(t, 0, http.StatusGatewayTimeout, "task_timeout")
	})
}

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
