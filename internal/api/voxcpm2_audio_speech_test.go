package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestVoxCPM2ManagedSpeechEndToEndAndValidation(t *testing.T) {
	ctx := t.Context()
	mp3Bytes := []byte("ID3\x04\x00\x00\x00\x00\x00\x10voxcpm2-48khz-audio-payload")
	const workerBearer = "wk-voxcpm2-secret.ws-token"
	var workerSubmits atomic.Int32

	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+workerBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gpu_awakened": false})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/speech":
			workerSubmits.Add(1)
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req["model"] != "voxcpm2" || req["input"] == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "vox_job_01", "status": "queued"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/speech/vox_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":               "vox_job_01",
				"status":           "completed",
				"audio_format":     "mp3",
				"duration_seconds": 12.5,
				"duration_ms":      12500,
				"metadata": map[string]any{
					"duration_ms":            12500,
					"sample_rate":            48000,
					"channels":               1,
					"chunks":                 2,
					"mode":                   "voice_design",
					"seed_used":              7,
					"upstream_repo":          "openbmb/VoxCPM2",
					"license":                "Apache-2.0",
					"access_mode":            "public",
					"commercial_use_allowed": true,
				},
				"usage": map[string]any{
					"calls":      1,
					"audio_ms":   12500,
					"characters": 40,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/speech/vox_job_01/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(mp3Bytes)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
			writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer workerSrv.Close()

	srv, st, _, _, _ := setupYuE2APITestEnv(t, workerSrv.URL, workerBearer)
	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}

	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "voxcpm2-conn", Driver: domain.ComputeDriverFake, CredentialJSON: `{"token":"ok"}`, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	voxArt, err := st.GetComputeArtifact(ctx, "art-modal-voxcpm2-v1")
	if err != nil {
		t.Fatalf("missing art-modal-voxcpm2-v1: %v", err)
	}
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "voxcpm2-prod", ConnectionID: conn.ID, ArtifactID: voxArt.ID, Driver: voxArt.Driver,
		AppName: "rm-voxcpm2", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	pubRes, err := srv.compute.Publish(ctx, actor, dep.ID, compute.PublishRequest{
		ModelID:             "voxcpm2",
		DisplayName:         "VoxCPM2 48kHz Speech & Dubbing",
		AccessMode:          domain.AccessPublic,
		BillingMode:         domain.BillingItems,
		RetailSpecJSON:      `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":5000}]}]}`,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`,
		VisibleInStorefront: true,
	})
	if err != nil {
		t.Fatalf("publish voxcpm2 failed: %v", err)
	}
	if pubRes.Model.AccessMode != domain.AccessPublic || !pubRes.Model.VisibleInStorefront {
		t.Fatalf("unexpected voxcpm2 model: %+v", pubRes.Model)
	}

	cust, err := srv.AuthService().CreateUser(ctx, "dub-dev@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "speech-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Pre-hold validate(ctx) rejections MUST return 400 with ZERO balance held and ZERO worker calls.
	for _, badBody := range []string{
		`{"model":"voxcpm2","input":"   "}`,
		`{"model":"voxcpm2","input":"hello","response_format":"ogg"}`,
		`{"model":"voxcpm2","input":"hello","response_format":"mp3","audio_format":"wav"}`,
		`{"model":"voxcpm2","input":"hello","speed":3.0}`,
		`{"model":"voxcpm2","input":"hello","reference_audio_url":"https://example.test/ref.wav"}`,
		`{"model":"voxcpm2","input":"hello","reference_audio":"volume://models/ref.wav"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/speech", strings.NewReader(badBody))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d body=%s", badBody, w.Code, w.Body.String())
		}
	}
	if workerSubmits.Load() != 0 {
		t.Fatalf("invalid requests must never hit worker, got %d calls", workerSubmits.Load())
	}
	u0, _ := st.GetUserByID(ctx, cust.ID)
	if u0.HeldMicro != 0 || u0.BalanceMicro != 1_000_000 {
		t.Fatalf("invalid requests must hold zero balance, got held=%d bal=%d", u0.HeldMicro, u0.BalanceMicro)
	}

	// 2. Valid async speech submission -> 202 -> process -> poll -> signed media download + white-label check.
	postReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/speech",
		strings.NewReader(`{"model":"voxcpm2","input":"2026年第四季度开源语音模型成本下降了68.5%。","voice":"zh_promo_male","instructions":"沉稳大气","response_format":"mp3","seed":7}`))
	postReq.Header.Set("Authorization", "Bearer "+apiKey)
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Idempotency-Key", "idem-voxcpm2-01")
	postW := httptest.NewRecorder()
	srv.ServeHTTP(postW, postReq)
	if postW.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/audio/speech status=%d body=%s", postW.Code, postW.Body.String())
	}
	var submitted map[string]any
	if err := json.Unmarshal(postW.Body.Bytes(), &submitted); err != nil {
		t.Fatal(err)
	}
	taskID, _ := submitted["id"].(string)
	if taskID == "" || submitted["status"] != "queued" {
		t.Fatalf("unexpected 202 task payload: %v", submitted)
	}

	// Drive queued submission and completion poll deterministically.
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller submit pass: %v", err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), taskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller complete pass: %v", err)
	}

	getReq := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/tasks/"+taskID, nil)
	getReq.Header.Set("Authorization", "Bearer "+apiKey)
	getW := httptest.NewRecorder()
	srv.ServeHTTP(getW, getReq)
	if getW.Code != http.StatusOK {
		t.Fatalf("GET /v1/tasks/%s status=%d body=%s", taskID, getW.Code, getW.Body.String())
	}
	bodyStr := getW.Body.String()
	for _, leak := range []string{"openbmb", "VoxCPM2", "Apache-2.0", "upstream_repo", "access_mode", workerBearer} {
		if strings.Contains(bodyStr, leak) {
			t.Fatalf("white-label leak %q in GET /v1/tasks response: %s", leak, bodyStr)
		}
	}
	var taskView map[string]any
	if err := json.Unmarshal(getW.Body.Bytes(), &taskView); err != nil {
		t.Fatal(err)
	}
	if taskView["status"] != "completed" {
		t.Fatalf("expected completed task, got %v", taskView)
	}
	resObj, _ := taskView["result"].(map[string]any)
	meta, _ := resObj["metadata"].(map[string]any)
	if meta["duration_ms"] != float64(12500) || meta["sample_rate"] != float64(48000) || meta["chunks"] != float64(2) || meta["mode"] != "voice_design" {
		t.Fatalf("unexpected speech metadata: %v", meta)
	}
	audioObj, _ := resObj["audio"].(map[string]any)
	mediaURL, _ := audioObj["url"].(string)
	if !strings.HasPrefix(mediaURL, "/v1/media/") {
		t.Fatalf("expected signed /v1/media/ URL, got %q", mediaURL)
	}

	// Download hosted audio via signed URL (no API key needed; signature authenticates).
	dlReq := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+mediaURL, nil)
	dlW := httptest.NewRecorder()
	srv.ServeHTTP(dlW, dlReq)
	if dlW.Code != http.StatusOK || dlW.Body.String() != string(mp3Bytes) {
		t.Fatalf("hosted audio download failed: status=%d len=%d", dlW.Code, dlW.Body.Len())
	}

	// Verify billing settled accurately (12.5s -> 13s or ceil/exact audio_ms; held_micro must be 0).
	uDone, _ := st.GetUserByID(ctx, cust.ID)
	if uDone.HeldMicro != 0 || uDone.BalanceMicro >= 1_000_000 {
		t.Fatalf("expected settled wallet with held=0 and deducted balance, got held=%d bal=%d", uDone.HeldMicro, uDone.BalanceMicro)
	}
}
