package multimodal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/RelayMux/relaymux/plugins"
)

type testEnv struct {
	st      *store.Store
	svc     *Service
	media   *media.Service
	user    domain.User
	key     domain.APIKey
	authCtx auth.AuthContext
	model   domain.Model
	prov    domain.Provider
}

func TestHostedImageDimensionDecoders(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 23, 17)), nil); err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, data []byte) {
		t.Helper()
		w, h, err := decodeImageDimensions(bytes.NewReader(data), int64(len(data)))
		if err != nil || w != 23 || h != 17 {
			t.Fatalf("decoded %dx%d, err=%v", w, h, err)
		}
	}
	t.Run("JPEG", func(t *testing.T) { check(t, jpg.Bytes()) })
	for _, tc := range []struct{ name, fixture string }{
		{"VP8", "UklGRkQAAABXRUJQVlA4IDgAAAAwAwCdASoXABEAPm0ylUekIyIhKAgAgA2JZwC7LoAAQFBQAP71J1+3Yu3Vb68p8S63KY+AgAAAAA=="},
		{"VP8L", "UklGRh4AAABXRUJQVlA4TBEAAAAvFgAEAAdQnnpUq/+BiOh/AAA="},
		{"VP8X", "UklGRmYAAABXRUJQVlA4WAoAAAAIAAAAFgAAEAAAVlA4IDgAAAAwAwCdASoXABEAPm0ylUekIyIhKAgAgA2JZwC7LoAAQFBQAP71J1+3Yu3Vb68p8S63KY+AgAAAAEVYSUYHAAAAZml4dHVyZQA="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			webp, err := base64.StdEncoding.DecodeString(tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			check(t, webp)
			truncated := webp[:len(webp)-1]
			if _, _, err := decodeImageDimensions(bytes.NewReader(truncated), int64(len(truncated))); err == nil {
				t.Fatal("accepted a WebP with a truncated RIFF container")
			}
			if tc.name == "VP8X" {
				webp[24]++ // Alter only the canvas width and leave the actual VP8 frame unchanged.
				if _, _, err := decodeImageDimensions(bytes.NewReader(webp), int64(len(webp))); err == nil {
					t.Fatal("accepted WebP canvas dimensions that disagreed with the frame")
				}
			}
		})
	}
}

func TestHostedImageDimensionGuards(t *testing.T) {
	for _, tc := range []struct {
		name, aspect, rounded string
		width, height         int
		want                  bool
	}{
		{"square", "1:1", "", 1024, 1024, true},
		{"one pixel off square", "1:1", "", 1024, 1023, false},
		{"rounded wide", "16:9", "", 1376, 768, true},
		{"rounded portrait", "2:3", "", 848, 1264, true},
		{"published Imagen pixels", "4:3", "10:7", 1280, 896, true},
		{"published Gemini 2.5 pixels", "4:5", "7:9", 896, 1152, true},
		{"landscape instead of portrait", "2:3", "", 1264, 848, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := map[string]any{"guarantee": "aspect_ratio", "aspect_ratio": tc.aspect, "rounded_aspect_ratio": tc.rounded}
			if got := matchesImageDimensions(spec, tc.width, tc.height); got != tc.want {
				t.Fatalf("match(%dx%d, %s) = %t, want %t", tc.width, tc.height, tc.aspect, got, tc.want)
			}
		})
	}
}

func TestPortableManagedImageCustody(t *testing.T) {
	stages := 0
	exec := pluginrt.ExecutionContext{MediaStager: func(_ context.Context, in pluginrt.StageMediaInput, _ egress.RequestOptions) (pluginrt.StageMediaOutput, error) {
		stages++
		if in.URL != "" || in.ContentType != "image/png" {
			t.Fatal("unexpected media input")
		}
		return pluginrt.StageMediaOutput{AssetID: in.DataBase64, URL: "/v1/media/test"}, nil
	}}
	background := durableImage{Data: "background", Mime: "image/png"}
	foreground := durableImage{Data: "foreground", Mime: "image/png"}
	result := durableMediaResult{Layers: []durableImage{background, foreground, foreground}}
	if err := result.stage(t.Context(), &exec, "managed-image"); err != nil || stages != 2 {
		t.Fatal("incorrect layer custody", err, stages)
	}
	for _, m := range result.Layers {
		in := pluginrt.StageMediaInput{DataBase64: m.Data, ContentType: m.Mime}
		if res, err := exec.MediaStager(t.Context(), in, egress.RequestOptions{}); err != nil || res.AssetID != m.Data {
			t.Fatal("incorrect staged media", err)
		}
		in.URL = "https://unused.example/test"
		if _, err := exec.MediaStager(t.Context(), in, egress.RequestOptions{}); !errors.Is(err, domain.ErrConflict) {
			t.Fatal("unsigned result URL accepted")
		}
	}
	ocr := durableMediaResult{Task: "ocr", Items: []json.RawMessage{}}
	if err := ocr.stage(t.Context(), &exec, "managed-image"); err != nil || stages != 2 {
		t.Fatal("text results must not stage an image", err)
	}
}

func TestPortableBinaryMetadataAndReference(t *testing.T) {
	payload := map[string]any{"prompt": "studio test"}
	aceStepDispatch(payload, map[string]any{"reference_mode": "cover", "reference_audio": "https://media.example.test/clip.mp3",
		"cover_strength": 0.25, "output_upload_urls": []string{"https://not-authorized.example"}}, "ace-step-1.5")
	if payload["model"] != "ace-step-1.5" || payload["reference_mode"] != "cover" || payload["cover_strength"] != 0.25 || payload["output_upload_urls"] != nil {
		t.Fatal("ACE-Step reference dispatch lost the contract or accepted an upload destination")
	}
	info := domain.PortableMedia{Format: "flac", Duration: 60, DurationMS: 60120, SampleRate: 48000, Channels: 2, SHA256: strings.Repeat("a", 64), Size: 4 << 20,
		Metadata: &domain.PortableMediaDisclosure{Name: "MiniMax-Music3", Repository: "MiniMaxAI/MiniMax-Music3", Generated: true,
			License:    "MiniMax-Music3 Community License (free commercial use <= $20M annual revenue)",
			Disclosure: "AI-generated audio created with MiniMax-Music3 (MiniMaxAI/MiniMax-Music3)"}}
	if mime, err := info.ContentType("managed-music"); err != nil || mime != "audio/flac" {
		t.Fatal("valid audio disclosure rejected", err)
	}
	kind, result := binaryCustomerFields(info, "managed-music", "music-model")
	meta, _ := result["metadata"].(map[string]any)
	rawRes, _ := json.Marshal(result)
	if kind != "audio" || result["audio_format"] != info.Format || meta["duration_ms"] != int64(60120) || meta["sample_rate"] != 48000 || meta["channels"] != 2 {
		t.Fatalf("sanitized audio metadata missing: %s", string(rawRes))
	}
	for _, forbidden := range []string{"upstream_repo", "vae_repo", "access_mode", "commercial_use_allowed", "MiniMaxAI/MiniMax-Music3"} {
		if strings.Contains(string(rawRes), forbidden) {
			t.Fatalf("binaryCustomerFields leaked internal metadata %q: %s", forbidden, string(rawRes))
		}
	}
	yes := true
	seed := int64(77)
	yue := domain.PortableMedia{
		Format: "wav", Duration: 42.35, DurationMS: 42350, SampleRate: 48000, Channels: 2,
		COT: "full", ScoreStatus: "ready", ABCScore: "X:1\nM:4/4\nK:C\nCDEF|", SeedUsed: &seed,
		SHA256: strings.Repeat("b", 64), Size: 1 << 20,
		Metadata: &domain.PortableMediaDisclosure{Name: "YuE2-3B", Repository: "m-a-p/YuE2-3B", VAE: "m-a-p/YuE2-Vae",
			Access: domain.AccessPublic, CommercialUse: &yes, Generated: true,
			License: "YuE2-3B Commercial / Authorized Deployment", Disclosure: "AI-generated audio created with YuE2-3B"},
	}
	if _, err := yue.ContentType("managed-music"); err != nil {
		t.Fatalf("valid YuE2 media rejected: %v", err)
	}
	_, yueRes := binaryCustomerFields(yue, "managed-music", "yue2")
	yueRaw, _ := json.Marshal(yueRes)
	for _, forbidden := range []string{"upstream_repo", "vae_repo", "m-a-p/YuE2-3B", "m-a-p/YuE2-Vae", "access_mode", "commercial_use_allowed"} {
		if strings.Contains(string(yueRaw), forbidden) {
			t.Fatalf("YuE2 binaryCustomerFields leaked internal field %q: %s", forbidden, string(yueRaw))
		}
	}
	yueMeta := yueRes["metadata"].(map[string]any)
	if yueMeta["cot"] != "full" || yueMeta["score_status"] != "ready" || yueMeta["duration_ms"] != int64(42350) || yueMeta["abc_score"] != yue.ABCScore || yueMeta["seed_used"] != int64(77) {
		t.Fatalf("YuE2 safe metadata mismatch: %+v", yueMeta)
	}
	info.Metadata.Generated = false
	if _, err := info.ContentType("managed-music"); err == nil {
		t.Fatal("missing AI disclosure accepted")
	}
	if _, err := info.ContentType("ace-step-music"); err == nil {
		t.Fatal("unrecognized audio metadata accepted")
	}
	info = domain.PortableMedia{Format: "mp4", Duration: 12, SHA256: strings.Repeat("a", 64), Size: 45 << 20, Width: 2560, Height: 1440, Mode: "base"}
	if mime, err := info.ContentType("managed-video"); err != nil || mime != "video/mp4" {
		t.Fatal("valid video receipt rejected", err)
	}
	if kind, r := binaryCustomerFields(info, "managed-video", "video-model"); kind != "video" || r["width"] != 2560 || r["variant"] != "base" {
		t.Fatal("video output metadata lost")
	}
}

func setupEnv(t *testing.T, upstreamURL, s3URL string, allowLoopback bool, maxAsync int) *testEnv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "mm-test-key"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{
		Revision:       0,
		BaseCurrency:   domain.USD,
		MarginFloorBPS: 0,
		SyncFX:         false,
	}); err != nil {
		t.Fatalf("SaveCommerceSettings: %v", err)
	}

	if s3URL != "" {
		if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
			Enabled:         true,
			Endpoint:        s3URL,
			Region:          "auto",
			Bucket:          "mm-bucket",
			AccessKeyID:     "AKIA",
			SecretAccessKey: "SECRET",
			ForcePathStyle:  true,
		}, false); err != nil {
			t.Fatalf("SaveMediaS3Settings: %v", err)
		}
	}

	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatalf("ListBuiltin: %v", err)
	}
	for _, bp := range builtins {
		if _, err := st.UpsertPlugin(ctx, actor, domain.PluginBundle{
			ID:           bp.ID,
			Version:      bp.Version,
			Modality:     bp.Modality,
			ManifestJSON: bp.ManifestJSON,
			SourceJS:     bp.SourceJS,
			Enabled:      true,
		}); err != nil {
			t.Fatalf("UpsertPlugin %s: %v", bp.ID, err)
		}
	}

	u, err := st.CreateUser(ctx, domain.User{Email: "mm@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := st.AdjustUserBalance(ctx, u.ID, 50_000_000, "topup", "seed", "seed-mm"); err != nil {
		t.Fatalf("AdjustUserBalance: %v", err)
	}
	k, _, err := auth.NewService(st).CreateAPIKeyWithOptions(ctx, auth.CreateAPIKeyInput{
		UserID:        u.ID,
		Name:          "mm-key",
		AllowedModels: []string{"*"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "Fal Mock",
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      upstreamURL,
		APIKey:       "fal-test-secret",
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}

	// Video model billed at 1,000,000 micro ($1) per 5s = 200,000 micro/sec (basis=1000ms), min hold 2,000,000 micro.
	model, err := st.UpsertModel(ctx, domain.Model{
		ID:             "kling-video-pro",
		DisplayName:    "Kling Video Pro",
		Modality:       domain.ModalityVideo,
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		MinHoldMicro:   2_000_000,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":200000}]}]}`,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}

	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:          model.ID,
		ProviderID:       prov.ID,
		UpstreamModel:    "fal-ai/kling",
		PluginID:         "fal-video",
		PluginConfigJSON: `{}`,
		CostSpecJSON:     `{"v":1,"currency":"USD","items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":100000}]}]}`,
		Enabled:          true,
	}); err != nil {
		t.Fatalf("CreateRoute: %v", err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: allowLoopback}})
	med := media.NewService(st, pool)
	rt := router.New(st)
	cat := catalog.NewService(st, pool)
	ldg := ledger.NewService(st, ledger.DefaultHoldConfig())
	plug := pluginrt.NewRuntime(pool)
	svc := NewService(st, pool, cat, rt, ldg, med, plug, nil, WithAllowHTTPWebhook(true))

	ac := auth.AuthContext{
		User: u,
		Key:  k,
		Limits: domain.EffectiveUserLimits{
			AllowedModels: []string{"*"},
			MaxAsyncTasks: maxAsync,
		},
	}
	return &testEnv{st: st, svc: svc, media: med, user: u, key: k, authCtx: ac, model: model, prov: prov}
}

func TestMaxAsyncTasksAtomicConcurrencyAndBypass(t *testing.T) {
	env := setupEnv(t, "https://unused.example.test", "", true, 2)

	var (
		wg       sync.WaitGroup
		admitted atomic.Int32
		limited  atomic.Int32
	)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := env.svc.Submit(context.Background(), SubmitRequest{
				RequestID:   fmt.Sprintf("req_conc_%d", idx),
				Auth:        env.authCtx,
				Model:       env.model,
				Endpoint:    "/v1/videos",
				Payload:     map[string]any{"prompt": "waves", "duration": 5},
				PreferAsync: true,
			})
			if err == nil {
				admitted.Add(1)
			} else if errors.Is(err, domain.ErrAsyncTaskLimit) {
				limited.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if admitted.Load() != 2 || limited.Load() != 8 {
		t.Fatalf("expected 2 admitted and 8 ErrAsyncTaskLimit, got admitted=%d limited=%d", admitted.Load(), limited.Load())
	}
	uAfter, _ := env.st.GetUserByID(context.Background(), env.user.ID)
	if uAfter.HeldMicro != 4_000_000 {
		t.Fatalf("expected exactly 2 holds (4,000,000 micro), got held=%d", uAfter.HeldMicro)
	}

	// bypass_rate_limits allows additional submissions cleanly.
	bypassAuth := env.authCtx
	bypassAuth.Limits.BypassRateLimits = true
	if _, err := env.svc.Submit(context.Background(), SubmitRequest{
		RequestID:   "req_bypass_1",
		Auth:        bypassAuth,
		Model:       env.model,
		Endpoint:    "/v1/videos",
		Payload:     map[string]any{"prompt": "vip", "duration": 5},
		PreferAsync: true,
	}); err != nil {
		t.Fatalf("expected bypass_rate_limits admission to succeed, got %v", err)
	}
}

func TestFullAsyncVideoLifecycleBillingMediaCustodyAndSignedWebhook(t *testing.T) {
	// Mock SigV4 S3 server.
	var s3Mu sync.Mutex
	s3Objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/mm-bucket/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			s3Objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := s3Objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(b)
		}
	}))
	defer s3Srv.Close()

	// Mock Fal upstream server (poll #1 IN_PROGRESS, poll #2 COMPLETED -> returns vendor video URL).
	var pollCount atomic.Int32
	var falSrv *httptest.Server
	falSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/fal-ai/kling":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"request_id":"fal_job_77"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/fal-ai/kling/requests/fal_job_77/status":
			w.Header().Set("Content-Type", "application/json")
			if pollCount.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"status":"IN_PROGRESS"}`))
			} else {
				_, _ = w.Write([]byte(`{"status":"COMPLETED"}`))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/fal-ai/kling/requests/fal_job_77":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"duration":5,"video":{"url":"%s/raw-vendor-clip.mp4","content_type":"video/mp4"}}`, falSrv.URL)
		case r.Method == http.MethodGet && r.URL.Path == "/raw-vendor-clip.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4-VIDEO-BYTES-OK"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer falSrv.Close()

	// Customer webhook receiver: fails first attempt with 500, succeeds on retry with SAME event_id!
	var (
		whMu       sync.Mutex
		whEventIDs []string
		whBodies   []string
		whVerified bool
		whSecret   = "whsec_customer_123"
	)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		evID := r.Header.Get("X-RelayMux-Event-Id")
		ts := r.Header.Get("X-RelayMux-Timestamp")
		sig := r.Header.Get("X-RelayMux-Signature")

		whMu.Lock()
		defer whMu.Unlock()
		whEventIDs = append(whEventIDs, evID)
		whBodies = append(whBodies, string(body))
		if sig == SignWebhookPayload(whSecret, ts, string(body)) && evID != "" {
			whVerified = true
		}
		if len(whEventIDs) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	env := setupEnv(t, falSrv.URL, s3Srv.URL, true, 5)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	env.svc.nowFn = func() time.Time { return now }

	// 1. Submit async video -> 202 queued, holds 2,000,000 micro (min_hold_micro).
	subResp, err := env.svc.Submit(context.Background(), SubmitRequest{
		RequestID:     "req_vid_1",
		Auth:          env.authCtx,
		Model:         env.model,
		Endpoint:      "/v1/videos",
		Payload:       map[string]any{"prompt": "sunset", "duration": 5},
		WebhookURL:    whSrv.URL + "/hook",
		WebhookSecret: whSecret,
		PreferAsync:   true,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if !subResp.Async || subResp.Task.Status != domain.TaskQueued {
		t.Fatalf("expected queued async task, got %+v", subResp)
	}

	// 2. Pass 1: queued -> submitting -> in_progress.
	if err := env.svc.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("ProcessOnce #1: %v", err)
	}
	t1, _ := env.st.GetAsyncTask(context.Background(), subResp.Task.ID, false)
	if t1.Status != domain.TaskInProgress || t1.UpstreamTaskID != "fal_job_77" {
		t.Fatalf("after pass #1 expected in_progress, got %+v", t1)
	}

	// 3. Advance clock past next_poll_at -> Pass 2: poll returns IN_PROGRESS.
	now = now.Add(5 * time.Second)
	if err := env.svc.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("ProcessOnce #2: %v", err)
	}
	t2, _ := env.st.GetAsyncTask(context.Background(), subResp.Task.ID, false)
	if t2.Status != domain.TaskInProgress || t2.PollAttempts != 1 {
		t.Fatalf("after pass #2 expected poll_attempts=1, got %+v", t2)
	}

	// 4. Advance clock -> Pass 3: poll returns COMPLETED, stages media, settles 5s = 1,000,000 micro, refunds 1,000,000!
	now = now.Add(5 * time.Second)
	if err := env.svc.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("ProcessOnce #3: %v", err)
	}
	t3, _ := env.st.GetAsyncTask(context.Background(), subResp.Task.ID, false)
	if t3.Status != domain.TaskCompleted {
		t.Fatalf("after pass #3 expected completed, got status=%s err=%s", t3.Status, t3.ErrorMessage)
	}
	if strings.Contains(t3.ResultJSON, falSrv.URL) || !strings.Contains(t3.ResultJSON, "/v1/media/") {
		t.Fatalf("white-label media custody violated: %s", t3.ResultJSON)
	}

	// Verify exact int64 settlement: started with 50,000,000; 5s * 200,000 = 1,000,000 charged; 49,000,000 remaining, 0 held!
	uAfter, _ := env.st.GetUserByID(context.Background(), env.user.ID)
	if uAfter.BalanceMicro != 49_000_000 || uAfter.HeldMicro != 0 {
		t.Fatalf("unexpected final balance=%d held=%d (want 49000000 / 0)", uAfter.BalanceMicro, uAfter.HeldMicro)
	}

	// 5. Deliver webhook (attempt 1 returns 500 -> pending; advance clock -> attempt 2 returns 200 with SAME event_id!).
	if err := env.svc.DeliverWebhooksOnce(context.Background()); err != nil {
		t.Fatalf("DeliverWebhooksOnce #1: %v", err)
	}
	now = now.Add(10 * time.Second)
	if err := env.svc.DeliverWebhooksOnce(context.Background()); err != nil {
		t.Fatalf("DeliverWebhooksOnce #2: %v", err)
	}
	whMu.Lock()
	defer whMu.Unlock()
	if len(whEventIDs) != 2 || whEventIDs[0] != whEventIDs[1] || !whVerified {
		t.Fatalf("webhook retry/signature check failed: ids=%v verified=%v", whEventIDs, whVerified)
	}
	if strings.Contains(whBodies[1], falSrv.URL) || strings.Contains(whBodies[1], "provider_id") {
		t.Fatalf("webhook leaked upstream/internal data: %s", whBodies[1])
	}
}

func TestCancelTimeoutRelease100PercentAndWebhookSSRFBlocked(t *testing.T) {
	// Strict SSRF egress blocks private webhook targets!
	env := setupEnv(t, "https://unused.example.test", "", false, 5)
	now := time.Date(2026, 12, 16, 14, 0, 0, 0, time.UTC)
	env.svc.nowFn = func() time.Time { return now }

	// 1. Cancel a queued task -> releases 100% of hold + enqueues SSRF webhook which egress blocks.
	sub1, err := env.svc.Submit(context.Background(), SubmitRequest{
		RequestID:     "req_cancel_1",
		Auth:          env.authCtx,
		Model:         env.model,
		Endpoint:      "/v1/videos",
		Payload:       map[string]any{"prompt": "cancel me", "duration": 5},
		WebhookURL:    "http://127.0.0.1:9999/ssrf",
		WebhookSecret: "sec",
		PreferAsync:   true,
	})
	if err != nil {
		t.Fatalf("Submit cancel test: %v", err)
	}
	cancelled, err := env.svc.Cancel(context.Background(), sub1.Task.ID, env.user.ID, false)
	if err != nil || cancelled.Status != domain.TaskCancelled {
		t.Fatalf("Cancel failed: %+v err=%v", cancelled, err)
	}
	u1, _ := env.st.GetUserByID(context.Background(), env.user.ID)
	if u1.BalanceMicro != 50_000_000 || u1.HeldMicro != 0 {
		t.Fatalf("cancel did not release 100%% of hold: bal=%d held=%d", u1.BalanceMicro, u1.HeldMicro)
	}

	// Webhook delivery to 127.0.0.1 must be blocked by egress SSRF guard and marked failed immediately.
	if err := env.svc.DeliverWebhooksOnce(context.Background()); err != nil {
		t.Fatalf("DeliverWebhooksOnce: %v", err)
	}
	deliveries, _ := env.st.ListTaskWebhooks(context.Background(), sub1.Task.ID)
	if len(deliveries) != 1 || deliveries[0].Status != "failed" || !strings.Contains(strings.ToLower(deliveries[0].LastError), "blocked") {
		t.Fatalf("expected SSRF-blocked webhook delivery failure, got %+v", deliveries)
	}

	// 2. Timeout recovery releases 100% of hold.
	sub2, err := env.svc.Submit(context.Background(), SubmitRequest{
		RequestID:   "req_timeout_1",
		Auth:        env.authCtx,
		Model:       env.model,
		Endpoint:    "/v1/videos",
		Payload:     map[string]any{"prompt": "timeout me", "duration": 5},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatalf("Submit timeout test: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err := env.svc.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("ProcessOnce timeout: %v", err)
	}
	t2, _ := env.st.GetAsyncTask(context.Background(), sub2.Task.ID, false)
	if t2.Status != domain.TaskFailed || t2.ErrorCode != "task_timeout" {
		t.Fatalf("expected task_timeout failure, got %+v", t2)
	}
	u2, _ := env.st.GetUserByID(context.Background(), env.user.ID)
	if u2.BalanceMicro != 50_000_000 || u2.HeldMicro != 0 {
		t.Fatalf("timeout did not release 100%% of hold: bal=%d held=%d", u2.BalanceMicro, u2.HeldMicro)
	}
}

func TestMultimodalMarginGuardBlocksLossyRoute(t *testing.T) {
	env := setupEnv(t, "https://unused.example.test", "", true, 5)
	ctx := context.Background()

	// Create a lossy video model where supplier cost (500,000/s) > retail price (200,000/s).
	lossyModel, err := env.st.UpsertModel(ctx, domain.Model{
		ID:             "lossy-video",
		DisplayName:    "Lossy Video",
		Modality:       domain.ModalityVideo,
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":200000}]}]}`,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}
	if _, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:            lossyModel.ID,
		ProviderID:         env.prov.ID,
		UpstreamModel:      "fal-ai/expensive",
		PluginID:           "fal-video",
		CostSpecJSON:       `{"v":1,"currency":"USD","items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":500000}]}]}`,
		AllowLossyFailover: false,
		Enabled:            true,
	}); err != nil {
		t.Fatalf("CreateRoute: %v", err)
	}

	_, err = env.svc.Submit(ctx, SubmitRequest{
		RequestID:   "req_lossy_1",
		Auth:        env.authCtx,
		Model:       lossyModel,
		Endpoint:    "/v1/videos",
		Payload:     map[string]any{"prompt": "lossy", "duration": 5},
		PreferAsync: true,
	})
	if !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatalf("expected ErrMarginInversion for lossy multimodal route, got %v", err)
	}

	// Verify customer task view JSON never exposes internal fields.
	viewJSON, _ := json.Marshal(SanitizeTask(domain.AsyncTask{
		ID:             "tsk_1",
		ModelID:        "kling-video-pro",
		ProviderID:     "prv_secret",
		RouteID:        "rte_secret",
		UpstreamTaskID: "fal_secret",
		Status:         domain.TaskQueued,
	}))
	for _, forbidden := range []string{"prv_secret", "rte_secret", "fal_secret", "provider", "upstream", "route", "cost", "margin"} {
		if strings.Contains(strings.ToLower(string(viewJSON)), forbidden) {
			t.Fatalf("SanitizeTask leaked forbidden token %q: %s", forbidden, string(viewJSON))
		}
	}
}

func TestEstimateMultimodalHoldAudioMusicAndZeroRetail(t *testing.T) {
	audioModel := domain.Model{
		ID:             "yue2",
		Modality:       domain.ModalityAudio,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
	}
	book, err := pricing.Retail(audioModel)
	if err != nil {
		t.Fatal(err)
	}
	cfg := ledger.DefaultHoldConfig()

	// Default duration for /v1/audio/music is 60s -> 60 * 10,000 = 600,000 micro.
	if got := estimateMultimodalHold(audioModel, book, "/v1/audio/music", map[string]any{"prompt": "piano"}, cfg); got != 600_000 {
		t.Fatalf("default /v1/audio/music hold = %d, want 600000", got)
	}
	// duration_seconds alias is honored.
	if got := estimateMultimodalHold(audioModel, book, "/v1/audio/music", map[string]any{"prompt": "piano", "duration_seconds": 35}, cfg); got != 350_000 {
		t.Fatalf("duration_seconds alias hold = %d, want 350000", got)
	}
	// Explicit all-zero retail with MinHoldMicro == 0 permits 0 hold.
	zeroModel := domain.Model{
		ID:             "free-audio",
		Modality:       domain.ModalityAudio,
		BillingMode:    domain.BillingItems,
		MinHoldMicro:   0,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":0}]}]}`,
	}
	zeroBook, err := pricing.Retail(zeroModel)
	if err != nil {
		t.Fatal(err)
	}
	if got := estimateMultimodalHold(zeroModel, zeroBook, "/v1/audio/music", map[string]any{"prompt": "free"}, cfg); got != 0 {
		t.Fatalf("explicit zero retail hold = %d, want 0", got)
	}
	zeroModel.MinHoldMicro = 25_000
	if got := estimateMultimodalHold(zeroModel, zeroBook, "/v1/audio/music", map[string]any{"prompt": "free"}, cfg); got != 25_000 {
		t.Fatalf("explicit zero retail with MinHoldMicro hold = %d, want 25000", got)
	}
}

func TestPortableYuE2BinaryCompletionAudioMSBillingAndZeroLeak(t *testing.T) {
	audioBytes := []byte("RIFF\x24\x00\x00\x00WAVE-portable-yue2-48khz-audio")
	var s3Mu sync.Mutex
	s3Objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/mm-bucket/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			s3Objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := s3Objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(b)
		}
	}))
	defer s3Srv.Close()

	env := setupEnv(t, "https://unused.example.test", s3Srv.URL, true, 5)
	ctx := context.Background()

	yueModel, err := env.st.UpsertModel(ctx, domain.Model{
		ID:             "yue2-portable",
		DisplayName:    "YuE2 Portable",
		Modality:       domain.ModalityAudio,
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:          yueModel.ID,
		ProviderID:       env.prov.ID,
		UpstreamModel:    "yue2",
		PluginID:         "managed-music",
		PluginConfigJSON: `{}`,
		CostSpecJSON:     `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":4000}]}]}`,
		Enabled:          true,
	})
	if err != nil {
		t.Fatal(err)
	}

	sub, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID:   "req_port_yue2_1",
		Auth:        env.authCtx,
		Model:       yueModel,
		Endpoint:    "/v1/audio/music",
		Payload:     map[string]any{"model": yueModel.ID, "prompt": "synthwave", "audio_format": "wav"},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	taskRow, err := env.st.GetAsyncTask(ctx, sub.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET status = 'in_progress' WHERE id = ?`, taskRow.ID); err != nil {
		t.Fatal(err)
	}
	taskRow.Status = domain.TaskInProgress

	s3Cfg, err := env.st.MediaS3Settings(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	storage, err := ops.NewS3Client(s3Cfg, env.svc.egress)
	if err != nil {
		t.Fatal(err)
	}
	execRec := store.Execution{
		Request:    taskRow.RequestID,
		Owner:      taskRow.ID,
		Route:      route.ID,
		Artifact:   "build-yue2-portable",
		Deployment: "dep-yue2",
		Revision:   1,
		Deadline:   taskRow.TimeoutAt.Unix(),
	}
	// Seed private execution media object into mock S3.
	s3Mu.Lock()
	s3Objs[storage.BuildKey("compute/executions/"+execRec.Key()+"/media")] = audioBytes
	s3Mu.Unlock()

	sum := sha256.Sum256(audioBytes)
	yes := true
	seed := int64(99)
	rawResult, err := json.Marshal(map[string]any{
		"status":     "completed",
		"request_id": execRec.Request,
		"result": domain.PortableMedia{
			Format:      "wav",
			Duration:    42.35,
			DurationMS:  42350,
			Size:        int64(len(audioBytes)),
			SHA256:      hex.EncodeToString(sum[:]),
			ABCScore:    "X:1\nM:4/4\nK:C\nCDEF|",
			ScoreStatus: "ready",
			COT:         "full",
			SampleRate:  48000,
			Channels:    2,
			SeedUsed:    &seed,
			Metadata: &domain.PortableMediaDisclosure{
				Name:          "YuE2-3B",
				Repository:    "m-a-p/YuE2-3B",
				VAE:           "m-a-p/YuE2-Vae",
				License:       "YuE2-3B Commercial / Authorized Deployment",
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

	if _, err := env.svc.completeBinaryExecution(ctx, ctx, false, taskRow, storage, execRec, rawResult); err != nil {
		t.Fatalf("completeBinaryExecution: %v", err)
	}
	doneTask, err := env.st.GetAsyncTask(ctx, taskRow.ID, false)
	if err != nil || doneTask.Status != domain.TaskCompleted {
		t.Fatalf("expected completed task, got %+v err=%v", doneTask, err)
	}
	for _, forbidden := range []string{"upstream_repo", "vae_repo", "m-a-p/YuE2-3B", "m-a-p/YuE2-Vae", "access_mode", "commercial_use_allowed"} {
		if strings.Contains(doneTask.ResultJSON, forbidden) {
			t.Fatalf("Portable result leaked %q: %s", forbidden, doneTask.ResultJSON)
		}
	}
	// Exact audio_ms settlement: 42350ms * 10,000 / 1000 = 423,500 micro deducted from 50,000,000 balance.
	uAfter, _ := env.st.GetUserByID(ctx, env.user.ID)
	if uAfter.BalanceMicro != 50_000_000-423_500 || uAfter.HeldMicro != 0 {
		t.Fatalf("unexpected Portable audio_ms balance=%d held=%d (want %d / 0)", uAfter.BalanceMicro, uAfter.HeldMicro, 50_000_000-423_500)
	}
	rec, attempts, err := env.st.GetUsageByRequestID(ctx, taskRow.RequestID)
	if err != nil || rec.ChargeMicro != 423_500 || len(attempts) != 1 || attempts[0].CostMicro != 169_400 {
		t.Fatalf("unexpected Portable revenue/procurement settlement: rec=%+v attempts=%+v err=%v", rec, attempts, err)
	}
}

func TestPreValidationRejectsBeforeAdmissionAndFiltersCandidates(t *testing.T) {
	env := setupEnv(t, "https://unused.example.test", "", true, 5)
	ctx := context.Background()
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}

	audioModel, err := env.st.UpsertModel(ctx, domain.Model{
		ID:             "preval-audio",
		DisplayName:    "Preval Audio",
		Modality:       domain.ModalityAudio,
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		MinHoldMicro:   100_000,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:       audioModel.ID,
		ProviderID:    env.prov.ID,
		UpstreamModel: "up-audio",
		PluginID:      "volcengine-audio",
		CostSpecJSON:  `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":4000}]}]}`,
		Enabled:       true,
	}); err != nil {
		t.Fatal(err)
	}

	_, err = env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_preval_bad",
		Auth:      env.authCtx,
		Model:     audioModel,
		Endpoint:  "/v1/audio/generations",
		Payload:   map[string]any{"model": audioModel.ID, "output_format": "flac"},
	})
	var valErr *domain.RequestValidationError
	if !errors.As(err, &valErr) || valErr.Code != "invalid_audio_request" || !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected RequestValidationError invalid_audio_request, got %v", err)
	}
	tasks, err := env.st.ListAsyncTasks(ctx, env.user.ID, "", 10)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("expected zero persisted tasks after pre-validation failure, got %d err=%v", len(tasks), err)
	}
	uAfter, _ := env.st.GetUserByID(ctx, env.user.ID)
	if uAfter.HeldMicro != 0 || uAfter.BalanceMicro != 50_000_000 {
		t.Fatalf("expected zero hold after pre-validation failure, got bal=%d held=%d", uAfter.BalanceMicro, uAfter.HeldMicro)
	}

	// Register a second route with a plugin that accepts the payload -> rejected route is skipped.
	altJS := `module.exports = {
		manifest: function(){ return {id:"alt-audio",version:"1.0.0",modality:"audio",endpoints:["/v1/audio/generations"],async:true}; },
		validate: function(){ return {valid:true}; },
		submit: function(){ return {status:"in_progress",upstream_task_id:"job_1"}; },
		poll: function(){ return {status:"in_progress"}; },
		cancel: function(){ return {cancelled:true}; },
		normalizeUsage: function(){ return {calls:1}; }
	};`
	if _, err := env.st.UpsertPlugin(ctx, actor, domain.PluginBundle{
		ID: "alt-audio", Version: "1.0.0", Modality: domain.ModalityAudio,
		ManifestJSON: `{"id":"alt-audio","version":"1.0.0","modality":"audio","endpoints":["/v1/audio/generations"],"async":true}`,
		SourceJS:     altJS, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:       audioModel.ID,
		ProviderID:    env.prov.ID,
		UpstreamModel: "up-audio-alt",
		PluginID:      "alt-audio",
		Priority:      200,
		CostSpecJSON:  `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":4000}]}]}`,
		Enabled:       true,
	}); err != nil {
		t.Fatal(err)
	}
	resp, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_preval_fallback",
		Auth:      env.authCtx,
		Model:     audioModel,
		Endpoint:  "/v1/audio/generations",
		Payload:   map[string]any{"model": audioModel.ID, "prompt": "legacy shape"},
	})
	if err != nil || !resp.Async {
		t.Fatalf("expected second passing route to be admitted, got resp=%+v err=%v", resp, err)
	}
}

func TestInvalidRequestCodesMapTo400InAsyncAndSyncPaths(t *testing.T) {
	codes := []string{
		"invalid_image_request",
		"invalid_video_request",
		"invalid_audio_request",
		"invalid_speech_request",
		"invalid_sound_request",
	}
	for _, code := range codes {
		if !isInvalidRequestErrorCode(code) {
			t.Fatalf("isInvalidRequestErrorCode(%q) = false, want true", code)
		}
		for _, async := range []bool{true, false} {
			mode := "sync"
			if async {
				mode = "async"
			}
			t.Run(code+"/"+mode, func(t *testing.T) {
				env := setupEnv(t, "https://unused.example.test", "", true, 5)
				ctx := context.Background()
				actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
				pid := "reject-" + mode
				js := fmt.Sprintf(`module.exports = {
					manifest: function(){ return {id:%q,version:"1.0.0",modality:"audio",endpoints:["/v1/audio/generations"],async:%t}; },
					submit: function(){ return {status:"failed",error_code:%q,error_message:"bad input: "+%q}; },
					poll: function(){ return {status:"failed"}; },
					cancel: function(){ return {cancelled:false}; },
					normalizeUsage: function(){ return {}; }
				};`, pid, async, code, code)
				if _, err := env.st.UpsertPlugin(ctx, actor, domain.PluginBundle{
					ID: pid, Version: "1.0.0", Modality: domain.ModalityAudio,
					ManifestJSON: fmt.Sprintf(`{"id":%q,"version":"1.0.0","modality":"audio","endpoints":["/v1/audio/generations"],"async":%t}`, pid, async),
					SourceJS:     js, Enabled: true,
				}); err != nil {
					t.Fatal(err)
				}
				m, err := env.st.UpsertModel(ctx, domain.Model{
					ID: "bad-" + code, Modality: domain.ModalityAudio, AccessMode: domain.AccessPublic,
					BillingMode: domain.BillingPerCall, FixedMicro: 1000, MinHoldMicro: 1000, Enabled: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := env.st.CreateRoute(ctx, domain.ModelRoute{
					ModelID: m.ID, ProviderID: env.prov.ID, UpstreamModel: "up", PluginID: pid, Enabled: true,
				}); err != nil {
					t.Fatal(err)
				}
				reqID := "req_" + code + "_" + mode
				_, err = env.svc.Submit(ctx, SubmitRequest{
					RequestID: reqID, Auth: env.authCtx, Model: m, Endpoint: "/v1/audio/generations",
					Payload: map[string]any{"model": m.ID},
				})
				if async {
					if err != nil {
						t.Fatalf("async submit: %v", err)
					}
					if err := env.svc.ProcessOnce(ctx); err != nil {
						t.Fatalf("ProcessOnce: %v", err)
					}
				} else {
					var valErr *domain.RequestValidationError
					if !errors.As(err, &valErr) || valErr.Code != code || !strings.Contains(valErr.Message, code) {
						t.Fatalf("sync submit expected RequestValidationError %s, got %v", code, err)
					}
				}
				rec, _, err := env.st.GetUsageByRequestID(ctx, reqID)
				if err != nil {
					t.Fatalf("GetUsageByRequestID: %v", err)
				}
				if rec.StatusCode != http.StatusBadRequest {
					t.Fatalf("usage status_code = %d, want 400", rec.StatusCode)
				}
			})
		}
	}
}
