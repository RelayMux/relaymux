package api

import (
	"crypto/rand"
	"encoding/base64"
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

func TestIndexTTS25AndVideoDubbingAPIEndToEnd(t *testing.T) {
	ctx := t.Context()
	const workerBearer = "wk-phase2-secret.ws-token"
	wavBytes := []byte("RIFF\x24\x00\x00\x00WAVEfmt-indextts25-payload")
	mp4Bytes := []byte("ftypisom-dubbed-mp4-payload")

	var speechSubmits atomic.Int32
	var dubSubmits atomic.Int32
	var lastSpeechReq map[string]any

	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+workerBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gpu_awakened": false})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/speech":
			speechSubmits.Add(1)
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			lastSpeechReq = req
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "idx_job_01", "status": "queued"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/speech/idx_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id":               "idx_job_01",
				"status":           "completed",
				"audio_format":     "wav",
				"duration_seconds": 3.05,
				"duration_ms":      3050,
				"metadata": map[string]any{
					"duration_ms":          3050,
					"sample_rate":          22050,
					"channels":             1,
					"chunks":               1,
					"mode":                 "controllable_clone",
					"duration_factor_used": 0.88,
					"slot_locked":          true,
					"upstream_repo":        "IndexTeam/IndexTTS-2.5",
					"license":              "IndexTTS Commercial",
				},
				"usage": map[string]any{"calls": 1, "audio_ms": 3050, "characters": 18},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/speech/idx_job_01/content":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavBytes)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos/dubbing":
			dubSubmits.Add(1)
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req["action"] == "prep" {
				writeJSON(w, http.StatusAccepted, map[string]any{"id": "dubp_job_01", "status": "queued"})
				return
			}
			if req["action"] == "lipsync" {
				writeJSON(w, http.StatusAccepted, map[string]any{"id": "dubl_job_01", "status": "queued"})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]any{"id": "dubm_job_01", "status": "queued"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubp_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id": "dubp_job_01", "status": "completed", "action": "prep",
				"duration_ms": 12000,
				"metadata":    map[string]any{"action": "prep", "duration_ms": 12000, "speaker_count": 1, "segment_count": 1, "license": "Apache-2.0"},
				"prep": map[string]any{
					"prep_job_id":       "dubp_job_01",
					"duration_ms":       12000,
					"detected_language": "zh",
					"bgm_uri":           "volume://video-dub-work/dubp_job_01/sep_bgm.wav",
					"speakers": []map[string]any{{
						"speaker_id":        "SPK_00",
						"ref_asset":         "spk_ref_SPK_00.wav",
						"ref_audio_url":     "https://worker.internal/secret/ref.wav",
						"sample_duration_s": 4.2,
						"sample_text":       "站住",
					}},
					"segments": []map[string]any{{
						"idx":           0,
						"start_s":       0.5,
						"end_s":         3.5,
						"slot_ms":       3000,
						"speaker_id":    "SPK_00",
						"text":          "站住别动",
						"seg_asset":     "seg_000.wav",
						"seg_audio_url": "https://worker.internal/secret/seg.wav",
					}},
				},
				"usage": map[string]any{"calls": 1, "output_video_ms": 12000},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubm_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id": "dubm_job_01", "status": "completed", "action": "mix",
				"duration_ms": 12000,
				"metadata":    map[string]any{"action": "mix", "duration_ms": 12000, "max_abs_drift_ms": 50, "all_fit_slot": true, "license": "Apache-2.0"},
				"usage":       map[string]any{"calls": 1, "output_video_ms": 12000},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubm_job_01/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Bytes)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubl_job_01":
			writeJSON(w, http.StatusOK, map[string]any{
				"id": "dubl_job_01", "status": "completed", "action": "lipsync",
				"duration_ms": 12000,
				"metadata": map[string]any{
					"action":               "lipsync",
					"lip_sync_mode":        "fast",
					"duration_ms":          12000,
					"gated_in_count":       2,
					"passthrough_count":    4,
					"gpu_frames_saved_pct": 66.7,
					"license":              "Apache-2.0 / MIT",
				},
				"usage": map[string]any{"calls": 1, "output_video_ms": 12000},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubl_job_01/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("ftypisom-lipsynced-mp4-payload"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer workerSrv.Close()

	srv, st, _, _, _ := setupYuE2APITestEnv(t, workerSrv.URL, workerBearer)
	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}

	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "phase2-conn", Driver: domain.ComputeDriverFake, CredentialJSON: `{"token":"ok"}`, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Publish art-modal-indextts25-v1
	idxArt, err := st.GetComputeArtifact(ctx, "art-modal-indextts25-v1")
	if err != nil {
		t.Fatalf("missing art-modal-indextts25-v1: %v", err)
	}
	idxDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "indextts25-prod", ConnectionID: conn.ID, ArtifactID: idxArt.ID, Driver: idxArt.Driver,
		AppName: "rm-indextts25", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.compute.Publish(ctx, actor, idxDep.ID, compute.PublishRequest{
		ModelID:        "indextts25",
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":5000}]}]}`,
		CostSpecJSON:   `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`,
	}); err != nil {
		t.Fatalf("publish indextts25: %v", err)
	}

	// Publish art-modal-video-dub-media-v1
	dubArt, err := st.GetComputeArtifact(ctx, "art-modal-video-dub-media-v1")
	if err != nil {
		t.Fatalf("missing art-modal-video-dub-media-v1: %v", err)
	}
	dubDep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "video-dub-media-prod", ConnectionID: conn.ID, ArtifactID: dubArt.ID, Driver: dubArt.Driver,
		AppName: "rm-video-dub-media", BaseURL: workerSrv.URL, InferenceSecret: workerBearer,
		LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.compute.Publish(ctx, actor, dubDep.ID, compute.PublishRequest{
		ModelID:        "video-dub-media",
		AccessMode:     domain.AccessPublic,
		BillingMode:    domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CostSpecJSON:   `{"v":1,"currency":"USD","items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":3000}]}]}`,
	}); err != nil {
		t.Fatalf("publish video-dub-media: %v", err)
	}

	cust, err := srv.AuthService().CreateUser(ctx, "phase2-user@example.test", rand.Text()+"U1!", domain.RoleUser, 5_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "phase2-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	refB64 := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wavBytes)

	// 1. Pre-hold validate rejections for IndexTTS-2.5 (missing reference_audio, emo_audio_url, bad emo_vector)
	for _, bad := range []string{
		`{"model":"indextts25","input":"Stop right there!"}`,
		`{"model":"indextts25","input":"Stop right there!","reference_audio":"` + refB64 + `","emo_audio_url":"https://evil.test/e.wav"}`,
		`{"model":"indextts25","input":"Stop right there!","reference_audio":"` + refB64 + `","emo_vector":[1.0,2.0]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/speech", strings.NewReader(bad))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d body=%s", bad, w.Code, w.Body.String())
		}
	}
	if speechSubmits.Load() != 0 {
		t.Fatalf("invalid indextts25 requests must not reach worker")
	}

	// 2. Valid IndexTTS-2.5 call with emo_audio + target_duration_ms -> 202 -> completed + white-label check
	idxBody := `{"model":"indextts25","input":"Stop right there!","language":"EN","reference_audio":"` + refB64 + `","emo_audio":"` + refB64 + `","emo_alpha":0.85,"target_duration_ms":3000,"response_format":"wav"}`
	req := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/audio/speech", strings.NewReader(idxBody))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/audio/speech indextts25 status=%d body=%s", w.Code, w.Body.String())
	}
	var idxTask map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &idxTask)
	idxTaskID := idxTask["id"].(string)

	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), idxTaskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if lastSpeechReq["target_duration_ms"] != float64(3000) || lastSpeechReq["emo_audio"] != refB64 {
		t.Fatalf("indextts25 worker did not receive emo_audio & target_duration_ms: %v", lastSpeechReq)
	}

	getIdx := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/tasks/"+idxTaskID, nil)
	getIdx.Header.Set("Authorization", "Bearer "+apiKey)
	gw := httptest.NewRecorder()
	srv.ServeHTTP(gw, getIdx)
	if gw.Code != http.StatusOK {
		t.Fatalf("GET /v1/tasks/%s status=%d", idxTaskID, gw.Code)
	}
	for _, leak := range []string{"IndexTeam", "IndexTTS-2.5", "upstream_repo", "license", workerBearer} {
		if strings.Contains(gw.Body.String(), leak) {
			t.Fatalf("white-label leak %q in indextts25 task: %s", leak, gw.Body.String())
		}
	}
	var idxDone map[string]any
	_ = json.Unmarshal(gw.Body.Bytes(), &idxDone)
	idxMeta := idxDone["result"].(map[string]any)["metadata"].(map[string]any)
	if idxMeta["slot_locked"] != true || idxMeta["duration_factor_used"] != 0.88 {
		t.Fatalf("missing slot_locked / duration_factor_used metadata: %v", idxMeta)
	}

	// 3. Video Dubbing endpoint pre-hold validate rejection of private volume:// URI
	badDub := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/videos/dubbing",
		strings.NewReader(`{"model":"video-dub-media","action":"prep","source_video_uri":"volume://secret/a.mp4"}`))
	badDub.Header.Set("Authorization", "Bearer "+apiKey)
	badDub.Header.Set("Content-Type", "application/json")
	bdw := httptest.NewRecorder()
	srv.ServeHTTP(bdw, badDub)
	if bdw.Code != http.StatusBadRequest || dubSubmits.Load() != 0 {
		t.Fatalf("expected 400 rejecting private volume URI, got %d submits=%d", bdw.Code, dubSubmits.Load())
	}

	// 4. Video Dubbing prep action -> white-label scrubbed prep result (zero internal URLs or volume URIs)
	prepReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/videos/dubbing",
		strings.NewReader(`{"model":"video-dub-media","action":"prep","source_video_b64":"`+base64.StdEncoding.EncodeToString(mp4Bytes)+`"}`))
	prepReq.Header.Set("Authorization", "Bearer "+apiKey)
	prepReq.Header.Set("Content-Type", "application/json")
	pw := httptest.NewRecorder()
	srv.ServeHTTP(pw, prepReq)
	if pw.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/videos/dubbing prep status=%d body=%s", pw.Code, pw.Body.String())
	}
	var prepTask map[string]any
	_ = json.Unmarshal(pw.Body.Bytes(), &prepTask)
	prepTaskID := prepTask["id"].(string)

	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), prepTaskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	gp := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/tasks/"+prepTaskID, nil)
	gp.Header.Set("Authorization", "Bearer "+apiKey)
	gpw := httptest.NewRecorder()
	srv.ServeHTTP(gpw, gp)
	if gpw.Code != http.StatusOK {
		t.Fatalf("GET prep task failed: %d", gpw.Code)
	}
	for _, leak := range []string{"worker.internal", "volume://", "bgm_uri", "ref_audio_url", "seg_audio_url"} {
		if strings.Contains(gpw.Body.String(), leak) {
			t.Fatalf("white-label leak %q in dubbing prep result: %s", leak, gpw.Body.String())
		}
	}

	// 5. Video Dubbing mix action -> staged signed /v1/media/ MP4 download
	mixReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/videos/dubbing",
		strings.NewReader(`{"model":"video-dub-media","action":"mix","prep_job_id":"dubp_job_01","dubbed_segments":[{"idx":0,"start_s":0.5,"end_s":3.5,"text":"Freeze!","audio_b64":"`+base64.StdEncoding.EncodeToString(wavBytes)+`"}]}`))
	mixReq.Header.Set("Authorization", "Bearer "+apiKey)
	mixReq.Header.Set("Content-Type", "application/json")
	mw := httptest.NewRecorder()
	srv.ServeHTTP(mw, mixReq)
	if mw.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/videos/dubbing mix status=%d body=%s", mw.Code, mw.Body.String())
	}
	var mixTask map[string]any
	_ = json.Unmarshal(mw.Body.Bytes(), &mixTask)
	mixTaskID := mixTask["id"].(string)

	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), mixTaskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	gm := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/tasks/"+mixTaskID, nil)
	gm.Header.Set("Authorization", "Bearer "+apiKey)
	gmw := httptest.NewRecorder()
	srv.ServeHTTP(gmw, gm)
	if gmw.Code != http.StatusOK {
		t.Fatalf("GET mix task failed: %d", gmw.Code)
	}
	var mixDone map[string]any
	_ = json.Unmarshal(gmw.Body.Bytes(), &mixDone)
	videoURL := mixDone["result"].(map[string]any)["video"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(videoURL, "/v1/media/") {
		t.Fatalf("expected signed /v1/media/ video URL, got %q", videoURL)
	}
	dlReq := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+videoURL, nil)
	dlW := httptest.NewRecorder()
	srv.ServeHTTP(dlW, dlReq)
	if dlW.Code != http.StatusOK || dlW.Body.String() != string(mp4Bytes) {
		t.Fatalf("hosted dubbed video download failed: status=%d len=%d", dlW.Code, dlW.Body.Len())
	}

	// 6. Phase 3 Lip-Sync: pre-hold 400 rejection of banned non-commercial wav2lip engine + valid fast lip-sync round-trip.
	badLS := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/videos/dubbing",
		strings.NewReader(`{"model":"video-dub-media","action":"lipsync","mix_job_id":"dubm_job_01","lip_sync_mode":"wav2lip"}`))
	badLS.Header.Set("Authorization", "Bearer "+apiKey)
	badLS.Header.Set("Content-Type", "application/json")
	blw := httptest.NewRecorder()
	srv.ServeHTTP(blw, badLS)
	if blw.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting banned non-commercial wav2lip, got %d body=%s", blw.Code, blw.Body.String())
	}

	lsReq := httptest.NewRequest(http.MethodPost, "https://api.studio.test/v1/videos/dubbing",
		strings.NewReader(`{"model":"video-dub-media","action":"lipsync","mix_job_id":"dubm_job_01","lip_sync_mode":"fast","max_yaw_deg":35}`))
	lsReq.Header.Set("Authorization", "Bearer "+apiKey)
	lsReq.Header.Set("Content-Type", "application/json")
	lsw := httptest.NewRecorder()
	srv.ServeHTTP(lsw, lsReq)
	if lsw.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/videos/dubbing lipsync status=%d body=%s", lsw.Code, lsw.Body.String())
	}
	var lsTask map[string]any
	_ = json.Unmarshal(lsw.Body.Bytes(), &lsTask)
	lsTaskID := lsTask["id"].(string)

	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), lsTaskID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	gls := httptest.NewRequest(http.MethodGet, "https://api.studio.test/v1/tasks/"+lsTaskID, nil)
	gls.Header.Set("Authorization", "Bearer "+apiKey)
	glsw := httptest.NewRecorder()
	srv.ServeHTTP(glsw, gls)
	if glsw.Code != http.StatusOK {
		t.Fatalf("GET lipsync task failed: %d", glsw.Code)
	}
	if strings.Contains(glsw.Body.String(), "Apache-2.0") || strings.Contains(glsw.Body.String(), "license") {
		t.Fatalf("white-label leak in lipsync response: %s", glsw.Body.String())
	}
	var lsDone map[string]any
	_ = json.Unmarshal(glsw.Body.Bytes(), &lsDone)
	lsMeta := lsDone["result"].(map[string]any)["metadata"].(map[string]any)
	if lsMeta["lip_sync_mode"] != "fast" || lsMeta["gpu_frames_saved_pct"] != 66.7 {
		t.Fatalf("unexpected lipsync metadata: %v", lsMeta)
	}
	lsVideoURL := lsDone["result"].(map[string]any)["video"].(map[string]any)["url"].(string)
	dlLS := httptest.NewRequest(http.MethodGet, "https://api.studio.test"+lsVideoURL, nil)
	dlLSW := httptest.NewRecorder()
	srv.ServeHTTP(dlLSW, dlLS)
	if dlLSW.Code != http.StatusOK || dlLSW.Body.String() != "ftypisom-lipsynced-mp4-payload" {
		t.Fatalf("hosted lipsynced video download failed: status=%d body=%s", dlLSW.Code, dlLSW.Body.String())
	}
}
