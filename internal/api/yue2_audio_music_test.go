package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/store"
)

func setupYuE2APITestEnv(t *testing.T, workerURL, workerBearer string, opts ...Option) (*Server, *store.Store, string, string, *bytes.Buffer) {
	t.Helper()
	ctx := t.Context()

	// Local in-memory S3 mock for media custody.
	var s3Mu sync.Mutex
	s3Objs := map[string][]byte{}
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/yue2-media/")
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
			w.Header().Set("Content-Type", "audio/wav")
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

	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: rand.Text()})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	fakeDrv := compute.NewFakeDriver(workerURL, workerBearer)
	baseOpts := []Option{
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(fakeDrv)),
	}
	baseOpts = append(baseOpts, opts...)
	srv, err := NewServer(st, nil, "yue2-test", logger, baseOpts...)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "yue2-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{
		BaseCurrency:   domain.USD,
		MarginFloorBPS: 2000, // 20% margin floor
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3Srv.URL,
		Region:          "auto",
		Bucket:          "yue2-media",
		AccessKeyID:     "AKIA_YUE2",
		SecretAccessKey: "SECRET_YUE2",
		ForcePathStyle:  true,
		SignedURLTTLSec: 900, // 15 minutes
		RetentionDays:   7,
	}, false); err != nil {
		t.Fatal(err)
	}

	return srv, st, adminTok, adminSess.CSRFToken, &logs
}

func TestYuE2PublicCommercialBillingAudioMSAndPerCall(t *testing.T) {
	ctx := t.Context()
	audioBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt-yue2-48khz-stereo-audio-bytes")
	const workerBearer = "wk-yue2-secret.ws-yue2-token"
	const sampleABC = "X:1\nM:4/4\nL:1/8\nQ:1/4=120\nK:C\nV: Vocal\nC2E2G2A2|\nV: Ins\nZ1|"

	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+workerBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gpu_awakened": false})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/music":
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "yue2_job_01", "status": "queued"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/music/yue2_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":               "yue2_job_01",
				"status":           "completed",
				"audio_format":     "wav",
				"duration_seconds": 42.35,
				"duration_ms":      42350,
				"metadata": map[string]any{
					"cot":                    "full",
					"abc_score":              sampleABC,
					"score_status":           "ready",
					"duration_ms":            42350,
					"sample_rate":            48000,
					"channels":               2,
					"seed_used":              42,
					"upstream_repo":          "m-a-p/YuE2-3B",
					"vae_repo":               "m-a-p/YuE2-Vae",
					"access_mode":            "public",
					"commercial_use_allowed": true,
					"license":                "INTERNAL-LICENSE-MARKER",
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/music/yue2_job_01/content":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(audioBytes)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
			writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer workerSrv.Close()

	srv, st, adminTok, adminCSRF, logs := setupYuE2APITestEnv(t, workerSrv.URL, workerBearer)
	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}

	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "yue2-conn", Driver: domain.ComputeDriverFake, CredentialJSON: `{"token":"ok"}`, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify built-in Modal YuE2 artifact is public & commercial-enabled, while lokarts-cv-onnx stays whitelist_only.
	yueArt, err := st.GetComputeArtifact(ctx, "art-modal-yue2-v1")
	if err != nil {
		t.Fatalf("missing art-modal-yue2-v1: %v", err)
	}
	lokartsArt, err := st.GetComputeArtifact(ctx, "art-modal-lokarts-cv-onnx-v1")
	if err != nil {
		t.Fatalf("missing art-modal-lokarts-cv-onnx-v1: %v", err)
	}

	// 1. lokarts-cv-onnx MUST still reject public or storefront publication.
	lokDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "lokarts-check", ConnectionID: conn.ID, ArtifactID: lokartsArt.ID, Driver: lokartsArt.Driver,
		AppName: "rm-lokarts", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.compute.Publish(ctx, actor, lokDep.ID, compute.PublishRequest{
		ModelID: "lokarts-cv-onnx", AccessMode: domain.AccessPublic, FixedMicro: 100_000, VisibleInStorefront: true,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":10000}]}]}`,
	}); err == nil {
		t.Fatal("lokarts-cv-onnx must reject public storefront publication")
	}

	// 2. Publish YuE2 in public storefront mode with audio_ms (per audio second) retail + procurement cost.
	yueDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "yue2-audio-ms", ConnectionID: conn.ID, ArtifactID: yueArt.ID, Driver: yueArt.Driver,
		AppName: "rm-yue2-prod", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Margin guard MUST reject lossy YuE2 route (cost 9000/s vs retail 10000/s violates 20% margin floor).
	if _, err := srv.compute.Publish(ctx, actor, yueDep.ID, compute.PublishRequest{
		ModelID:             "yue2",
		DisplayName:         "YuE2 Music",
		AccessMode:          domain.AccessPublic,
		BillingMode:         domain.BillingItems,
		RetailSpecJSON:      `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":9000}]}]}`,
		VisibleInStorefront: true,
	}); err == nil {
		t.Fatal("margin guard should reject YuE2 route below 20% margin floor")
	}

	// Healthy margin (retail 10,000 micro/sec vs cost 4,000 micro/sec -> 60% margin) succeeds publicly.
	pubRes, err := srv.compute.Publish(ctx, actor, yueDep.ID, compute.PublishRequest{
		ModelID:             "yue2",
		DisplayName:         "YuE2 Music",
		AccessMode:          domain.AccessPublic,
		BillingMode:         domain.BillingItems,
		RetailSpecJSON:      `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":4000}]}]}`,
		VisibleInStorefront: true,
	})
	if err != nil {
		t.Fatalf("publish public YuE2 audio_ms failed: %v", err)
	}
	if pubRes.Model.AccessMode != domain.AccessPublic || !pubRes.Model.VisibleInStorefront {
		t.Fatalf("expected public storefront YuE2 model, got %+v", pubRes.Model)
	}

	// Also verify YuE2 supports manual whitelist_only + per_call mode on a separate model ID.
	yuePerCallDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "yue2-per-call", ConnectionID: conn.ID, ArtifactID: yueArt.ID, Driver: yueArt.Driver,
		AppName: "rm-yue2-fixed", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	perCallPub, err := srv.compute.Publish(ctx, actor, yuePerCallDep.ID, compute.PublishRequest{
		ModelID:             "yue2-fixed-vip",
		AccessMode:          domain.AccessWhitelistOnly,
		BillingMode:         domain.BillingPerCall,
		FixedMicro:          300_000,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100000}]}]}`,
		VisibleInStorefront: false,
	})
	if err != nil {
		t.Fatalf("publish YuE2 per_call whitelist_only failed: %v", err)
	}
	if perCallPub.Model.AccessMode != domain.AccessWhitelistOnly || perCallPub.Model.BillingMode != domain.BillingPerCall {
		t.Fatalf("unexpected per_call model: %+v", perCallPub.Model)
	}

	// 3. Wildcard "*" API key invokes public YuE2 without duration -> verifies 60s default hold (600,000 micro)!
	cust, err := srv.AuthService().CreateUser(ctx, "rhythm-dev@example.test", rand.Text()+"U1!", domain.RoleUser, 2_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "wildcard-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// First submission: omit duration -> default 60s hold = 600,000 micro.
	postReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/music",
		strings.NewReader(`{"model":"yue2","prompt":"energetic synthwave","audio_format":"wav","cot":"full"}`))
	postReq.Header.Set("Authorization", "Bearer "+apiKey)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Idempotency-Key", "idem-yue2-default-60s")
	postW := httptest.NewRecorder()
	srv.ServeHTTP(postW, postReq)
	if postW.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/audio/music status=%d body=%s", postW.Code, postW.Body.String())
	}
	var submitted map[string]any
	if err := json.Unmarshal(postW.Body.Bytes(), &submitted); err != nil {
		t.Fatal(err)
	}
	if submitted["object"] != "audio.music" || submitted["status"] != "queued" {
		t.Fatalf("unexpected POST /v1/audio/music projection: %v", submitted)
	}
	if _, ok := submitted["created_at"].(float64); !ok {
		t.Fatalf("expected unix seconds created_at, got %T (%v)", submitted["created_at"], submitted["created_at"])
	}
	taskID := submitted["id"].(string)

	uHeld, _ := st.GetUserByID(ctx, cust.ID)
	if uHeld.HeldMicro != 600_000 || uHeld.BalanceMicro != 1_400_000 {
		t.Fatalf("expected 60s default hold=600000 balance=1400000, got held=%d bal=%d", uHeld.HeldMicro, uHeld.BalanceMicro)
	}

	// Second submission with duration_seconds=30 alias -> holds exactly 300,000 micro, then cancel via DELETE.
	aliasReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/music",
		strings.NewReader(`{"model":"yue2","prompt":"acoustic piano","duration_seconds":30}`))
	aliasReq.Header.Set("Authorization", "Bearer "+apiKey)
	aliasReq.Header.Set("Content-Type", "application/json")
	aliasW := httptest.NewRecorder()
	srv.ServeHTTP(aliasW, aliasReq)
	if aliasW.Code != http.StatusAccepted {
		t.Fatalf("POST duration_seconds status=%d body=%s", aliasW.Code, aliasW.Body.String())
	}
	var aliasTask map[string]any
	_ = json.Unmarshal(aliasW.Body.Bytes(), &aliasTask)
	uHeld2, _ := st.GetUserByID(ctx, cust.ID)
	if uHeld2.HeldMicro != 900_000 {
		t.Fatalf("expected cumulative hold 600000+300000=900000, got %d", uHeld2.HeldMicro)
	}
	// Cancel second task via DELETE /v1/audio/music/{id} -> 200 & refunds 300,000 hold!
	delReq := httptest.NewRequest(http.MethodDelete, "https://api.studio.test/v1/audio/music/"+aliasTask["id"].(string), nil)
	delReq.Header.Set("Authorization", "Bearer "+apiKey)
	delW := httptest.NewRecorder()
	srv.ServeHTTP(delW, delReq)
	if delW.Code != http.StatusOK || !strings.Contains(delW.Body.String(), `"object":"audio.music.deleted"`) || !strings.Contains(delW.Body.String(), `"deleted":true`) {
		t.Fatalf("DELETE /v1/audio/music/{id} failed: %d %s", delW.Code, delW.Body.String())
	}
	// Idempotent DELETE on already cancelled returns 200.
	delW2 := httptest.NewRecorder()
	srv.ServeHTTP(delW2, delReq.Clone(ctx))
	if delW2.Code != http.StatusOK {
		t.Fatalf("idempotent DELETE status=%d want=200", delW2.Code)
	}

	// 4. Drive first task through Poller: queued -> in_progress -> completed!
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller submit pass: %v", err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), taskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller complete pass: %v", err)
	}

	// Verify exact decoded audio_ms (42350ms) retail charge (423,500) & procurement cost (169,400)!
	uDone, _ := st.GetUserByID(ctx, cust.ID)
	wantCharge := int64(423_500) // 42350 / 1000 * 10000
	wantCost := int64(169_400)   // 42350 / 1000 * 4000
	if uDone.HeldMicro != 0 || uDone.BalanceMicro != 2_000_000-wantCharge {
		t.Fatalf("unexpected final balance=%d held=%d (want bal=%d held=0)", uDone.BalanceMicro, uDone.HeldMicro, 2_000_000-wantCharge)
	}
	// Verify Admin usage detail reports matching revenue & settled procurement cost (for margin analytics).
	taskRow, _ := st.GetAsyncTask(ctx, taskID, false)
	usageReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/usage/"+taskRow.RequestID, nil)
	usageReq.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
	usageReq.Header.Set(auth.CSRFHeaderName, adminCSRF)
	usageW := httptest.NewRecorder()
	srv.ServeHTTP(usageW, usageReq)
	if usageW.Code != http.StatusOK {
		t.Fatalf("admin usage detail status=%d body=%s", usageW.Code, usageW.Body.String())
	}
	var detail struct {
		RevenueMicro     int64 `json:"revenue_micro"`
		SettledCostMicro int64 `json:"settled_cost_micro"`
		ProfitMicro      int64 `json:"profit_micro"`
	}
	if err := json.Unmarshal(usageW.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.RevenueMicro != wantCharge || detail.SettledCostMicro != wantCost || detail.ProfitMicro != wantCharge-wantCost {
		t.Fatalf("margin accounting mismatch: %+v (want rev=%d cost=%d)", detail, wantCharge, wantCost)
	}

	// 5. Verify GET /v1/audio/music/{id} returns full absolute URL, safe metadata, and ZERO internal/vendor leaks!
	getReq := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/audio/music/"+taskID, nil)
	getReq.Header.Set("Authorization", "Bearer "+apiKey)
	getW := httptest.NewRecorder()
	srv.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET /v1/audio/music/{id} status=%d body=%s", getW.Code, getW.Body.String())
	}
	rawGet := getW.Body.String()
	for _, forbidden := range []string{"upstream_repo", "vae_repo", "m-a-p/YuE2-3B", "m-a-p/YuE2-Vae", "access_mode", "commercial_use_allowed", "INTERNAL-LICENSE-MARKER", workerBearer} {
		if strings.Contains(rawGet, forbidden) || strings.Contains(logs.String(), workerBearer) {
			t.Fatalf("white-label leak detected (%q) in response or logs: %s", forbidden, rawGet)
		}
	}
	var got map[string]any
	_ = json.Unmarshal([]byte(rawGet), &got)
	if got["object"] != "audio.music" || got["status"] != "completed" || got["audio_format"] != "wav" || got["mime_type"] != "audio/wav" {
		t.Fatalf("unexpected completed music projection: %s", rawGet)
	}
	absURL, _ := got["url"].(string)
	if !strings.HasPrefix(absURL, "https://api.studio.test/v1/media/") {
		t.Fatalf("expected absolute media URL, got %q", absURL)
	}
	meta, _ := got["metadata"].(map[string]any)
	if meta["cot"] != "full" || meta["score_status"] != "ready" || meta["abc_score"] != sampleABC ||
		int64(meta["duration_ms"].(float64)) != 42350 || int64(meta["sample_rate"].(float64)) != 48000 ||
		int64(meta["channels"].(float64)) != 2 || int64(meta["seed_used"].(float64)) != 42 {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	// DELETE on completed music task MUST return 409 Conflict.
	delCompleted := httptest.NewRequest(http.MethodDelete, "https://api.studio.test/v1/audio/music/"+taskID, nil)
	delCompleted.Header.Set("Authorization", "Bearer "+apiKey)
	delCW := httptest.NewRecorder()
	srv.ServeHTTP(delCW, delCompleted)
	if delCW.Code != http.StatusConflict || !strings.Contains(delCW.Body.String(), "music_not_cancellable") {
		t.Fatalf("DELETE completed task status=%d body=%s", delCW.Code, delCW.Body.String())
	}
	// Idempotent POST replay after completion returns unified audio.music with fresh absolute URL!
	replayReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/music",
		strings.NewReader(`{"model":"yue2","prompt":"energetic synthwave","audio_format":"wav","cot":"full"}`))
	replayReq.Header.Set("Authorization", "Bearer "+apiKey)
	replayReq.Header.Set("Content-Type", "application/json")
	replayReq.Header.Set("Idempotency-Key", "idem-yue2-default-60s")
	replayW := httptest.NewRecorder()
	srv.ServeHTTP(replayW, replayReq)
	if replayW.Code != http.StatusAccepted || !strings.Contains(replayW.Body.String(), `"object":"audio.music"`) ||
		!strings.Contains(replayW.Body.String(), "https://api.studio.test/v1/media/") {
		t.Fatalf("idempotent replay mismatch: %d %s", replayW.Code, replayW.Body.String())
	}
}

func TestAudioMusicLiveResignRetentionExpiryAndDiscovery(t *testing.T) {
	ctx := t.Context()
	audioBytes := []byte("RIFF\x24\x00\x00\x00WAVE-resign-test-audio")
	audioSum := sha256.Sum256(audioBytes)
	audioHex := hex.EncodeToString(audioSum[:])

	srv, st, _, _, _ := setupYuE2APITestEnv(t, "https://unused.example.test", "secret")
	cust, err := srv.AuthService().CreateUser(ctx, "resign-user@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	keyRec, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "resign-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	prov, _ := st.CreateProvider(ctx, domain.Provider{Name: "p-resign", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://unused.example.test", APIKey: "k", Enabled: true})
	_, _ = st.UpsertModel(ctx, domain.Model{ID: "yue2", DisplayName: "YuE2", Modality: domain.ModalityAudio, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: true})
	route, _ := st.CreateRoute(ctx, domain.ModelRoute{ModelID: "yue2", ProviderID: prov.ID, UpstreamModel: "yue2", PluginID: "managed-music", CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100}]}]}`, Enabled: true})

	// Stage real media bytes through media service so S3 object exists and can be streamed.
	now := time.Now().UTC()
	task, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{
			ID: "tsk_resign_yue2", UserID: cust.ID, APIKeyID: keyRec.ID, ModelID: "yue2",
			ProviderID: prov.ID, RouteID: route.ID, PluginID: "managed-music", Modality: domain.ModalityAudio,
			Endpoint: "/v1/audio/music", RequestJSON: `{"model":"yue2","prompt":"test"}`, ResultJSON: "{}",
			TimeoutAt: now.Add(10 * time.Minute),
		},
		Hold:          store.HoldRequest{RequestID: "req_resign_1", UserID: cust.ID, APIKeyID: keyRec.ID, ModelID: "yue2", HoldMicro: 1000, ForceWallet: true},
		MaxAsyncTasks: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
		TaskID: task.ID, UserID: cust.ID, Data: audioBytes, ContentType: "audio/wav",
	})
	if err != nil {
		t.Fatalf("StageBytes: %v", err)
	}
	// Persist completed task with a stale/expired signature inside result_json (simulating >15 min elapsed).
	staleExp := now.Add(-20 * time.Minute).Unix()
	stalePath := "/v1/media/" + staged.Asset.ID + "?exp=1000000&sig=deadbeef"
	resultJSON, _ := json.Marshal(map[string]any{
		"model":            "yue2",
		"audio_format":     "wav",
		"duration_seconds": 30.0,
		"audio": map[string]any{
			"asset_id":     staged.Asset.ID,
			"url":          stalePath,
			"content_type": "audio/wav",
			"size_bytes":   len(audioBytes),
			"sha256":       audioHex,
		},
		"metadata": map[string]any{
			"cot":          "full",
			"abc_score":    "X:1\nM:4/4\nK:C\nCDEF|",
			"score_status": "ready",
			"duration_ms":  30000,
			"sample_rate":  48000,
			"channels":     2,
			"seed_used":    7,
		},
	})
	if _, err := st.SQLDB().ExecContext(ctx,
		`UPDATE async_tasks SET status = 'completed', result_json = ?, updated_at = ?, completed_at = ? WHERE id = ?`,
		string(resultJSON), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), task.ID); err != nil {
		t.Fatal(err)
	}

	// 1. Expired signature directly on /v1/media/{id} returns 403 invalid_signature.
	expMediaReq := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+stalePath, nil)
	expMediaW := httptest.NewRecorder()
	srv.ServeHTTP(expMediaW, expMediaReq)
	if expMediaW.Code != http.StatusForbidden || !strings.Contains(expMediaW.Body.String(), "invalid_signature") {
		t.Fatalf("expired signature status=%d body=%s (staleExp=%d)", expMediaW.Code, expMediaW.Body.String(), staleExp)
	}

	// 2. Re-querying BOTH GET /v1/audio/music/{id} AND GET /v1/tasks/{id} returns fresh valid absolute URLs!
	for _, ep := range []string{"/v1/audio/music/" + task.ID, "/v1/tasks/" + task.ID} {
		req := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+ep, nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", ep, w.Code, w.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		freshAbs, _ := body["url"].(string)
		if !strings.HasPrefix(freshAbs, "https://api.studio.test/v1/media/"+staged.Asset.ID+"?exp=") || strings.Contains(freshAbs, "deadbeef") {
			t.Fatalf("GET %s did not return freshly signed absolute URL: %s", ep, w.Body.String())
		}
		if int64(body["url_expires_at"].(float64)) <= now.Unix() {
			t.Fatalf("GET %s url_expires_at not in future: %v", ep, body["url_expires_at"])
		}
		outputs, _ := body["outputs"].([]any)
		if len(outputs) != 1 || outputs[0].(map[string]any)["url"] != freshAbs {
			t.Fatalf("GET %s outputs mismatch: %v", ep, outputs)
		}
		// Download the freshly signed URL (no API key needed) and verify exact bytes & headers!
		parsed, _ := url.Parse(freshAbs)
		dlW := httptest.NewRecorder()
		srv.ServeHTTP(dlW, httptest.NewRequest(http.MethodGet, parsed.RequestURI(), nil))
		if dlW.Code != http.StatusOK || !bytes.Equal(dlW.Body.Bytes(), audioBytes) || dlW.Header().Get("Accept-Ranges") != "bytes" {
			t.Fatalf("GET fresh media from %s failed: code=%d ranges=%q", ep, dlW.Code, dlW.Header().Get("Accept-Ranges"))
		}
	}

	// 3. Expire 7-day retention on the media asset -> direct download returns 404, both GET endpoints return media_expired:true and no dead URL!
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE media_assets SET expires_at = ? WHERE id = ?`,
		now.Add(-time.Hour).Format(time.RFC3339Nano), staged.Asset.ID); err != nil {
		t.Fatal(err)
	}
	validSignedPath, _ := srv.media.SignPath(staged.Asset.ID, 15*time.Minute)
	retW := httptest.NewRecorder()
	srv.ServeHTTP(retW, httptest.NewRequest(http.MethodGet, validSignedPath, nil))
	if retW.Code != http.StatusNotFound {
		t.Fatalf("retention-expired media returned %d, want 404", retW.Code)
	}
	for _, ep := range []string{"/v1/audio/music/" + task.ID, "/v1/tasks/" + task.ID} {
		req := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+ep, nil)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s after retention expiry status=%d body=%s", ep, w.Code, w.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if body["media_expired"] != true {
			t.Fatalf("GET %s missing media_expired=true: %s", ep, w.Body.String())
		}
		if _, hasURL := body["url"]; hasURL {
			t.Fatalf("GET %s emitted stale url after retention expiry: %s", ep, w.Body.String())
		}
		if outputs, ok := body["outputs"].([]any); !ok || len(outputs) != 0 {
			t.Fatalf("GET %s expected empty outputs[], got %v", ep, body["outputs"])
		}
		if strings.Contains(w.Body.String(), "deadbeef") {
			t.Fatalf("GET %s leaked stale url inside result: %s", ep, w.Body.String())
		}
	}

	// 4. Verify discovery endpoints (/openapi.json, /llms.txt, /mcp) expose GET & DELETE /v1/audio/music/{id}.
	for _, ep := range []string{"/openapi.json", "/llms.txt"} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, ep, nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/v1/audio/music/{id}") {
			t.Fatalf("discovery %s missing /v1/audio/music/{id}: %d", ep, w.Code)
		}
	}
	mcpW := httptest.NewRecorder()
	srv.ServeHTTP(mcpW, httptest.NewRequest(http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_api_operations","arguments":{}}}`)))
	if mcpW.Code != http.StatusOK || !strings.Contains(mcpW.Body.String(), "/v1/audio/music/{id}") {
		t.Fatalf("MCP list_api_operations missing /v1/audio/music/{id}: %s", mcpW.Body.String())
	}
}

func TestTieredCORSDataPlaneAllowedAndControlPlaneBlocked(t *testing.T) {
	ctx := t.Context()
	srv, _, _, _, _ := setupYuE2APITestEnv(t, "https://unused.example.test", "sec",
		WithCORSAllowedOrigins([]string{"https://env-game.example.test"}))

	cust, _ := srv.AuthService().CreateUser(ctx, "cors-user@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	staged, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
		UserID: cust.ID, Data: []byte("RIFF\x24\x00\x00\x00WAVE-cors"), ContentType: "audio/wav",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Env-configured origin passes OPTIONS preflight on /v1/audio/music and /v1/media/{id}, never emits Allow-Credentials.
	preReq := httptest.NewRequest(http.MethodOptions, "/v1/audio/music", nil)
	preReq.Header.Set("Origin", "https://env-game.example.test")
	preReq.Header.Set("Access-Control-Request-Method", "POST")
	preReq.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type, Idempotency-Key")
	preW := httptest.NewRecorder()
	srv.ServeHTTP(preW, preReq)
	if preW.Code != http.StatusNoContent ||
		preW.Header().Get("Access-Control-Allow-Origin") != "https://env-game.example.test" ||
		!strings.Contains(preW.Header().Get("Access-Control-Allow-Headers"), "Idempotency-Key") ||
		!strings.Contains(preW.Header().Get("Access-Control-Allow-Methods"), "DELETE") ||
		preW.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("unexpected /v1/audio/music preflight: code=%d headers=%v", preW.Code, preW.Header())
	}

	// Media GET with allowed origin returns CORS headers + Content-Type + Accept-Ranges: bytes, zero Allow-Credentials.
	mediaReq := httptest.NewRequest(http.MethodGet, staged.SignedPath, nil)
	mediaReq.Header.Set("Origin", "https://env-game.example.test")
	mediaW := httptest.NewRecorder()
	srv.ServeHTTP(mediaW, mediaReq)
	if mediaW.Code != http.StatusOK ||
		mediaW.Header().Get("Access-Control-Allow-Origin") != "https://env-game.example.test" ||
		mediaW.Header().Get("Content-Type") != "audio/wav" ||
		mediaW.Header().Get("Accept-Ranges") != "bytes" ||
		mediaW.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("unexpected /v1/media CORS response: code=%d headers=%v", mediaW.Code, mediaW.Header())
	}

	// Disallowed origin gets 403 on OPTIONS and no Allow-Origin header.
	badPre := httptest.NewRequest(http.MethodOptions, "/v1/audio/music", nil)
	badPre.Header.Set("Origin", "https://evil.example.test")
	badPreW := httptest.NewRecorder()
	srv.ServeHTTP(badPreW, badPre)
	if badPreW.Code != http.StatusForbidden || badPreW.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin was not rejected: code=%d headers=%v", badPreW.Code, badPreW.Header())
	}

	// Public console-config MUST NOT expose CORS settings.
	pubW := httptest.NewRecorder()
	srv.ServeHTTP(pubW, httptest.NewRequest(http.MethodGet, "/api/v1/public/console-config", nil))
	if strings.Contains(pubW.Body.String(), "cors_allowed_origins") || strings.Contains(pubW.Body.String(), "env-game.example.test") {
		t.Fatalf("public console-config leaked CORS config: %s", pubW.Body.String())
	}

	// 2. Default zero-config server opens /v1/* with "*" while keeping /api/v1/* permanently blocked.
	defaultSrv, _, _, _, _ := setupYuE2APITestEnv(t, "https://unused.example.test", "sec")
	studioPre := httptest.NewRequest(http.MethodOptions, "/v1/audio/music/tsk_1", nil)
	studioPre.Header.Set("Origin", "https://studio.example.test")
	studioPreW := httptest.NewRecorder()
	defaultSrv.ServeHTTP(studioPreW, studioPre)
	if studioPreW.Code != http.StatusNoContent || studioPreW.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("default data-plane CORS did not allow *: code=%d headers=%v", studioPreW.Code, studioPreW.Header())
	}

	// 3. SECURITY RED LINE: /api/v1/* (Admin & Portal cookie endpoints) NEVER permit cross-site CORS, even with default "*"!
	for _, apiPath := range []string{"/api/v1/admin/settings", "/api/v1/portal/tasks", "/api/v1/auth/me"} {
		for _, method := range []string{http.MethodOptions, http.MethodGet} {
			req := httptest.NewRequest(method, apiPath, nil)
			req.Header.Set("Origin", "https://studio.example.test")
			w := httptest.NewRecorder()
			defaultSrv.ServeHTTP(w, req)
			if w.Header().Get("Access-Control-Allow-Origin") != "" || w.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatalf("SECURITY VIOLATION: %s %s emitted CORS headers: %v", method, apiPath, w.Header())
			}
		}
	}
}

func TestAudioMusicInstrumentalAliasValidationAndOpenAPI(t *testing.T) {
	ctx := t.Context()
	const workerBearer = "wk-alias.ws-secret"
	var gotMu sync.Mutex
	var gotUpstream map[string]any

	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gpu_awakened": false})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/music":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotMu.Lock()
			gotUpstream = body
			gotMu.Unlock()
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "yue2_alias_1", "status": "queued"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer workerSrv.Close()

	srv, st, _, _, _ := setupYuE2APITestEnv(t, workerSrv.URL, workerBearer)
	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "yue2-alias-conn", Driver: domain.ComputeDriverFake, CredentialJSON: `{"token":"ok"}`, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	yueArt, err := st.GetComputeArtifact(ctx, "art-modal-yue2-v1")
	if err != nil {
		t.Fatal(err)
	}
	yueDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "yue2-alias", ConnectionID: conn.ID, ArtifactID: yueArt.ID, Driver: yueArt.Driver,
		AppName: "rm-yue2-alias", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.compute.Publish(ctx, actor, yueDep.ID, compute.PublishRequest{
		ModelID: "yue2", DisplayName: "YuE2 Music", AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerCall, FixedMicro: 100_000, VisibleInStorefront: true,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
	}); err != nil {
		t.Fatal(err)
	}

	cust, err := srv.AuthService().CreateUser(ctx, "alias-user@example.test", rand.Text()+"U1!", domain.RoleUser, 500_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "alias-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Conflicting or non-boolean instrumental flags are rejected synchronously (400) with zero balance hold.
	for _, badBody := range []string{
		`{"model":"yue2","prompt":"piano","instrumental":true,"is_instrumental":false}`,
		`{"model":"yue2","prompt":"piano","instrumental":"yes"}`,
		`{"model":"yue2","prompt":"piano","is_instrumental":"true"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/music", strings.NewReader(badBody))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %s returned %d, want 400 (resp=%s)", badBody, w.Code, w.Body.String())
		}
	}
	uAfterBad, _ := st.GetUserByID(ctx, cust.ID)
	if uAfterBad.HeldMicro != 0 || uAfterBad.BalanceMicro != 500_000 {
		t.Fatalf("rejected requests should not hold funds: held=%d bal=%d", uAfterBad.HeldMicro, uAfterBad.BalanceMicro)
	}

	// 2. Compatible alias is_instrumental=true is normalized to canonical instrumental=true upstream.
	okReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/music",
		strings.NewReader(`{"model":"yue2","prompt":"bamboo flute","is_instrumental":true,"duration":30,"audio_format":"flac"}`))
	okReq.Header.Set("Authorization", "Bearer "+apiKey)
	okReq.Header.Set("Content-Type", "application/json")
	okW := httptest.NewRecorder()
	srv.ServeHTTP(okW, okReq)
	if okW.Code != http.StatusAccepted {
		t.Fatalf("POST is_instrumental=true status=%d body=%s", okW.Code, okW.Body.String())
	}
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("ProcessOnce: %v", err)
	}
	gotMu.Lock()
	upstream := gotUpstream
	gotMu.Unlock()
	if upstream["instrumental"] != true {
		t.Fatalf("expected worker to receive instrumental=true, got %+v", upstream)
	}
	if _, leaked := upstream["is_instrumental"]; leaked {
		t.Fatalf("worker must not receive raw is_instrumental alias: %+v", upstream)
	}

	// 3. /openapi.json exposes AudioMusicRequest schema with canonical instrumental + deprecated is_instrumental alias,
	//    and /llms.txt documents the canonical /v1/audio/music payload.
	oaW := httptest.NewRecorder()
	srv.ServeHTTP(oaW, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if oaW.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json = %d", oaW.Code)
	}
	var oa map[string]any
	if err := json.Unmarshal(oaW.Body.Bytes(), &oa); err != nil {
		t.Fatal(err)
	}
	musicPost := oa["paths"].(map[string]any)["/v1/audio/music"].(map[string]any)["post"].(map[string]any)
	if musicPost["requestBody"] == nil {
		t.Fatalf("openapi /v1/audio/music missing requestBody: %+v", musicPost)
	}
	musicResps := musicPost["responses"].(map[string]any)
	if musicResps["202"] == nil || musicResps["400"] == nil {
		t.Fatalf("openapi /v1/audio/music missing 202/400 responses: %+v", musicResps)
	}
	musicSchema := oa["components"].(map[string]any)["schemas"].(map[string]any)["AudioMusicRequest"].(map[string]any)
	props := musicSchema["properties"].(map[string]any)
	if props["instrumental"] == nil || props["is_instrumental"] == nil || props["duration"] == nil || props["audio_format"] == nil {
		t.Fatalf("openapi AudioMusicRequest missing expected properties: %+v", props)
	}
	if props["is_instrumental"].(map[string]any)["deprecated"] != true {
		t.Fatalf("expected is_instrumental to be marked deprecated in OpenAPI: %+v", props["is_instrumental"])
	}
	llmsW := httptest.NewRecorder()
	srv.ServeHTTP(llmsW, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if llmsW.Code != http.StatusOK || !strings.Contains(llmsW.Body.String(), `"instrumental":true`) || !strings.Contains(llmsW.Body.String(), "is_instrumental") {
		t.Fatalf("/llms.txt missing /v1/audio/music canonical hint: %s", llmsW.Body.String())
	}
}
