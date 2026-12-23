package api

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/multimodal"
)

func makePCM16WAV(sampleRate uint32, channels uint16, durationMs int64) []byte {
	numFrames := uint64(durationMs) * uint64(sampleRate) / 1000
	blockAlign := channels * 2
	dataSize := uint32(numFrames * uint64(blockAlign))
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], channels)
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*uint32(blockAlign))
	binary.LittleEndian.PutUint16(buf[32:34], blockAlign)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	return buf
}

func makeMinimalFLAC(sampleRate uint32, channels uint8, totalSamples uint64) []byte {
	// fLaC (4) + last-metadata STREAMINFO hdr (4) + STREAMINFO body (34) + minimal frame bytes (4)
	buf := make([]byte, 46)
	copy(buf[0:4], "fLaC")
	buf[4] = 0x80 // isLast=1, type=0 (STREAMINFO)
	buf[5] = 0
	buf[6] = 0
	buf[7] = 34
	// Byte offsets 18..25 hold 20-bit sampleRate, 3-bit channels-1, 5-bit bps-1 (16-1=15), 36-bit totalSamples.
	chMinus1 := uint32(channels-1) & 0x07
	bpsMinus1 := uint32(15) & 0x1F
	buf[18] = byte(sampleRate >> 12)
	buf[19] = byte(sampleRate >> 4)
	buf[20] = byte((sampleRate&0x0F)<<4) | byte(chMinus1<<1) | byte((bpsMinus1>>4)&0x01)
	buf[21] = byte((bpsMinus1&0x0F)<<4) | byte((totalSamples>>32)&0x0F)
	buf[22] = byte(totalSamples >> 24)
	buf[23] = byte(totalSamples >> 16)
	buf[24] = byte(totalSamples >> 8)
	buf[25] = byte(totalSamples)
	buf[42] = 0xFF
	buf[43] = 0xF8
	return buf
}

func makeMinimalMP3WithID3() []byte {
	// ID3v2.3 header (10 bytes, size 0) + valid MPEG1 Layer III 128kbps 44.1kHz frame header (0xFF 0xFB 0x90 0x00) + padding.
	buf := make([]byte, 128)
	copy(buf[0:3], "ID3")
	buf[3] = 3
	buf[10] = 0xFF
	buf[11] = 0xFB
	buf[12] = 0x90
	buf[13] = 0x00
	return buf
}

func buildMultipartBody(t *testing.T, boundary string, order []string, fields map[string]string, filename string, fileBytes []byte) (io.Reader, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if boundary != "" {
		if err := mw.SetBoundary(boundary); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range order {
		if key == "file" {
			fw, err := mw.CreateFormFile("file", filename)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write(fileBytes)
			continue
		}
		if v, ok := fields[key]; ok {
			_ = mw.WriteField(key, v)
		}
	}
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

func driveServerTaskToTerminal(t *testing.T, srv *Server, taskID string) domain.AsyncTask {
	t.Helper()
	ctx := t.Context()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if err := srv.multimodal.ProcessOnce(ctx); err != nil {
			t.Fatalf("ProcessOnce: %v", err)
		}
		got, err := srv.fullStore.GetAsyncTask(ctx, taskID, false)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status.IsTerminal() {
			return got
		}
		time.Sleep(25 * time.Millisecond)
	}
	got, _ := srv.fullStore.GetAsyncTask(ctx, taskID, false)
	t.Fatalf("task %s stuck in %s", taskID, got.Status)
	return got
}

func TestMusicTranscriptionA1ThroughA8Matrix(t *testing.T) {
	ctx := t.Context()
	const workerBearer = "wk-sheetsage2-secret.ws-token"

	var (
		wMu             sync.Mutex
		workerMode      = "full" // "full" | "partial" | "queued"
		lastUploadedLen int64
		jobSeq          int
	)
	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+workerBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		wMu.Lock()
		mode := workerMode
		wMu.Unlock()

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/music/transcriptions":
			mr, err := r.MultipartReader()
			if err != nil {
				http.Error(w, "need multipart", http.StatusBadRequest)
				return
			}
			var n int64
			for {
				p, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if p.FormName() == "file" {
					n, _ = io.Copy(io.Discard, p)
				} else {
					_, _ = io.Copy(io.Discard, p)
				}
			}
			wMu.Lock()
			lastUploadedLen = n
			jobSeq++
			jid := fmt.Sprintf("ss2_job_%d", jobSeq)
			wMu.Unlock()
			writeJSON(w, http.StatusAccepted, map[string]any{"id": jid, "status": "queued"})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/audio/music/transcriptions/") && !strings.Contains(r.URL.Path, "/outputs/"):
			if mode == "queued" {
				writeJSON(w, http.StatusOK, map[string]any{"status": "in_progress"})
				return
			}
			if mode == "partial" {
				writeJSON(w, http.StatusOK, map[string]any{
					"status":      "completed",
					"duration_ms": 10000,
					"metadata": map[string]any{
						"duration_ms":    10000,
						"model_revision": "sheetsage2-v1",
						"format_status":  map[string]any{"beats": "ready", "abc": "failed"},
						"format_errors":  map[string]any{"abc": map[string]any{"code": "abc_export_failed", "message": "failed to quantize ABC"}},
						"partial":        true,
					},
					"outputs": []map[string]any{{"type": "analysis"}},
				})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":      "completed",
				"duration_ms": 12000,
				"metadata": map[string]any{
					"duration_ms":    12000,
					"model_revision": "sheetsage2-v1",
					"format_status": map[string]any{
						"beats": "ready", "melody": "ready", "chords": "ready", "key": "ready",
						"structure": "ready", "abc": "ready", "midi": "ready", "events": "ready",
					},
					"partial": false,
				},
				"outputs": []map[string]any{
					{"type": "analysis"}, {"type": "abc"}, {"type": "midi"}, {"type": "events"},
				},
			})

		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/outputs/"):
			parts := strings.Split(r.URL.Path, "/outputs/")
			switch parts[len(parts)-1] {
			case "analysis":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"schema_version":"1.0","duration_ms":12000,"model":"sheetsage2","beats":[{"time_ms":500,"beat_in_bar":1,"meter":[4,4]}],"downbeats_ms":[500],"melody":[],"chords":[],"key":[],"structure":[]}`)
			case "abc":
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, "X:1\nM:4/4\nL:1/8\nK:C\nC2E2G2A2|\n")
			case "midi":
				w.Header().Set("Content-Type", "audio/midi")
				_, _ = w.Write([]byte("MThd\x00\x00\x00\x06\x00\x01\x00\x01\x00\x60"))
			case "events":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"events":[{"type":"beat","time_ms":500}]}`)
			default:
				http.NotFound(w, r)
			}

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
			writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer workerSrv.Close()

	// Setup local S3 + Server with CORS whitelist.
	srv, st, _, _, _ := setupYuE2APITestEnv(t, workerSrv.URL, workerBearer,
		WithCORSAllowedOrigins([]string{"https://studio.example.test"}))

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "ss2-provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: workerSrv.URL, APIKey: workerBearer, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Primary full-capability sheetsage2 model (10,000 micro/sec retail, 2,000 micro/sec cost).
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "sheetsage2", DisplayName: "SheetSage2", Modality: domain.ModalityAudio,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingItems,
		RetailSpecJSON:      `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CapabilitiesJSON:    domain.DefaultSheetSage2CapabilitiesJSON(),
		VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "sheetsage2", ProviderID: prov.ID, UpstreamModel: "sheetsage2",
		PluginID:     "managed-transcription",
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`,
		Enabled:      true,
	}); err != nil {
		t.Fatal(err)
	}

	// Beats-only mock model (A1/A4 capability rejection without silent downgrade).
	beatsOnlyCaps := `{"music_transcription":{"input_types":["upload"],"audio_formats":["wav"],"max_upload_bytes":1048576,"min_duration_ms":2000,"max_duration_ms":300000,"output_formats":["beats"],"default_output_formats":["beats"]}}`
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "beats-only-tx", DisplayName: "Beats Only", Modality: domain.ModalityAudio,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingItems,
		RetailSpecJSON:   `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":5000}]}]}`,
		CapabilitiesJSON: beatsOnlyCaps, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	// Non-transcription audio model (must be rejected with 400 invalid_model).
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "plain-audio", DisplayName: "Plain Audio", Modality: domain.ModalityAudio,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 10000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	// Whitelist-only transcription model for access control verification.
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "vip-tx", DisplayName: "VIP TX", Modality: domain.ModalityAudio,
		AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingPerCall, FixedMicro: 10000,
		CapabilitiesJSON: domain.DefaultSheetSage2CapabilitiesJSON(), Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	userA, err := srv.AuthService().CreateUser(ctx, "user-a@example.test", rand.Text()+"A1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, keyA, err := srv.AuthService().CreateAPIKey(ctx, userA.ID, "key-a", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	userB, err := srv.AuthService().CreateUser(ctx, "user-b@example.test", rand.Text()+"B1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, keyB, err := srv.AuthService().CreateAPIKey(ctx, userB.ID, "key-b", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// --- A1: GET /v1/models capability discovery + visibility ---
	reqModels := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	reqModels.Header.Set("Authorization", "Bearer "+keyA)
	recModels := httptest.NewRecorder()
	srv.ServeHTTP(recModels, reqModels)
	if recModels.Code != http.StatusOK {
		t.Fatalf("GET /v1/models = %d %s", recModels.Code, recModels.Body.String())
	}
	var modelsList struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal(recModels.Body.Bytes(), &modelsList)
	foundSS2 := false
	for _, m := range modelsList.Data {
		if m["id"] == "vip-tx" {
			t.Fatal("whitelist_only model vip-tx leaked into GET /v1/models for wildcard key")
		}
		if m["id"] == "sheetsage2" {
			foundSS2 = true
			caps, _ := m["capabilities"].(map[string]any)
			mt, _ := caps["music_transcription"].(map[string]any)
			if mt == nil || int64(mt["max_upload_bytes"].(float64)) != 134217728 {
				t.Fatalf("unexpected capabilities.music_transcription: %+v", caps)
			}
		}
	}
	if !foundSS2 {
		t.Fatal("sheetsage2 missing from GET /v1/models")
	}

	// OpenAPI & llms.txt discovery include transcription routes.
	for _, ep := range []string{"/openapi.json", "/llms.txt"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ep, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/v1/audio/music/transcriptions") {
			t.Fatalf("%s missing transcription endpoint: status=%d", ep, rec.Code)
		}
	}

	validWav3s := makePCM16WAV(16000, 1, 3000)

	// --- A1: Capability & access rejections ---
	doMultipart := func(apiKey, idemKey string, body io.Reader, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/music/transcriptions", body)
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		req.Header.Set("Content-Type", ct)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Keyless 401 before body read.
	bNoAuth, ctNoAuth := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "a.wav", validWav3s)
	if rec := doMultipart("", "", bNoAuth, ctNoAuth); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 keyless, got %d", rec.Code)
	}
	// Model without capability -> 400 invalid_model.
	bPlain, ctPlain := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "plain-audio"}, "a.wav", validWav3s)
	if rec := doMultipart(keyA, "", bPlain, ctPlain); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_model") {
		t.Fatalf("expected 400 invalid_model, got %d %s", rec.Code, rec.Body.String())
	}
	// Whitelist model -> 403 model_not_allowed.
	bVip, ctVip := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "vip-tx"}, "a.wav", validWav3s)
	if rec := doMultipart(keyA, "", bVip, ctVip); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "model_not_allowed") {
		t.Fatalf("expected 403 model_not_allowed, got %d %s", rec.Code, rec.Body.String())
	}
	// Beats-only model rejects ["beats","abc"] -> 400 unsupported_output_format.
	bUnsupFmt, ctUnsupFmt := buildMultipartBody(t, "", []string{"model", "output_formats", "file"},
		map[string]string{"model": "beats-only-tx", "output_formats": `["beats","abc"]`}, "a.wav", validWav3s)
	if rec := doMultipart(keyA, "", bUnsupFmt, ctUnsupFmt); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unsupported_output_format") {
		t.Fatalf("expected 400 unsupported_output_format, got %d %s", rec.Code, rec.Body.String())
	}
	// Duplicate or empty output_formats -> 400 invalid_request.
	for _, badFmts := range []string{`[]`, `["beats","beats"]`} {
		bDup, ctDup := buildMultipartBody(t, "", []string{"model", "output_formats", "file"},
			map[string]string{"model": "sheetsage2", "output_formats": badFmts}, "a.wav", validWav3s)
		if rec := doMultipart(keyA, "", bDup, ctDup); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
			t.Fatalf("expected 400 invalid_request for %s, got %d %s", badFmts, rec.Code, rec.Body.String())
		}
	}

	// --- A2: Pure-Go magic / size / corrupt / duration preflight + >32 MiB valid WAV ---
	// Fake .wav containing PNG magic -> 415 unsupported_audio_format.
	fakePNG := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("A"), 128)...)
	bFake, ctFake := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "fake.wav", fakePNG)
	if rec := doMultipart(keyA, "", bFake, ctFake); rec.Code != http.StatusUnsupportedMediaType || !strings.Contains(rec.Body.String(), "unsupported_audio_format") {
		t.Fatalf("expected 415 unsupported_audio_format, got %d %s", rec.Code, rec.Body.String())
	}
	// Corrupt WAV header -> 422 audio_decode_failed.
	bCorrupt, ctCorrupt := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "bad.wav", []byte("RIFF\x10\x00\x00\x00WAVEfmt-broken"))
	if rec := doMultipart(keyA, "", bCorrupt, ctCorrupt); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "audio_decode_failed") {
		t.Fatalf("expected 422 audio_decode_failed, got %d %s", rec.Code, rec.Body.String())
	}
	// WAV duration < 2000ms (1000ms) -> 422 duration_out_of_range.
	bShort, ctShort := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "short.wav", makePCM16WAV(16000, 1, 1000))
	if rec := doMultipart(keyA, "", bShort, ctShort); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "duration_out_of_range") {
		t.Fatalf("expected 422 duration_out_of_range for 1s WAV, got %d %s", rec.Code, rec.Body.String())
	}
	// FLAC duration > 300000ms (305s) -> 422 duration_out_of_range.
	bLongFLAC, ctLongFLAC := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "long.flac", makeMinimalFLAC(44100, 2, 44100*305))
	if rec := doMultipart(keyA, "", bLongFLAC, ctLongFLAC); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "duration_out_of_range") {
		t.Fatalf("expected 422 duration_out_of_range for 305s FLAC, got %d %s", rec.Code, rec.Body.String())
	}
	// Stream > 128 MiB WAV (without allocating 128 MiB in RAM) -> 413 file_too_large!
	{
		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		formCT := mw.FormDataContentType()
		go func() {
			_ = mw.WriteField("model", "sheetsage2")
			fw, err := mw.CreateFormFile("file", "huge.wav")
			if err == nil {
				hdr := makePCM16WAV(48000, 2, 10000)
				_, _ = fw.Write(hdr[:44])
				zeros := make([]byte, 64<<10)
				rem := int64(domain.DefaultTranscriptionMaxUploadBytes) + 1024 - 44
				for rem > 0 {
					n := min(rem, int64(len(zeros)))
					if _, wErr := fw.Write(zeros[:n]); wErr != nil {
						break
					}
					rem -= n
				}
			}
			_ = mw.Close()
			_ = pw.Close()
		}()
		recBig := doMultipart(keyA, "", pr, formCT)
		_ = pr.Close()
		if recBig.Code != http.StatusRequestEntityTooLarge || !strings.Contains(recBig.Body.String(), "file_too_large") {
			t.Fatalf("expected 413 file_too_large for >128MiB stream, got %d %s", recBig.Code, recBig.Body.String())
		}
	}

	// Valid > 32 MiB WAV (34 MiB = 48kHz stereo 16-bit ~185.7s) succeeds end-to-end!
	wav34MiB := makePCM16WAV(48000, 2, 185000) // ~35.5 MiB > 32 MiB
	if len(wav34MiB) <= 32<<20 {
		t.Fatalf("expected >32MiB test WAV, got %d", len(wav34MiB))
	}
	b34, ct34 := buildMultipartBody(t, "bound-a", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "big_song.wav", wav34MiB)
	rec34 := doMultipart(keyA, "idem-big-wav", b34, ct34)
	if rec34.Code != http.StatusAccepted {
		t.Fatalf(">32MiB WAV upload failed: %d %s", rec34.Code, rec34.Body.String())
	}
	var created34 map[string]any
	_ = json.Unmarshal(rec34.Body.Bytes(), &created34)
	taskID34, _ := created34["id"].(string)
	if created34["object"] != "audio.music.transcription" || taskID34 == "" {
		t.Fatalf("unexpected 202 body: %s", rec34.Body.String())
	}

	// --- A5: Idempotency replay ignoring boundary, filename, and field order ---
	b34Replay, ct34Replay := buildMultipartBody(t, "different-boundary-xyz", []string{"file", "model"}, map[string]string{"model": "sheetsage2"}, "renamed_other.wav", wav34MiB)
	recReplay := doMultipart(keyA, "idem-big-wav", b34Replay, ct34Replay)
	if recReplay.Code != http.StatusAccepted {
		t.Fatalf("idempotency replay failed: %d %s", recReplay.Code, recReplay.Body.String())
	}
	var replayed34 map[string]any
	_ = json.Unmarshal(recReplay.Body.Bytes(), &replayed34)
	if replayed34["id"] != taskID34 {
		t.Fatalf("idempotency replay created duplicate task: got %v want %s", replayed34["id"], taskID34)
	}
	// Same Idempotency-Key with different audio bytes -> 409 idempotency_conflict!
	bConflict, ctConflict := buildMultipartBody(t, "bound-c", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "other.wav", validWav3s)
	recConflict := doMultipart(keyA, "idem-big-wav", bConflict, ctConflict)
	if recConflict.Code != http.StatusConflict || !strings.Contains(recConflict.Body.String(), "idempotency_conflict") {
		t.Fatalf("expected 409 idempotency_conflict, got %d %s", recConflict.Code, recConflict.Body.String())
	}

	// Drive the 34 MiB task to completion and inspect all 4 outputs + CORS + URL re-signing.
	done34 := driveServerTaskToTerminal(t, srv, taskID34)
	if done34.Status != domain.TaskCompleted {
		t.Fatalf("34 MiB task failed: %s %s", done34.ErrorCode, done34.ErrorMessage)
	}
	wMu.Lock()
	gotUpLen := lastUploadedLen
	wMu.Unlock()
	if gotUpLen != int64(len(wav34MiB)) {
		t.Fatalf("upstream received %d bytes, want %d", gotUpLen, len(wav34MiB))
	}

	// GET /v1/audio/music/transcriptions/{id} with allowed CORS origin.
	reqGet := httptest.NewRequest(http.MethodGet, "/v1/audio/music/transcriptions/"+taskID34, nil)
	reqGet.Header.Set("Authorization", "Bearer "+keyA)
	reqGet.Header.Set("Origin", "https://studio.example.test")
	recGet := httptest.NewRecorder()
	srv.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK || recGet.Header().Get("Access-Control-Allow-Origin") != "https://studio.example.test" {
		t.Fatalf("GET transcription = %d acao=%q body=%s", recGet.Code, recGet.Header().Get("Access-Control-Allow-Origin"), recGet.Body.String())
	}
	// White-label check: zero internal keys or worker secrets.
	if strings.Contains(recGet.Body.String(), workerBearer) || strings.Contains(recGet.Body.String(), "input_storage_key") {
		t.Fatalf("white-label leak in transcription GET: %s", recGet.Body.String())
	}
	var got34 map[string]any
	_ = json.Unmarshal(recGet.Body.Bytes(), &got34)
	meta34, _ := got34["metadata"].(map[string]any)
	if meta34["input_type"] != "upload" || meta34["partial"] != false || int64(meta34["duration_ms"].(float64)) != 12000 {
		t.Fatalf("unexpected metadata: %+v", meta34)
	}
	outs34, _ := got34["outputs"].([]any)
	if len(outs34) != 4 {
		t.Fatalf("expected 4 outputs, got %d: %s", len(outs34), recGet.Body.String())
	}
	// Fetch each signed output URL with CORS origin and verify content + Content-Type.
	for _, rawOut := range outs34 {
		o := rawOut.(map[string]any)
		u, err := url.Parse(o["url"].(string))
		if err != nil {
			t.Fatal(err)
		}
		mReq := httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
		mReq.Header.Set("Origin", "https://studio.example.test")
		mRec := httptest.NewRecorder()
		srv.ServeHTTP(mRec, mReq)
		if mRec.Code != http.StatusOK || mRec.Header().Get("Access-Control-Allow-Origin") != "https://studio.example.test" {
			t.Fatalf("media fetch %v failed: %d", o["type"], mRec.Code)
		}
		if o["type"] == "abc" && mRec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("abc media Content-Type = %q", mRec.Header().Get("Content-Type"))
		}
	}

	// DELETE on completed task returns 409 Conflict.
	reqDelDone := httptest.NewRequest(http.MethodDelete, "/v1/audio/music/transcriptions/"+taskID34, nil)
	reqDelDone.Header.Set("Authorization", "Bearer "+keyA)
	recDelDone := httptest.NewRecorder()
	srv.ServeHTTP(recDelDone, reqDelDone)
	if recDelDone.Code != http.StatusConflict {
		t.Fatalf("expected 409 DELETE completed, got %d", recDelDone.Code)
	}

	// Expire assets past 7-day retention -> media_expired: true, outputs: [], metadata preserved.
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE media_assets SET expires_at = ? WHERE task_id = ?`,
		time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano), taskID34); err != nil {
		t.Fatal(err)
	}
	recExp := httptest.NewRecorder()
	reqExp := httptest.NewRequest(http.MethodGet, "/v1/audio/music/transcriptions/"+taskID34, nil)
	reqExp.Header.Set("Authorization", "Bearer "+keyA)
	srv.ServeHTTP(recExp, reqExp)
	var expBody map[string]any
	_ = json.Unmarshal(recExp.Body.Bytes(), &expBody)
	if expBody["media_expired"] != true || len(expBody["outputs"].([]any)) != 0 || expBody["metadata"] == nil {
		t.Fatalf("expected media_expired with empty outputs and preserved metadata: %s", recExp.Body.String())
	}

	// --- A3 + A4: audio_asset_id dual input + cross-tenant 404 + partial=true billing ---
	stagedUserA, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
		UserID: userA.ID, Data: makeMinimalMP3WithID3(), ContentType: "audio/mpeg",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Cross-tenant user B referencing user A's asset -> 404 asset_not_found!
	doJSON := func(apiKey, idemKey, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/music/transcriptions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		if idemKey != "" {
			req.Header.Set("Idempotency-Key", idemKey)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	if recCross := doJSON(keyB, "", fmt.Sprintf(`{"model":"sheetsage2","audio_asset_id":%q}`, stagedUserA.Asset.ID)); recCross.Code != http.StatusNotFound || !strings.Contains(recCross.Body.String(), "asset_not_found") {
		t.Fatalf("expected 404 asset_not_found on cross-tenant asset, got %d %s", recCross.Code, recCross.Body.String())
	}
	// Non-audio asset -> 415 unsupported_audio_format.
	pngAsset, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
		UserID: userA.ID, Data: fakePNG, ContentType: "image/png",
	})
	if err != nil {
		t.Fatal(err)
	}
	if recPng := doJSON(keyA, "", fmt.Sprintf(`{"model":"sheetsage2","audio_asset_id":%q}`, pngAsset.Asset.ID)); recPng.Code != http.StatusUnsupportedMediaType || !strings.Contains(recPng.Body.String(), "unsupported_audio_format") {
		t.Fatalf("expected 415 unsupported_audio_format on PNG asset, got %d %s", recPng.Code, recPng.Body.String())
	}
	// Remote URL input rejected -> 400 invalid_request.
	if recURL := doJSON(keyA, "", `{"model":"sheetsage2","audio_url":"https://example.test/song.wav"}`); recURL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on audio_url, got %d", recURL.Code)
	}

	// Owner submits audio_asset_id with partial=true worker outcome -> billed once (10s = 100,000 micro).
	balBeforePartial, _ := st.GetUserByID(ctx, userA.ID)
	wMu.Lock()
	workerMode = "partial"
	wMu.Unlock()
	recAsset := doJSON(keyA, "idem-asset-1", fmt.Sprintf(`{"model":"sheetsage2","audio_asset_id":%q,"output_formats":["beats","abc"]}`, stagedUserA.Asset.ID))
	if recAsset.Code != http.StatusAccepted {
		t.Fatalf("asset submit failed: %d %s", recAsset.Code, recAsset.Body.String())
	}
	var assetTaskResp map[string]any
	_ = json.Unmarshal(recAsset.Body.Bytes(), &assetTaskResp)
	assetTaskID := assetTaskResp["id"].(string)
	donePartial := driveServerTaskToTerminal(t, srv, assetTaskID)
	if donePartial.Status != domain.TaskCompleted {
		t.Fatalf("partial asset task failed: %s", donePartial.ErrorCode)
	}
	recPartialGet := httptest.NewRecorder()
	reqPartialGet := httptest.NewRequest(http.MethodGet, "/v1/audio/music/transcriptions/"+assetTaskID, nil)
	reqPartialGet.Header.Set("Authorization", "Bearer "+keyA)
	srv.ServeHTTP(recPartialGet, reqPartialGet)
	var partialBody map[string]any
	_ = json.Unmarshal(recPartialGet.Body.Bytes(), &partialBody)
	pMeta := partialBody["metadata"].(map[string]any)
	if pMeta["input_type"] != "asset" || pMeta["audio_asset_id"] != stagedUserA.Asset.ID || pMeta["partial"] != true {
		t.Fatalf("unexpected partial metadata: %+v", pMeta)
	}
	balAfterPartial, _ := st.GetUserByID(ctx, userA.ID)
	if balBeforePartial.BalanceMicro-balAfterPartial.BalanceMicro != 100_000 {
		t.Fatalf("partial=true billed %d micro, want 100000", balBeforePartial.BalanceMicro-balAfterPartial.BalanceMicro)
	}

	// --- A6: DELETE active cancellation + idempotent second DELETE ---
	wMu.Lock()
	workerMode = "queued"
	wMu.Unlock()
	bCancel, ctCancel := buildMultipartBody(t, "", []string{"model", "file"}, map[string]string{"model": "sheetsage2"}, "cancel.mp3", makeMinimalMP3WithID3())
	recToCancel := doMultipart(keyA, "", bCancel, ctCancel)
	if recToCancel.Code != http.StatusAccepted {
		t.Fatalf("cancel candidate submit failed: %d %s", recToCancel.Code, recToCancel.Body.String())
	}
	var cancelCreated map[string]any
	_ = json.Unmarshal(recToCancel.Body.Bytes(), &cancelCreated)
	cancelID := cancelCreated["id"].(string)

	for i := range 2 {
		reqDel := httptest.NewRequest(http.MethodDelete, "/v1/audio/music/transcriptions/"+cancelID, nil)
		reqDel.Header.Set("Authorization", "Bearer "+keyA)
		recDel := httptest.NewRecorder()
		srv.ServeHTTP(recDel, reqDel)
		if recDel.Code != http.StatusOK || !strings.Contains(recDel.Body.String(), `"audio.music.transcription.deleted"`) || !strings.Contains(recDel.Body.String(), `"deleted":true`) {
			t.Fatalf("DELETE attempt %d failed: %d %s", i+1, recDel.Code, recDel.Body.String())
		}
	}

	// --- A7: CORS preflight allow vs deny ---
	reqPreflightOK := httptest.NewRequest(http.MethodOptions, "/v1/audio/music/transcriptions", nil)
	reqPreflightOK.Header.Set("Origin", "https://studio.example.test")
	recPreflightOK := httptest.NewRecorder()
	srv.ServeHTTP(recPreflightOK, reqPreflightOK)
	if recPreflightOK.Code != http.StatusNoContent || !strings.Contains(recPreflightOK.Header().Get("Access-Control-Allow-Headers"), "Idempotency-Key") {
		t.Fatalf("CORS preflight OK failed: %d headers=%+v", recPreflightOK.Code, recPreflightOK.Header())
	}
	reqPreflightBad := httptest.NewRequest(http.MethodOptions, "/v1/audio/music/transcriptions", nil)
	reqPreflightBad.Header.Set("Origin", "https://evil.example.test")
	recPreflightBad := httptest.NewRecorder()
	srv.ServeHTTP(recPreflightBad, reqPreflightBad)
	if recPreflightBad.Code != http.StatusForbidden {
		t.Fatalf("CORS preflight bad origin = %d, want 403", recPreflightBad.Code)
	}

	// Verify /v1/tasks/{id} backward compatibility preserves logical type for transcription outputs.
	reqCompat := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+assetTaskID, nil)
	reqCompat.Header.Set("Authorization", "Bearer "+keyA)
	recCompat := httptest.NewRecorder()
	srv.ServeHTTP(recCompat, reqCompat)
	if recCompat.Code != http.StatusOK || !strings.Contains(recCompat.Body.String(), `"type":"analysis"`) {
		t.Fatalf("/v1/tasks/{id} compat failed: %d %s", recCompat.Code, recCompat.Body.String())
	}

	// Verify 503 media_storage_unavailable when S3 is disabled.
	noS3Srv, _ := openM1TestServer(t)
	noS3User, err := noS3Srv.AuthService().CreateUser(ctx, "nos3@example.test", rand.Text()+"A1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, noS3Key, err := noS3Srv.AuthService().CreateAPIKey(ctx, noS3User.ID, "nos3", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	reqNoS3 := httptest.NewRequest(http.MethodPost, "/v1/audio/music/transcriptions", strings.NewReader(`{"model":"sheetsage2","audio_asset_id":"med_x"}`))
	reqNoS3.Header.Set("Authorization", "Bearer "+noS3Key)
	reqNoS3.Header.Set("Content-Type", "application/json")
	recNoS3 := httptest.NewRecorder()
	noS3Srv.ServeHTTP(recNoS3, reqNoS3)
	if recNoS3.Code != http.StatusServiceUnavailable || !strings.Contains(recNoS3.Body.String(), "media_storage_unavailable") {
		t.Fatalf("expected 503 media_storage_unavailable without S3, got %d %s", recNoS3.Code, recNoS3.Body.String())
	}
	_ = multimodal.MusicTranscriptionEndpoint
}
