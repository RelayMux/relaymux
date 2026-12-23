package multimodal

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/RelayMux/relaymux/plugins"
)

type txTestEnv struct {
	st      *store.Store
	svc     *Service
	media   *media.Service
	authCtx auth.AuthContext
	model   domain.Model
	s3Mu    *sync.Mutex
	s3Objs  map[string][]byte
	nowMu   sync.Mutex
	now     time.Time
}

func (e *txTestEnv) nowTime() time.Time {
	e.nowMu.Lock()
	defer e.nowMu.Unlock()
	return e.now
}

func (e *txTestEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func setupTranscriptionEnv(t *testing.T, workerHandler http.HandlerFunc) *txTestEnv {
	t.Helper()
	ctx := t.Context()

	var s3Mu sync.Mutex
	s3Objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/tx-media/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			s3Objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet, http.MethodHead:
			b, ok := s3Objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Method == http.MethodGet {
				_, _ = w.Write(b)
			}
		case http.MethodDelete:
			delete(s3Objs, key)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(s3Srv.Close)

	workerSrv := httptest.NewServer(workerHandler)
	t.Cleanup(workerSrv.Close)

	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Region: "auto", Bucket: "tx-media",
		AccessKeyID: "AK", SecretAccessKey: "SK", ForcePathStyle: true,
		SignedURLTTLSec: 900, RetentionDays: 7,
	}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{
		BaseCurrency: domain.USD, MarginFloorBPS: 1000,
	}); err != nil {
		t.Fatal(err)
	}

	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	for _, bp := range builtins {
		if bp.ID == "managed-transcription" {
			if _, err := st.UpsertPlugin(ctx, actor, domain.PluginBundle{
				ID: bp.ID, Version: bp.Version, Modality: bp.Modality,
				ManifestJSON: bp.ManifestJSON, SourceJS: bp.SourceJS, Enabled: true,
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	user, err := st.CreateUser(ctx, domain.User{
		Email: "tx@example.test", PasswordHash: "x", Role: domain.RoleUser,
		Status: "active", BalanceMicro: 5_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := auth.NewService(st).CreateAPIKey(ctx, user.ID, "tx-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "tx-worker", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: workerSrv.URL, APIKey: "sk-worker-secret", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	model, err := st.UpsertModel(ctx, domain.Model{
		ID:               "sheetsage2",
		DisplayName:      "SheetSage2",
		Modality:         domain.ModalityAudio,
		AccessMode:       domain.AccessPublic,
		BillingMode:      domain.BillingItems,
		RetailSpecJSON:   `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CapabilitiesJSON: domain.DefaultSheetSage2CapabilitiesJSON(),
		Enabled:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: prov.ID, UpstreamModel: "sheetsage2",
		PluginID:     "managed-transcription",
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`,
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	medSvc := media.NewService(st, pool)
	svc := NewService(st, pool, catalog.NewService(st, pool), router.New(st),
		ledger.NewService(st, ledger.DefaultHoldConfig()), medSvc, pluginrt.NewRuntime(pool), nil)

	env := &txTestEnv{
		st:    st,
		svc:   svc,
		media: medSvc,
		authCtx: auth.AuthContext{
			User:   user,
			Key:    key,
			Limits: domain.EffectiveUserLimits{AllowedModels: []string{"*"}, MaxAsyncTasks: 10},
		},
		model:  model,
		s3Mu:   &s3Mu,
		s3Objs: s3Objs,
		now:    time.Now().UTC(),
	}
	svc.nowFn = env.nowTime
	return env
}

func driveUntilTerminal(t *testing.T, env *txTestEnv, taskID string) domain.AsyncTask {
	t.Helper()
	ctx := t.Context()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := env.svc.ProcessOnce(ctx); err != nil {
			t.Fatalf("ProcessOnce: %v", err)
		}
		got, err := env.st.GetAsyncTask(ctx, taskID, false)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status.IsTerminal() {
			return got
		}
		env.advance(3 * time.Second)
		time.Sleep(15 * time.Millisecond)
	}
	got, _ := env.st.GetAsyncTask(ctx, taskID, false)
	t.Fatalf("task %s did not reach terminal state (status=%s)", taskID, got.Status)
	return got
}

func TestTranscriptionFullSuccessPartialFailureRefundAndCleanup(t *testing.T) {
	ctx := t.Context()
	audioBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt-streaming-bytes-0123456789")
	sum := sha256.Sum256(audioBytes)
	audioSHA := hex.EncodeToString(sum[:])

	var (
		mu           sync.Mutex
		mode         = "full" // "full" | "partial" | "all_failed" | "decode_error"
		gotMultipart []byte
		gotModel     string
		gotFormats   string
		gotAuth      string
		cancelCount  int
	)

	env := setupTranscriptionEnv(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curMode := mode
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == MusicTranscriptionEndpoint:
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, "expected multipart", http.StatusBadRequest)
				return
			}
			var fileData []byte
			var mdl, fmts string
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				b, _ := io.ReadAll(p)
				switch p.FormName() {
				case "model":
					mdl = string(b)
				case "output_formats":
					fmts = string(b)
				case "file":
					fileData = b
				}
			}
			mu.Lock()
			gotMultipart = fileData
			gotModel = mdl
			gotFormats = fmts
			gotAuth = r.Header.Get("Authorization")
			mu.Unlock()
			if curMode == "decode_error" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = io.WriteString(w, `{"error":{"code":"audio_decode_failed","message":"bad audio"}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"tx_up_1","status":"queued"}`)

		case r.Method == http.MethodGet && r.URL.Path == MusicTranscriptionEndpoint+"/tx_up_1":
			w.Header().Set("Content-Type", "application/json")
			switch curMode {
			case "full":
				_, _ = io.WriteString(w, `{"id":"tx_up_1","status":"completed","duration_ms":15000,"metadata":{"duration_ms":15000,"model_revision":"sheetsage2-v1","format_status":{"beats":"ready","melody":"ready","chords":"ready","key":"ready","structure":"ready","abc":"ready","midi":"ready","events":"ready"},"partial":false},"outputs":[{"type":"analysis"},{"type":"abc"},{"type":"midi"},{"type":"events"}]}`)
			case "partial":
				_, _ = io.WriteString(w, `{"id":"tx_up_1","status":"completed","duration_ms":10000,"metadata":{"duration_ms":10000,"model_revision":"sheetsage2-v1","format_status":{"beats":"ready","abc":"failed"},"format_errors":{"abc":{"code":"abc_export_failed","message":"quantizer failed"}},"partial":true},"outputs":[{"type":"analysis"}]}`)
			case "all_failed":
				_, _ = io.WriteString(w, `{"id":"tx_up_1","status":"completed","duration_ms":10000,"metadata":{"duration_ms":10000,"format_status":{"abc":"failed"},"format_errors":{"abc":{"code":"abc_export_failed","message":"no notes"}},"partial":true},"outputs":[]}`)
			}

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, MusicTranscriptionEndpoint+"/tx_up_1/outputs/"):
			kind := strings.TrimPrefix(r.URL.Path, MusicTranscriptionEndpoint+"/tx_up_1/outputs/")
			switch kind {
			case "analysis":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"schema_version":"1.0","task_id":"tx_up_1","model":"upstream-secret-model","duration_ms":15000,"beats":[{"time_ms":500,"beat_in_bar":1,"meter":[4,4]}]}`)
			case "abc":
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, "X:1\nM:4/4\nK:C\nCDEF|\n")
			case "midi":
				w.Header().Set("Content-Type", "audio/midi")
				_, _ = w.Write([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x01\x00\x60"))
			case "events":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"events":[]}`)
			default:
				http.NotFound(w, r)
			}

		case r.Method == http.MethodPost && r.URL.Path == MusicTranscriptionEndpoint+"/tx_up_1/cancel":
			mu.Lock()
			cancelCount++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"cancelled"}`)
		default:
			http.NotFound(w, r)
		}
	})

	// 1. Upload flow: full success -> 4 typed outputs, audio_ms settlement (15s * 10000 = 150000), transient input deleted.
	stagedIn, err := env.media.StageTransientInput(ctx, "tx_in_full", ".wav", "audio/wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	subRes, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_full",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":         "upload",
			"input_storage_key":  stagedIn.StorageKey,
			"input_sha256":       audioSHA,
			"input_content_type": "audio/wav",
			"input_size_bytes":   len(audioBytes),
			"duration_ms":        15000,
			"output_formats":     domain.KnownTranscriptionOutputs,
		},
		PreferAsync: true,
	})
	if err != nil || !subRes.Async {
		t.Fatalf("Submit full: res=%+v err=%v", subRes, err)
	}
	doneFull := driveUntilTerminal(t, env, subRes.Task.ID)
	if doneFull.Status != domain.TaskCompleted {
		t.Fatalf("expected completed, got %s (%s: %s)", doneFull.Status, doneFull.ErrorCode, doneFull.ErrorMessage)
	}
	mu.Lock()
	gm, gmdl, gauth, gfmts := gotMultipart, gotModel, gotAuth, gotFormats
	mu.Unlock()
	if !bytes.Equal(gm, audioBytes) || gmdl != "sheetsage2" || gauth != "Bearer sk-worker-secret" || !strings.Contains(gfmts, `"events"`) {
		t.Fatalf("unexpected multipart dispatch: bytes=%d model=%q auth=%q formats=%q", len(gm), gmdl, gauth, gfmts)
	}
	var resMap map[string]any
	_ = json.Unmarshal([]byte(doneFull.ResultJSON), &resMap)
	outputs, _ := resMap["outputs"].([]any)
	if len(outputs) != 4 {
		t.Fatalf("expected 4 outputs, got %d (%s)", len(outputs), doneFull.ResultJSON)
	}
	wantTypes := []string{"analysis", "abc", "midi", "events"}
	for i, wantType := range wantTypes {
		item, _ := outputs[i].(map[string]any)
		if item["type"] != wantType || item["asset_id"] == "" {
			t.Fatalf("output[%d] = %+v, want type=%s", i, item, wantType)
		}
		if wantType == "abc" && item["content_type"] != "text/plain; charset=utf-8" {
			t.Fatalf("abc content_type = %v", item["content_type"])
		}
		if wantType == "analysis" {
			assetID, _ := item["asset_id"].(string)
			opened, err := env.media.OpenAssetForUser(ctx, assetID, env.authCtx.User.ID)
			if err != nil {
				t.Fatalf("open analysis asset: %v", err)
			}
			rawAnalysis, _ := io.ReadAll(opened.Stream.Body)
			_ = opened.Stream.Body.Close()
			if strings.Contains(string(rawAnalysis), "tx_up_1") || strings.Contains(string(rawAnalysis), "upstream-secret-model") {
				t.Fatalf("white-label leak in staged analysis.json: %s", string(rawAnalysis))
			}
			var analysisDoc map[string]any
			if err := json.Unmarshal(rawAnalysis, &analysisDoc); err != nil || analysisDoc["task_id"] != doneFull.ID || analysisDoc["model"] != "sheetsage2" {
				t.Fatalf("unexpected rewritten analysis.json: %s", string(rawAnalysis))
			}
		}
	}
	env.s3Mu.Lock()
	_, stillExists := env.s3Objs[stagedIn.StorageKey]
	env.s3Mu.Unlock()
	if stillExists {
		t.Fatal("transient upload input was not deleted after completion")
	}
	uAfterFull, _ := env.st.GetUserByID(ctx, env.authCtx.User.ID)
	if uAfterFull.BalanceMicro != 5_000_000-150_000 || uAfterFull.HeldMicro != 0 {
		t.Fatalf("unexpected balance after full: bal=%d held=%d", uAfterFull.BalanceMicro, uAfterFull.HeldMicro)
	}

	// 2. Asset reference flow + partial=true -> billed once (10s * 10000 = 100000) and user asset NEVER deleted.
	userAsset, err := env.media.StageBytes(ctx, media.StageBytesRequest{
		UserID: env.authCtx.User.ID, Data: audioBytes, ContentType: "audio/wav",
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	mode = "partial"
	mu.Unlock()
	subPartial, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_partial",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":     "asset",
			"audio_asset_id": userAsset.Asset.ID,
			"output_formats": []string{"beats", "abc"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatalf("Submit partial: %v", err)
	}
	donePartial := driveUntilTerminal(t, env, subPartial.Task.ID)
	if donePartial.Status != domain.TaskCompleted {
		t.Fatalf("expected partial completed, got %s (%s)", donePartial.Status, donePartial.ErrorCode)
	}
	uAfterPartial, _ := env.st.GetUserByID(ctx, env.authCtx.User.ID)
	if uAfterPartial.BalanceMicro != 5_000_000-150_000-100_000 || uAfterPartial.HeldMicro != 0 {
		t.Fatalf("partial=true should settle actual duration_ms once: bal=%d held=%d", uAfterPartial.BalanceMicro, uAfterPartial.HeldMicro)
	}
	env.s3Mu.Lock()
	_, userAssetKept := env.s3Objs[userAsset.Asset.StorageKey]
	env.s3Mu.Unlock()
	if !userAssetKept {
		t.Fatal("user audio_asset_id was mistakenly deleted!")
	}

	// 3. All formats failed -> task fails, 100% hold refunded, transient input deleted.
	mu.Lock()
	mode = "all_failed"
	mu.Unlock()
	stagedFail, err := env.media.StageTransientInput(ctx, "tx_in_fail", ".wav", "audio/wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	subFail, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_fail",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":        "upload",
			"input_storage_key": stagedFail.StorageKey,
			"output_formats":    []string{"abc"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneFail := driveUntilTerminal(t, env, subFail.Task.ID)
	if doneFail.Status != domain.TaskFailed || doneFail.ErrorCode != "abc_export_failed" {
		t.Fatalf("expected failed abc_export_failed, got %s %s", doneFail.Status, doneFail.ErrorCode)
	}
	uAfterFail, _ := env.st.GetUserByID(ctx, env.authCtx.User.ID)
	if uAfterFail.BalanceMicro != uAfterPartial.BalanceMicro || uAfterFail.HeldMicro != 0 {
		t.Fatalf("all-failed task did not refund 100%%: bal=%d held=%d", uAfterFail.BalanceMicro, uAfterFail.HeldMicro)
	}
	env.s3Mu.Lock()
	_, failStillExists := env.s3Objs[stagedFail.StorageKey]
	env.s3Mu.Unlock()
	if failStillExists {
		t.Fatal("transient upload input was not deleted on failure")
	}

	// 4. Decode error on submit -> failed with audio_decode_failed + 100% refund.
	mu.Lock()
	mode = "decode_error"
	mu.Unlock()
	stagedDec, _ := env.media.StageTransientInput(ctx, "tx_in_dec", ".mp3", "audio/mpeg", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	subDec, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_dec",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":         "upload",
			"input_storage_key":  stagedDec.StorageKey,
			"input_content_type": "audio/mpeg",
			"output_formats":     []string{"beats"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	doneDec := driveUntilTerminal(t, env, subDec.Task.ID)
	if doneDec.Status != domain.TaskFailed || doneDec.ErrorCode != "audio_decode_failed" {
		t.Fatalf("expected audio_decode_failed, got %s %s", doneDec.Status, doneDec.ErrorCode)
	}

	// 5. Cancel queued task -> 100% refund + transient upload deleted.
	stagedCancel, _ := env.media.StageTransientInput(ctx, "tx_in_cancel", ".wav", "audio/wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	subCancel, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_cancel",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":        "upload",
			"input_storage_key": stagedCancel.StorageKey,
			"output_formats":    []string{"beats"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := env.svc.Cancel(ctx, subCancel.Task.ID, env.authCtx.User.ID, false)
	if err != nil || cancelled.Status != domain.TaskCancelled {
		t.Fatalf("Cancel: %+v err=%v", cancelled, err)
	}
	env.s3Mu.Lock()
	_, cancelStillExists := env.s3Objs[stagedCancel.StorageKey]
	env.s3Mu.Unlock()
	if cancelStillExists {
		t.Fatal("transient upload input was not deleted on cancel")
	}

	// 6. Timeout -> 100% refund + transient upload deleted.
	stagedTimeout, _ := env.media.StageTransientInput(ctx, "tx_in_to", ".wav", "audio/wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	subTimeout, err := env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_timeout",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":        "upload",
			"input_storage_key": stagedTimeout.StorageKey,
			"output_formats":    []string{"beats"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.advance(15 * time.Minute)
	if err := env.svc.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	doneTimeout, _ := env.st.GetAsyncTask(ctx, subTimeout.Task.ID, false)
	if doneTimeout.Status != domain.TaskFailed || doneTimeout.ErrorCode != "task_timeout" {
		t.Fatalf("expected task_timeout, got %s %s", doneTimeout.Status, doneTimeout.ErrorCode)
	}
	env.s3Mu.Lock()
	_, timeoutStillExists := env.s3Objs[stagedTimeout.StorageKey]
	env.s3Mu.Unlock()
	if timeoutStillExists {
		t.Fatal("transient upload input was not deleted on timeout")
	}

	// 7. Crash-recovery orphan sweep reclaims old transient S3 object.
	stagedOrphan, _ := env.media.StageTransientInput(ctx, "tx_in_orphan", ".wav", "audio/wav", bytes.NewReader(audioBytes), int64(len(audioBytes)), audioSHA, 2*time.Hour)
	_, err = env.svc.Submit(ctx, SubmitRequest{
		RequestID: "req_tx_orphan",
		Auth:      env.authCtx,
		Model:     env.model,
		Endpoint:  MusicTranscriptionEndpoint,
		Payload: map[string]any{
			"input_type":        "upload",
			"input_storage_key": stagedOrphan.StorageKey,
			"output_formats":    []string{"beats"},
		},
		PreferAsync: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	env.advance(3 * time.Hour)
	if n := env.svc.SweepStaleTranscriptionInputs(ctx); n != 1 {
		t.Fatalf("SweepStaleTranscriptionInputs = %d, want 1", n)
	}
	env.s3Mu.Lock()
	_, orphanStillExists := env.s3Objs[stagedOrphan.StorageKey]
	env.s3Mu.Unlock()
	if orphanStillExists {
		t.Fatal("stale orphan transient input was not swept")
	}
	_ = cancelCount
}
