package dubbing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestEqualLengthTranslatorHomophoneFixAndBudgetRetry(t *testing.T) {
	var calls atomic.Int32
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			// Pass 1: repairs ASR homophone ("布走" -> "不走"), line 0 fits 2.0s (5 words), line 1 deliberately overflows 1.5s!
			resp := map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": "```json\n" +
							`{"segments":[` +
							`{"idx":0,"fixed_source_text":"别走！","target_text":"Wait, stop!","emotion_hint":"urgent shout"},` +
							`{"idx":1,"fixed_source_text":"我不走！","target_text":"I am absolutely never going to walk away from this room right now!","emotion_hint":"defiant angry"}` +
							`]}` + "\n```",
					},
				}},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		// Pass 2: tightening retry should ONLY receive overflowing idx=1.
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if !strings.Contains(body.Messages[1].Content, `"idx":1`) || strings.Contains(body.Messages[1].Content, `"idx":0`) {
			t.Errorf("tightening pass must only send overflowing segment idx=1, got: %s", body.Messages[1].Content)
		}
		resp := map[string]any{
			"choices": []map[string]any{{
				"message": map[string]any{
					"content": `{"segments":[{"idx":1,"target_text":"I'm staying!","emotion_hint":"fierce defiant"}]}`,
				},
			}},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer llmSrv.Close()

	tr := NewEqualLengthTranslator(llmSrv.URL, "sk-test", "gpt-5-mini", llmSrv.Client())
	res, err := tr.Translate(context.Background(), TranslateRequest{
		SourceLanguage: "zh",
		TargetLanguage: "en",
		Segments: []SourceSegment{
			{Idx: 0, SpeakerID: "SPK_00", StartS: 0.5, EndS: 2.5, SlotMS: 2000, Text: "别走！"},
			{Idx: 1, SpeakerID: "SPK_01", StartS: 3.0, EndS: 4.5, SlotMS: 1500, Text: "我布走！"},
		},
	})
	if err != nil {
		t.Fatalf("Translate failed: %v", err)
	}
	if !res.RetriedForBudget || calls.Load() != 2 {
		t.Fatalf("expected budget retry (2 calls), got retried=%v calls=%d", res.RetriedForBudget, calls.Load())
	}
	if res.Segments[1].FixedSourceText != "我不走！" {
		t.Fatalf("expected ASR homophone fix, got %q", res.Segments[1].FixedSourceText)
	}
	if res.Segments[1].TargetText != "I'm staying!" || !res.Segments[1].WithinBudget {
		t.Fatalf("expected tightened line within budget, got %+v", res.Segments[1])
	}
}

func TestOrchestratorEndToEndIndexTTS25Drama(t *testing.T) {
	const bearer = "wk-phase2-secret"
	var mu sync.Mutex
	var uploadedBytes []byte
	var assetFetches = map[string]int{}
	var mixSegmentsReceived []MixSegmentInput
	var ttsRequests []SpeechSynthRequest

	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/inputs":
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			uploadedBytes = raw
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"uri": "volume://video-dub-inputs/uploads/in_drama01.mp4"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos/dubbing":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["action"] == "prep" {
				if req["source_video_uri"] != "volume://video-dub-inputs/uploads/in_drama01.mp4" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusAccepted)
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "dubp_drama01", "status": "queued"})
				return
			}
			// action == "mix"
			rawSegs, _ := json.Marshal(req["dubbed_segments"])
			var segs []MixSegmentInput
			_ = json.Unmarshal(rawSegs, &segs)
			mu.Lock()
			mixSegmentsReceived = segs
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "dubm_drama01", "status": "queued"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubp_drama01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "dubp_drama01", "status": "completed", "action": "prep",
				"prep": map[string]any{
					"prep_job_id":       "dubp_drama01",
					"duration_s":        12.0,
					"duration_ms":       12000,
					"detected_language": "zh",
					"separator":         "bs_roformer",
					"speakers": []map[string]any{
						{"speaker_id": "SPK_00", "ref_asset": "spk_ref_SPK_00.wav", "sample_duration_s": 4.0, "sample_text": "站住"},
						{"speaker_id": "SPK_01", "ref_asset": "spk_ref_SPK_01.wav", "sample_duration_s": 3.5, "sample_text": "凭什么"},
					},
					"segments": []map[string]any{
						{"idx": 0, "speaker_id": "SPK_00", "start_s": 0.5, "end_s": 3.0, "slot_ms": 2500, "text": "站住别动！", "seg_asset": "seg_000.wav"},
						{"idx": 1, "speaker_id": "SPK_01", "start_s": 3.5, "end_s": 6.5, "slot_ms": 3000, "text": "你凭什么管我？", "seg_asset": "seg_001.wav"},
						{"idx": 2, "speaker_id": "SPK_00", "start_s": 7.0, "end_s": 10.2, "slot_ms": 3200, "text": "因为我是你哥！", "seg_asset": "seg_002.wav"},
					},
				},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/videos/dubbing/dubp_drama01/assets/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/videos/dubbing/dubp_drama01/assets/")
			mu.Lock()
			assetFetches[name]++
			mu.Unlock()
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write([]byte("RIFF\x24\x00\x00\x00WAVEfmt-" + name))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubm_drama01":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "dubm_drama01", "status": "completed", "action": "mix",
				"duration_ms":   12000,
				"video_url":     "/v1/videos/dubbing/dubm_drama01/content",
				"subtitles_url": "/v1/videos/dubbing/dubm_drama01/subtitles",
				"mix": map[string]any{
					"max_abs_drift_ms": 110,
					"all_fit_slot":     true,
					"slots": []map[string]any{
						{"idx": 0, "drift_ms": -40, "fits_slot": true},
						{"idx": 1, "drift_ms": 80, "fits_slot": true},
						{"idx": 2, "drift_ms": -110, "fits_slot": true},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubm_drama01/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("ftypisom-dubbed-mp4"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/dubbing/dubm_drama01/subtitles":
			_, _ = w.Write([]byte("1\n00:00:00,500 --> 00:00:03,000\nFreeze right there!\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaSrv.Close()

	var idxSeq atomic.Int32
	idxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/speech":
			var req SpeechSynthRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			ttsRequests = append(ttsRequests, req)
			mu.Unlock()
			id := "idx_" + string(rune('a'+idxSeq.Add(1)))
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "queued"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/content"):
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write([]byte("RIFF\x24\x00\x00\x00WAVEfmt-dubbed"))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/audio/speech/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":      "completed",
				"duration_ms": 2500,
				"metadata": map[string]any{
					"duration_ms":          2500,
					"duration_factor_used": 0.92,
					"slot_locked":          true,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idxSrv.Close()

	fakeTranslator := ScriptTranslatorFunc(func(_ context.Context, req TranslateRequest) (TranslateResult, error) {
		out := make([]TranslatedSegment, len(req.Segments))
		lines := []string{"Freeze right there!", "Who do you think you are?", "Because I am your brother!"}
		for i, seg := range req.Segments {
			out[i] = TranslatedSegment{
				Idx: seg.Idx, SpeakerID: seg.SpeakerID, StartS: seg.StartS, EndS: seg.EndS, SlotMS: seg.SlotMS,
				SourceText: seg.Text, FixedSourceText: seg.Text, TargetText: lines[i],
				EmotionHint: "intense drama", WithinBudget: true,
			}
		}
		return TranslateResult{Model: "fake-llm", Segments: out}, nil
	})

	mc := NewHTTPMediaClient(mediaSrv.URL, bearer, mediaSrv.Client())
	mc.PollInterval = 5 * time.Millisecond
	sc := NewHTTPSpeechClient(idxSrv.URL, bearer, idxSrv.Client())
	sc.PollInterval = 5 * time.Millisecond

	orch := &Orchestrator{
		Media:             mc,
		Translator:        fakeTranslator,
		IndexTTS:          sc,
		MaxTTSConcurrency: 2,
	}

	res, err := orch.Execute(context.Background(), ExecuteRequest{
		Prepare: PrepareRequest{
			SourceVideoBytes: []byte("fake-mp4-source"),
			SourceFilename:   "ep01.mp4",
			SourceLanguage:   "zh",
			TargetLanguage:   "en",
			MaxSpeakers:      4,
		},
		Render: RenderOptions{
			TTSEngine:      TTSEngineAuto,
			EmitSRT:        true,
			FetchArtifacts: true,
		},
	})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if string(uploadedBytes) != "fake-mp4-source" {
		t.Fatalf("expected source video upload via /v1/inputs")
	}
	if res.TTSEngine != TTSEngineIndexTTS25 || res.TotalTTSCalls != 3 || res.SlotLockedCount != 3 || !res.AllFitSlot {
		t.Fatalf("unexpected dub result: %+v", res)
	}
	if string(res.VideoBytes) != "ftypisom-dubbed-mp4" || !strings.Contains(res.SubtitlesSRT, "Freeze right there!") {
		t.Fatalf("expected fetched MP4 and SRT artifacts")
	}
	// SPK_00 appears twice (lines 0 & 2) but its speaker reference WAV must be fetched ONLY ONCE!
	if assetFetches["spk_ref_SPK_00.wav"] != 1 || assetFetches["spk_ref_SPK_01.wav"] != 1 {
		t.Fatalf("speaker ref caching broken: %+v", assetFetches)
	}
	// Every segment's vocal audio must be passed as direct emo_audio + exact slot target_duration_ms!
	if len(ttsRequests) != 3 {
		t.Fatalf("expected 3 IndexTTS requests, got %d", len(ttsRequests))
	}
	for _, tr := range ttsRequests {
		if tr.TargetDurationMS == nil || *tr.TargetDurationMS < 2500 {
			t.Fatalf("missing target_duration_ms on IndexTTS call: %+v", tr)
		}
		if !strings.HasPrefix(tr.ReferenceAudio, "data:audio/wav;base64,") || !strings.HasPrefix(tr.EmoAudio, "data:audio/wav;base64,") {
			t.Fatalf("expected both speaker reference_audio and direct emo_audio data URIs")
		}
	}
	// Verify mix received segments in exact script order with valid base64 WAV payloads.
	if len(mixSegmentsReceived) != 3 || mixSegmentsReceived[0].Idx != 0 || mixSegmentsReceived[2].Idx != 2 {
		t.Fatalf("unexpected mix segment order: %+v", mixSegmentsReceived)
	}
	dec, err := base64.StdEncoding.DecodeString(mixSegmentsReceived[0].AudioB64)
	if err != nil || !strings.HasPrefix(string(dec), "RIFF") {
		t.Fatalf("invalid dubbed segment audio sent to mixer")
	}
}

func TestOrchestratorHumanInTheLoopEditAndVoxCPM2(t *testing.T) {
	var seenVox SpeechSynthRequest
	var seenMix MixRequest

	media := &stubMediaClient{
		prepRes: PrepResult{
			PrepJobID: "dubp_hitl", DurationMS: 6000, DetectedLanguage: "zh", Separator: "bs_roformer",
			Speakers: []SpeakerProfile{{SpeakerID: "SPK_00", RefAsset: "spk_ref_SPK_00.wav"}},
			Segments: []SourceSegment{{Idx: 0, SpeakerID: "SPK_00", StartS: 0.5, EndS: 4.0, SlotMS: 3500, Text: "原台词", SegAsset: "seg_000.wav"}},
		},
		onMix: func(req MixRequest) { seenMix = req },
	}
	vox := SpeechClientFunc(func(_ context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
		seenVox = req
		return SpeechSynthResult{JobID: "vox_1", AudioBytes: []byte("RIFF\x24\x00\x00\x00WAVEfmt-vox"), DurationMS: 3400}, nil
	})
	orch := &Orchestrator{
		Media: media,
		Translator: ScriptTranslatorFunc(func(_ context.Context, req TranslateRequest) (TranslateResult, error) {
			return TranslateResult{Segments: []TranslatedSegment{{
				Idx: 0, SpeakerID: "SPK_00", StartS: 0.5, EndS: 4.0, SlotMS: 3500,
				SourceText: "原台词", FixedSourceText: "原台词", TargetText: "Initial draft.", EmotionHint: "calm",
			}}}, nil
		}),
		VoxCPM: vox,
	}

	script, err := orch.PrepareScript(context.Background(), PrepareRequest{
		SourceVideoURI: "volume://video-dub-inputs/uploads/clip.mp4",
		TargetLanguage: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Human reviewer edits the line & acting direction before Stage 3!
	script.Lines[0].TargetText = "Human-edited punchy line!"
	script.Lines[0].EmotionHint = "warm charismatic narrator"

	res, err := orch.RenderFromScript(context.Background(), script, RenderOptions{
		TTSEngine: TTSEngineVoxCPM2,
		EmitSRT:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TTSEngine != TTSEngineVoxCPM2 {
		t.Fatalf("expected voxcpm2 engine, got %s", res.TTSEngine)
	}
	if seenVox.Input != "Human-edited punchy line!" || seenVox.Instructions != "warm charismatic narrator" || seenVox.EmoAudio != "" {
		t.Fatalf("unexpected VoxCPM2 request: %+v", seenVox)
	}
	if len(seenMix.DubbedSegments) != 1 || seenMix.DubbedSegments[0].Text != "Human-edited punchy line!" {
		t.Fatalf("mix did not receive edited subtitle text: %+v", seenMix)
	}
}

func TestOrchestratorStage5LipSyncAndDigitalHuman(t *testing.T) {
	var seenLS []LipSyncRequest
	media := &stubMediaClient{
		prepRes: PrepResult{
			PrepJobID: "dubp_ls", DurationMS: 8000, DetectedLanguage: "zh", Separator: "bs_roformer",
			Speakers: []SpeakerProfile{{SpeakerID: "SPK_00", RefAsset: "spk_ref_SPK_00.wav"}},
			Segments: []SourceSegment{{Idx: 0, SpeakerID: "SPK_00", StartS: 0.5, EndS: 4.0, SlotMS: 3500, Text: "欢迎回来", SegAsset: "seg_000.wav"}},
		},
		onLipSync: func(req LipSyncRequest) { seenLS = append(seenLS, req) },
	}
	vox := SpeechClientFunc(func(_ context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
		return SpeechSynthResult{JobID: "vox_dh", AudioBytes: []byte("RIFF\x24\x00\x00\x00WAVEfmt-dh"), DurationMS: 3200}, nil
	})
	idx := SpeechClientFunc(func(_ context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
		return SpeechSynthResult{JobID: "idx_ls", AudioBytes: []byte("RIFF\x24\x00\x00\x00WAVEfmt-ls"), DurationMS: 3500, SlotLocked: true}, nil
	})
	orch := &Orchestrator{
		Media:    media,
		IndexTTS: idx,
		VoxCPM:   vox,
	}

	// 1. Video dubbing with Stage 5 LipSyncMode="fast" chains Mix -> LipSync and fetches LipSync MP4.
	dubRes, err := orch.Execute(context.Background(), ExecuteRequest{
		Prepare: PrepareRequest{SourceVideoURI: "volume://video-dub-inputs/uploads/ep.mp4", TargetLanguage: "en"},
		Render:  RenderOptions{LipSyncMode: LipSyncFast, MaxYawDeg: 35, EmitSRT: true, FetchArtifacts: true},
	})
	if err != nil {
		t.Fatalf("Execute with LipSync failed: %v", err)
	}
	if dubRes.LipSyncJobID != "dubl_stub" || dubRes.LipSyncMode != LipSyncFast || dubRes.GPUFramesSavedPct != 62.5 {
		t.Fatalf("unexpected Stage 5 lip-sync result: %+v", dubRes)
	}
	if len(seenLS) != 1 || seenLS[0].MixJobID != "dubm_stub" || seenLS[0].MaxYawDeg != 35 {
		t.Fatalf("Stage 5 LipSync request mismatch: %+v", seenLS)
	}

	// 2. Standalone Digital Human talking-head: Base loop video -> VoxCPM2 -> LipSync(fast, force_all_frames=true).
	dhRes, err := orch.RenderDigitalHuman(context.Background(), DigitalHumanRequest{
		BaseVideoBytes: []byte("ftyp-loop-plate"),
		Text:           "大家好，今天我们来实测开源配音流水线。",
		Language:       "zh",
		Instructions:   "自然亲切的口播男声",
		FetchArtifacts: true,
	})
	if err != nil {
		t.Fatalf("RenderDigitalHuman failed: %v", err)
	}
	if dhRes.TTSEngine != TTSEngineVoxCPM2 || dhRes.LipSyncMode != LipSyncFast || dhRes.LipSyncJobID != "dubl_stub" || len(dhRes.VideoBytes) == 0 {
		t.Fatalf("unexpected DigitalHumanResult: %+v", dhRes)
	}
	if len(seenLS) != 2 || seenLS[1].SourceVideoURI != "volume://video-dub-inputs/uploads/stub.mp4" || !seenLS[1].ForceAllFrames || !strings.HasPrefix(seenLS[1].AudioB64, "data:audio/wav;base64,") {
		t.Fatalf("DigitalHuman LipSync request mismatch: %+v", seenLS[1])
	}
}

func TestBuildH3CharacterSwapAndDigitalHumanPresets(t *testing.T) {
	if _, err := BuildH3CharacterSwapPayload(H3CharacterSwapSpec{CharacterImageURL: "https://a.test/p.png"}); err == nil {
		t.Fatal("expected error when ReferenceVideoURL missing")
	}
	swap, err := BuildH3CharacterSwapPayload(H3CharacterSwapSpec{
		CharacterImageURL: "https://a.test/actor.png",
		ReferenceVideoURL: "https://a.test/douyin_ref.mp4",
		StyleNote:         "Keep crisp neon studio rim light.",
		Seconds:           6,
	})
	if err != nil {
		t.Fatal(err)
	}
	if swap["model"] != "minimax-h3-highspeed" || swap["preset"] != "character_swap" || swap["generate_audio"] != false {
		t.Fatalf("unexpected character_swap payload: %+v", swap)
	}

	if _, err := BuildH3DigitalHumanBasePayload(H3DigitalHumanBaseSpec{}); err == nil {
		t.Fatal("expected error when PortraitImageURL missing")
	}
	dh, err := BuildH3DigitalHumanBasePayload(H3DigitalHumanBaseSpec{
		PortraitImageURL: "https://a.test/host.png",
	})
	if err != nil {
		t.Fatal(err)
	}
	if dh["model"] != "minimax-h3-lite" || dh["preset"] != "digital_human_base" || dh["seconds"] != 8 || dh["generate_audio"] != false {
		t.Fatalf("unexpected digital_human_base payload: %+v", dh)
	}
}

// Test helpers

type ScriptTranslatorFunc func(context.Context, TranslateRequest) (TranslateResult, error)

func (f ScriptTranslatorFunc) Translate(ctx context.Context, req TranslateRequest) (TranslateResult, error) {
	return f(ctx, req)
}

type SpeechClientFunc func(context.Context, SpeechSynthRequest) (SpeechSynthResult, error)

func (f SpeechClientFunc) Synthesize(ctx context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
	return f(ctx, req)
}

type stubMediaClient struct {
	prepRes   PrepResult
	onMix     func(MixRequest)
	onLipSync func(LipSyncRequest)
}

func (s *stubMediaClient) UploadInput(_ context.Context, _, _ string, _ []byte) (string, error) {
	return "volume://video-dub-inputs/uploads/stub.mp4", nil
}
func (s *stubMediaClient) Prep(_ context.Context, _ PrepRequest) (PrepResult, error) {
	return s.prepRes, nil
}
func (s *stubMediaClient) FetchAsset(_ context.Context, _, name string) ([]byte, error) {
	return []byte("RIFF\x24\x00\x00\x00WAVEfmt-" + name), nil
}
func (s *stubMediaClient) Mix(_ context.Context, req MixRequest) (MixResult, error) {
	if s.onMix != nil {
		s.onMix(req)
	}
	return MixResult{MixJobID: "dubm_stub", DurationMS: 6000, AllFitSlot: true}, nil
}
func (s *stubMediaClient) LipSync(_ context.Context, req LipSyncRequest) (LipSyncResult, error) {
	if s.onLipSync != nil {
		s.onLipSync(req)
	}
	return LipSyncResult{
		LipSyncJobID:      "dubl_stub",
		LipSyncMode:       req.LipSyncMode,
		EngineUsed:        "musetalk_1_5_mit",
		DurationMS:        6000,
		GatedInCount:      2,
		PassthroughCount:  3,
		GPUFramesSavedPct: 62.5,
		ContentPath:       "/v1/videos/dubbing/dubl_stub/content",
	}, nil
}
func (s *stubMediaClient) FetchOutputVideo(_ context.Context, _ string) ([]byte, error) {
	return []byte("mp4"), nil
}
func (s *stubMediaClient) FetchSubtitles(_ context.Context, _ string) (string, error) {
	return "1\n00:00:00,500 --> 00:00:04,000\nok\n", nil
}
