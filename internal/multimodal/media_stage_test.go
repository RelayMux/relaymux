package multimodal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestStagePendingMediaTimesEachItemIndependently(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		time.Sleep(140 * time.Millisecond)
		_, _ = w.Write([]byte("audio-item"))
	}))
	defer upstream.Close()

	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()

	env := setupEnv(t, upstream.URL, s3Srv.URL, true, 10)
	env.media = media.NewService(env.st, env.svc.egress, media.WithTransferTimeouts(media.TransferTimeouts{
		MaxItemStageTime:    260 * time.Millisecond,
		FetchHeaderTimeout:  240 * time.Millisecond,
		DownloadIdleTimeout: 200 * time.Millisecond,
		UploadIdleTimeout:   200 * time.Millisecond,
		UploadCommitTimeout: 200 * time.Millisecond,
	}))
	env.svc.media = env.media

	task := domain.AsyncTask{ID: "tsk_multi_stage", RequestID: "req_multi", UserID: env.user.ID, Endpoint: "/v1/audio/generations"}
	items := []pluginrt.PendingMediaItem{
		{ResultKey: "audio_1", URL: upstream.URL + "/1.mp3", ContentType: "audio/mpeg"},
		{ResultKey: "audio_2", URL: upstream.URL + "/2.mp3", ContentType: "audio/mpeg"},
		{ResultKey: "audio_3", URL: upstream.URL + "/3.mp3", ContentType: "audio/mpeg"},
	}

	started := time.Now()
	out, err := env.svc.stagePendingMedia(t.Context(), task, env.prov, egress.RequestOptions{Mode: domain.EgressDirect}, map[string]any{}, items)
	elapsed := time.Since(started)
	if err != nil {
		t.Fatalf("expected 3 items to succeed with independent per-item timers (elapsed=%s): %v", elapsed, err)
	}
	if elapsed < 380*time.Millisecond {
		t.Fatalf("expected total duration > single-item limit (260ms), got %s", elapsed)
	}
	if upstreamHits.Load() != 3 {
		t.Fatalf("expected 3 upstream downloads, got %d", upstreamHits.Load())
	}
	for _, key := range []string{"audio_1", "audio_2", "audio_3"} {
		if ResultAssetID(out, key) == "" {
			t.Fatalf("missing hosted asset for %s", key)
		}
	}
}

func TestLogMediaStageFailureIncludesSanitizedFields(t *testing.T) {
	var logs bytes.Buffer
	s := &Service{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	task := domain.AsyncTask{ID: "tsk_log", RequestID: "req_log"}
	stageErr := &media.StageError{
		AssetID:        "ast_123",
		Phase:          "object_upload",
		Category:       "storage",
		DownloadMS:     120,
		UploadMS:       340,
		MarkReadyMS:    0,
		HTTPStatus:     503,
		Attempts:       2,
		CleanupPending: true,
	}
	s.logMediaStageFailure(t.Context(), task, 50*time.Millisecond, errors.Join(domain.ErrMediaUnavailable, stageErr))

	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
		t.Fatalf("expected valid JSON log: %v (%s)", err, logs.String())
	}
	checks := map[string]any{
		"msg":             "media staging failed",
		"request_id":      "req_log",
		"task_id":         "tsk_log",
		"asset_id":        "ast_123",
		"phase":           "object_upload",
		"error_category":  "storage",
		"upstream_ms":     float64(50),
		"download_ms":     float64(120),
		"upload_ms":       float64(340),
		"mark_ready_ms":   float64(0),
		"http_status":     float64(503),
		"attempts":        float64(2),
		"cleanup_pending": true,
	}
	for k, want := range checks {
		if event[k] != want {
			t.Fatalf("log field %s = %#v, want %#v", k, event[k], want)
		}
	}
}

func TestPollerRunDetachesPendingMediaStagingAndRenewsLease(t *testing.T) {
	var (
		mu       sync.Mutex
		pollHits atomic.Int32
		putStart = make(chan struct{}, 1)
		release  = make(chan struct{})
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/poll":
			pollHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed"}`))
		case "/media.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("staged-from-poller"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			select {
			case putStart <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()

	env := setupEnv(t, upstream.URL, s3Srv.URL, true, 10)
	env.svc.leaseDuration = 450 * time.Millisecond
	ctx, cancelRun := context.WithCancel(t.Context())
	defer cancelRun()

	source := `module.exports = {
		manifest: function(){return {id:"poll-stage-fixture",version:"1",modality:"audio",endpoints:["/v1/audio/generations"],async:true,timeout_sec:30};},
		poll: function(ctx){
			host.http.request({method:"GET",url:ctx.provider.base_url+"/poll"});
			return {status:"completed",pending_media:[{result_key:"audio",url:ctx.provider.base_url+"/media.mp3",content_type:"audio/mpeg"}],usage:{audio_ms:100}};
		},
		normalizeUsage: function(ctx){return ctx.raw_usage;}
	};`
	if _, err := env.st.UpsertPlugin(ctx, domain.Actor{UserID: "fixture"}, domain.PluginBundle{
		ID: "poll-stage-fixture", Version: "1", Modality: domain.ModalityAudio, ManifestJSON: "{}", SourceJS: source, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	model, err := env.st.UpsertModel(ctx, domain.Model{
		ID: "poll-audio", Modality: domain.ModalityAudio, Enabled: true,
		BillingMode: domain.BillingItems, RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1,"tiers":[{"price_micro":2}]}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: env.prov.ID, UpstreamModel: "test", PluginID: "poll-stage-fixture", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "poll-stage-req", Auth: env.authCtx, Model: model,
		Endpoint: "/v1/audio/generations", Payload: map[string]any{"input": "hi"},
	})
	if err != nil || !res.Async {
		t.Fatalf("expected async task: %+v err=%v", res, err)
	}
	if ok, err := env.st.TransitionTaskSubmitting(ctx, res.Task.ID, time.Now().UTC().Add(time.Second)); err != nil || !ok {
		t.Fatalf("submitting: ok=%v err=%v", ok, err)
	}
	if ok, err := env.st.TransitionTaskInProgress(ctx, res.Task.ID, "up-job-1", time.Now().UTC().Add(-time.Second)); err != nil || !ok {
		t.Fatalf("in_progress: ok=%v err=%v", ok, err)
	}

	stepCtx, cancelStep := context.WithTimeout(ctx, 25*time.Second)
	passStart := time.Now()
	if err := env.svc.processPolling(stepCtx, ctx, true); err != nil {
		cancelStep()
		t.Fatalf("processPolling async failed: %v", err)
	}
	if elapsed := time.Since(passStart); elapsed > time.Second {
		cancelStep()
		t.Fatalf("processPolling blocked on terminal media staging: %s", elapsed)
	}
	// Immediately cancel stepCtx to prove staging and final DB persistence are decoupled from the 25s tick!
	cancelStep()

	select {
	case <-putStart:
	case <-time.After(2 * time.Second):
		t.Fatal("background media staging never started")
	}

	initial, err := env.st.GetAsyncTask(ctx, res.Task.ID, false)
	if err != nil || initial.LeaseUntil == nil {
		t.Fatalf("expected active in_progress lease: %+v err=%v", initial, err)
	}
	// Wait past one renewal interval while PUT stays open.
	time.Sleep(550 * time.Millisecond)
	renewed, err := env.st.GetAsyncTask(ctx, res.Task.ID, false)
	if err != nil || renewed.LeaseUntil == nil || !renewed.LeaseUntil.After(*initial.LeaseUntil) {
		t.Fatalf("expected in_progress lease renewal during terminal staging: init=%v cur=%v err=%v", initial.LeaseUntil, renewed.LeaseUntil, err)
	}
	close(release)
	env.svc.mediaStageWG.Wait()

	finalTask, err := env.st.GetAsyncTask(ctx, res.Task.ID, false)
	if err != nil || finalTask.Status != domain.TaskCompleted {
		t.Fatalf("expected completed task after detached staging: %+v err=%v", finalTask, err)
	}
	if strings.Contains(finalTask.ResultJSON, upstream.URL) || pollHits.Load() != 1 {
		t.Fatalf("unexpected result or poll count: hits=%d res=%s", pollHits.Load(), finalTask.ResultJSON)
	}
}

func TestCompleteBinaryExecutionDetachesFromTickContext(t *testing.T) {
	audioBytes := bytes.Repeat([]byte("RIFFWAVE"), 128)
	var (
		s3Mu     sync.Mutex
		s3Objs   = map[string][]byte{}
		putStart = make(chan struct{}, 1)
		release  = make(chan struct{})
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/mm-bucket/")
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			select {
			case putStart <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			s3Mu.Lock()
			s3Objs[key] = b
			s3Mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			s3Mu.Lock()
			b, ok := s3Objs[key]
			s3Mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(b)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer s3Srv.Close()

	env := setupEnv(t, s3Srv.URL, s3Srv.URL, true, 10)
	env.svc.leaseDuration = 450 * time.Millisecond
	ctx := t.Context()

	model, err := env.st.UpsertModel(ctx, domain.Model{
		ID: "bin-detach-music", Modality: domain.ModalityAudio, Enabled: true,
		BillingMode: domain.BillingItems, RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":5000}]}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: env.prov.ID, UpstreamModel: "yue2", PluginID: "managed-music",
		PluginConfigJSON: `{}`, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_bin_detach_1", Auth: env.authCtx, Model: model,
		Endpoint: "/v1/audio/music", Payload: map[string]any{"model": model.ID, "prompt": "ambient", "audio_format": "wav"},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if ok, err := env.st.TransitionTaskSubmitting(ctx, sub.Task.ID, now.Add(time.Second)); err != nil || !ok {
		t.Fatalf("submitting: ok=%v err=%v", ok, err)
	}
	if ok, err := env.st.TransitionTaskInProgress(ctx, sub.Task.ID, "up-bin-1", now.Add(-time.Second)); err != nil || !ok {
		t.Fatalf("in_progress: ok=%v err=%v", ok, err)
	}
	leased, err := env.st.LeaseDueTasks(ctx, now, env.svc.leaseDuration, 5)
	if err != nil || len(leased) != 1 || leased[0].LeaseUntil == nil {
		t.Fatalf("LeaseDueTasks: len=%d err=%v", len(leased), err)
	}
	taskRow := leased[0]
	initialLease := *taskRow.LeaseUntil

	s3Cfg, err := env.st.MediaS3Settings(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	storage, err := ops.NewS3Client(s3Cfg, env.svc.egress)
	if err != nil {
		t.Fatal(err)
	}
	execRec := store.Execution{
		Request: taskRow.RequestID, Owner: taskRow.ID, Route: route.ID,
		Artifact: "build-bin-detach", Deployment: "dep-bin-detach", Revision: 1,
		Deadline: taskRow.TimeoutAt.Unix(),
	}
	s3Mu.Lock()
	s3Objs[storage.BuildKey("compute/executions/"+execRec.Key()+"/media")] = audioBytes
	s3Mu.Unlock()

	sum := sha256.Sum256(audioBytes)
	yes := true
	rawResult, err := json.Marshal(map[string]any{
		"status": "completed", "request_id": execRec.Request,
		"result": domain.PortableMedia{
			Format: "wav", Duration: 10, DurationMS: 10000,
			Size: int64(len(audioBytes)), SHA256: hex.EncodeToString(sum[:]),
			Metadata: &domain.PortableMediaDisclosure{
				Name:          "YuE2-3B",
				Repository:    "m-a-p/YuE2-3B",
				VAE:           "m-a-p/YuE2-Vae",
				License:       "YuE2-3B Commercial",
				Access:        domain.AccessPublic,
				CommercialUse: &yes,
				Generated:     true,
				Disclosure:    "AI-generated audio created with YuE2-3B",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	stepCtx, cancelStep := context.WithTimeout(ctx, 25*time.Second)
	detached, err := env.svc.completeBinaryExecution(stepCtx, ctx, true, taskRow, storage, execRec, rawResult)
	if err != nil || !detached {
		cancelStep()
		t.Fatalf("expected async detached=true err=nil, got detached=%v err=%v", detached, err)
	}
	cancelStep()

	select {
	case <-putStart:
	case <-time.After(2 * time.Second):
		cur, _ := env.st.GetAsyncTask(ctx, taskRow.ID, false)
		t.Fatalf("detached binary staging never started: task status=%s errCode=%s errMsg=%s", cur.Status, cur.ErrorCode, cur.ErrorMessage)
	}
	time.Sleep(550 * time.Millisecond)
	mid, err := env.st.GetAsyncTask(ctx, taskRow.ID, false)
	if err != nil || mid.LeaseUntil == nil || !mid.LeaseUntil.After(initialLease) {
		t.Fatalf("expected lease renewal during binary staging: init=%v cur=%v err=%v", initialLease, mid.LeaseUntil, err)
	}
	close(release)
	env.svc.mediaStageWG.Wait()

	finalTask, err := env.st.GetAsyncTask(ctx, taskRow.ID, false)
	if err != nil || finalTask.Status != domain.TaskCompleted {
		t.Fatalf("expected completed binary task after detached staging: %+v err=%v", finalTask, err)
	}
}
