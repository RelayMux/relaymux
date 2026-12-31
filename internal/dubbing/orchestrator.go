package dubbing

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// TTSEngine selects which managed TTS worker synthesizes dubbed dialogue lines.
type TTSEngine string

const (
	TTSEngineAuto       TTSEngine = "auto"
	TTSEngineIndexTTS25 TTSEngine = "indextts25"
	TTSEngineVoxCPM2    TTSEngine = "voxcpm2"
)

// LipSyncMode selects KB-007 3-tier lip-sync routing ("off" default | "fast" MuseTalk 1.5 | "hq" LatentSync 1.6).
type LipSyncMode string

const (
	LipSyncOff  LipSyncMode = "off"
	LipSyncFast LipSyncMode = "fast"
	LipSyncHQ   LipSyncMode = "hq"
)

// SpeakerProfile describes one clustered speaker discovered during video prep.
type SpeakerProfile struct {
	SpeakerID       string  `json:"speaker_id"`
	RefAsset        string  `json:"ref_asset"`
	RefAudioURL     string  `json:"ref_audio_url,omitempty"`
	SampleDurationS float64 `json:"sample_duration_s"`
	SampleText      string  `json:"sample_text"`
}

// PrepRequest submits Stage 1 (stem separation + Whisper ASR + Cam++ speaker clustering).
type PrepRequest struct {
	SourceVideoURI string `json:"source_video_uri,omitempty"`
	SourceVideoB64 string `json:"source_video_b64,omitempty"`
	SourceLanguage string `json:"source_language,omitempty"`
	MaxSpeakers    int    `json:"max_speakers,omitempty"`
}

// PrepResult captures the structured output of Stage 1.
type PrepResult struct {
	PrepJobID        string           `json:"prep_job_id"`
	DurationS        float64          `json:"duration_s"`
	DurationMS       int              `json:"duration_ms"`
	DetectedLanguage string           `json:"detected_language"`
	Separator        string           `json:"separator"`
	Speakers         []SpeakerProfile `json:"speakers"`
	Segments         []SourceSegment  `json:"segments"`
	BGMURI           string           `json:"bgm_uri,omitempty"`
	SourceVideoURI   string           `json:"source_video_uri,omitempty"`
}

// MixSegmentInput is a single dubbed utterance sent to the pure-CPU sidechain mixer.
type MixSegmentInput struct {
	Idx      int     `json:"idx"`
	StartS   float64 `json:"start_s"`
	EndS     float64 `json:"end_s"`
	Text     string  `json:"text"`
	AudioB64 string  `json:"audio_b64"`
}

// MixRequest submits Stage 4 (sidechain-ducked BGM mixing + lossless MP4 remux + SRT).
type MixRequest struct {
	PrepJobID      string            `json:"prep_job_id"`
	DubbedSegments []MixSegmentInput `json:"dubbed_segments"`
	DuckingDB      float64           `json:"ducking_db,omitempty"`
	TargetLUFS     float64           `json:"target_lufs,omitempty"`
	MaxAtempo      float64           `json:"max_atempo,omitempty"`
	EmitSRT        bool              `json:"emit_srt"`
}

// MixSlotReport reports timing drift and bounded atempo adjustment per dubbed utterance.
type MixSlotReport struct {
	Idx           int     `json:"idx"`
	SlotStartS    float64 `json:"slot_start_s"`
	SlotEndS      float64 `json:"slot_end_s"`
	TargetDurS    float64 `json:"target_dur_s"`
	DubDurS       float64 `json:"dub_dur_s"`
	DriftMS       int     `json:"drift_ms"`
	AtempoApplied float64 `json:"atempo_applied"`
	FitsSlot      bool    `json:"fits_slot"`
}

// MixResult captures the output of Stage 4.
type MixResult struct {
	MixJobID       string          `json:"mix_job_id"`
	DurationMS     int             `json:"duration_ms"`
	MaxAbsDriftMS  int             `json:"max_abs_drift_ms"`
	AllFitSlot     bool            `json:"all_fit_slot"`
	Slots          []MixSlotReport `json:"slots"`
	ContentPath    string          `json:"content_path"`
	SubtitlesPath  string          `json:"subtitles_path,omitempty"`
}

// LipSyncRequest submits optional Stage 5 (KB-007 4-Condition MediaPipe Gate + MuseTalk 1.5 / LatentSync 1.6)
// or standalone Digital Human talking-head rendering.
type LipSyncRequest struct {
	LipSyncMode        LipSyncMode `json:"lip_sync_mode"`
	MixJobID           string      `json:"mix_job_id,omitempty"`
	SourceVideoURI     string      `json:"source_video_uri,omitempty"`
	SourceVideoB64     string      `json:"source_video_b64,omitempty"`
	AudioURI           string      `json:"audio_uri,omitempty"`
	AudioB64           string      `json:"audio_b64,omitempty"`
	MaxYawDeg          float64     `json:"max_yaw_deg,omitempty"`
	MinFacePX          int         `json:"min_face_px,omitempty"`
	MinASDScore        float64     `json:"min_asd_score,omitempty"`
	MinMouthVisibility float64     `json:"min_mouth_visibility,omitempty"`
	ForceAllFrames     bool        `json:"force_all_frames,omitempty"`
}

// LipSyncResult summarizes the completed Stage 5 lip-sync render and shot-gating savings.
type LipSyncResult struct {
	LipSyncJobID      string         `json:"lipsync_job_id"`
	LipSyncMode       LipSyncMode    `json:"lip_sync_mode"`
	EngineUsed        string         `json:"engine_used,omitempty"`
	DurationMS        int            `json:"duration_ms"`
	GatedInCount      int            `json:"gated_in_count"`
	PassthroughCount  int            `json:"passthrough_count"`
	GPUFramesSavedPct float64        `json:"gpu_frames_saved_pct"`
	SkippedReasons    map[string]int `json:"skipped_reasons,omitempty"`
	ContentPath       string         `json:"content_path"`
}

// SpeechSynthRequest drives either IndexTTS-2.5 or VoxCPM2 via /v1/audio/speech.
type SpeechSynthRequest struct {
	Model              string    `json:"model"`
	Input              string    `json:"input"`
	Language           string    `json:"language,omitempty"`
	Instructions       string    `json:"instructions,omitempty"`
	ReferenceAudio     string    `json:"reference_audio,omitempty"`
	EmoAudio           string    `json:"emo_audio,omitempty"`
	EmoAlpha           *float64  `json:"emo_alpha,omitempty"`
	EmoVector          []float64 `json:"emo_vector,omitempty"`
	DurationFactor     *float64  `json:"duration_factor,omitempty"`
	TargetDurationMS   *int      `json:"target_duration_ms,omitempty"`
	ResponseFormat     string    `json:"response_format"`
	NormalizeLoudness  *bool     `json:"normalize_loudness,omitempty"`
	Seed               *int      `json:"seed,omitempty"`
}

// SpeechSynthResult returns decoded WAV/audio bytes plus duration-lock telemetry.
type SpeechSynthResult struct {
	JobID              string  `json:"job_id"`
	AudioBytes         []byte  `json:"-"`
	DurationMS         int     `json:"duration_ms"`
	DurationFactorUsed float64 `json:"duration_factor_used,omitempty"`
	SlotLocked         bool    `json:"slot_locked,omitempty"`
}

// MediaClient abstracts the video-dub-media Modal worker (Stage 1 Prep + Stage 4 CPU Mix + Stage 5 LipSync).
type MediaClient interface {
	UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error)
	Prep(ctx context.Context, req PrepRequest) (PrepResult, error)
	FetchAsset(ctx context.Context, prepJobID, assetName string) ([]byte, error)
	Mix(ctx context.Context, req MixRequest) (MixResult, error)
	LipSync(ctx context.Context, req LipSyncRequest) (LipSyncResult, error)
	FetchOutputVideo(ctx context.Context, jobID string) ([]byte, error)
	FetchSubtitles(ctx context.Context, mixJobID string) (string, error)
}

// SpeechClient abstracts a managed TTS Modal worker (tts-indextts25 or tts-voxcpm2).
type SpeechClient interface {
	Synthesize(ctx context.Context, req SpeechSynthRequest) (SpeechSynthResult, error)
}

// DubLine is a single editable line inside DubScript for human-in-the-loop review before Stage 3 TTS.
type DubLine struct {
	Idx              int       `json:"idx"`
	SpeakerID        string    `json:"speaker_id"`
	StartS           float64   `json:"start_s"`
	EndS             float64   `json:"end_s"`
	SlotMS           int       `json:"slot_ms"`
	SourceText       string    `json:"source_text"`
	FixedSourceText  string    `json:"fixed_source_text"`
	TargetText       string    `json:"target_text"`
	EmotionHint      string    `json:"emotion_hint,omitempty"`
	SegAsset         string    `json:"seg_asset,omitempty"`
	TargetBudget     int       `json:"target_budget"`
	BudgetUnit       string    `json:"budget_unit"`
	EstimatedUnits   int       `json:"estimated_units"`
	WithinBudget     bool      `json:"within_budget"`
	EmoAlpha         *float64  `json:"emo_alpha,omitempty"`
	DurationFactor   *float64  `json:"duration_factor,omitempty"`
	OverrideEngine   TTSEngine `json:"override_engine,omitempty"`
	Skip             bool      `json:"skip,omitempty"`
}

// DubScript is the editable intermediate handoff between PrepareScript and RenderFromScript.
type DubScript struct {
	PrepJobID        string           `json:"prep_job_id"`
	SourceLanguage   string           `json:"source_language"`
	TargetLanguage   string           `json:"target_language"`
	DurationMS       int              `json:"duration_ms"`
	Separator        string           `json:"separator"`
	RetriedForBudget bool             `json:"retried_for_budget"`
	Speakers         []SpeakerProfile `json:"speakers"`
	Lines            []DubLine        `json:"lines"`
}

// PrepareRequest configures Stage 1 (Prep) + Stage 2 (LLM Equal-Length Translation).
type PrepareRequest struct {
	SourceVideoBytes []byte            `json:"-"`
	SourceFilename   string            `json:"source_filename,omitempty"`
	SourceContentType string           `json:"source_content_type,omitempty"`
	SourceVideoURI   string            `json:"source_video_uri,omitempty"`
	SourceLanguage   string            `json:"source_language,omitempty"`
	TargetLanguage   string            `json:"target_language"`
	MaxSpeakers      int               `json:"max_speakers,omitempty"`
	StyleHint        string            `json:"style_hint,omitempty"`
	Glossary         map[string]string `json:"glossary,omitempty"`
}

// RenderOptions configures Stage 3 (TTS) + Stage 4 (pure-CPU Sidechain Mix) + optional Stage 5 (LipSync).
type RenderOptions struct {
	TTSEngine          TTSEngine   `json:"tts_engine,omitempty"`
	UseSourceEmoAudio  *bool       `json:"use_source_emo_audio,omitempty"`
	DefaultEmoAlpha    float64     `json:"default_emo_alpha,omitempty"`
	DuckingDB          float64     `json:"ducking_db,omitempty"`
	TargetLUFS         float64     `json:"target_lufs,omitempty"`
	MaxAtempo          float64     `json:"max_atempo,omitempty"`
	EmitSRT            bool        `json:"emit_srt"`
	LipSyncMode        LipSyncMode `json:"lip_sync_mode,omitempty"`
	MaxYawDeg          float64     `json:"max_yaw_deg,omitempty"`
	MinFacePX          int         `json:"min_face_px,omitempty"`
	MinASDScore        float64     `json:"min_asd_score,omitempty"`
	MinMouthVisibility float64     `json:"min_mouth_visibility,omitempty"`
	ForceAllFrames     bool        `json:"force_all_frames,omitempty"`
	FetchArtifacts     bool        `json:"fetch_artifacts,omitempty"`
}

// ExecuteRequest runs the full end-to-end pipeline without pausing for manual review.
type ExecuteRequest struct {
	Prepare PrepareRequest
	Render  RenderOptions
}

// DubResult summarizes the completed video dubbing pipeline output.
type DubResult struct {
	PrepJobID         string          `json:"prep_job_id"`
	MixJobID          string          `json:"mix_job_id"`
	LipSyncJobID      string          `json:"lipsync_job_id,omitempty"`
	LipSyncMode       LipSyncMode     `json:"lip_sync_mode,omitempty"`
	GatedInCount      int             `json:"gated_in_count,omitempty"`
	PassthroughCount  int             `json:"passthrough_count,omitempty"`
	GPUFramesSavedPct float64         `json:"gpu_frames_saved_pct,omitempty"`
	TTSEngine         TTSEngine       `json:"tts_engine"`
	DurationMS        int             `json:"duration_ms"`
	MaxAbsDriftMS     int             `json:"max_abs_drift_ms"`
	AllFitSlot        bool            `json:"all_fit_slot"`
	Slots             []MixSlotReport `json:"slots"`
	TotalTTSCalls     int             `json:"total_tts_calls"`
	SlotLockedCount   int             `json:"slot_locked_count"`
	ContentPath       string          `json:"content_path"`
	SubtitlesPath     string          `json:"subtitles_path,omitempty"`
	VideoBytes        []byte          `json:"-"`
	SubtitlesSRT      string          `json:"subtitles_srt,omitempty"`
	Script            *DubScript      `json:"script,omitempty"`
}

// DigitalHumanRequest drives daily talking-head videos from a reusable loopable base plate
// (e.g. generated once by minimax-h3-lite) + VoxCPM2/IndexTTS-2.5 speech + LipSyncWorker.
type DigitalHumanRequest struct {
	BaseVideoBytes []byte
	BaseFilename   string
	BaseVideoURI   string
	Text           string
	Language       string
	Instructions   string
	ReferenceAudio string
	TTSEngine      TTSEngine
	LipSyncMode    LipSyncMode
	ForceAllFrames *bool
	FetchArtifacts bool
}

// DigitalHumanResult returns the finished talking-head digital human video & telemetry.
type DigitalHumanResult struct {
	LipSyncJobID      string      `json:"lipsync_job_id"`
	TTSEngine         TTSEngine   `json:"tts_engine"`
	LipSyncMode       LipSyncMode `json:"lip_sync_mode"`
	AudioDurationMS   int         `json:"audio_duration_ms"`
	DurationMS        int         `json:"duration_ms"`
	GatedInCount      int         `json:"gated_in_count"`
	PassthroughCount  int         `json:"passthrough_count"`
	GPUFramesSavedPct float64     `json:"gpu_frames_saved_pct"`
	ContentPath       string      `json:"content_path"`
	VideoBytes        []byte      `json:"-"`
}

// Orchestrator coordinates Prep -> Equal-Length Translate -> Bounded-Concurrent TTS -> Pure-CPU Mix.
type Orchestrator struct {
	Media             MediaClient
	Translator        ScriptTranslator
	IndexTTS          SpeechClient
	VoxCPM            SpeechClient
	MaxTTSConcurrency int
}

// PrepareScript runs Stage 1 (video-dub-media prep) and Stage 2 (equal-length translation),
// returning an editable DubScript for optional human-in-the-loop review.
func (o *Orchestrator) PrepareScript(ctx context.Context, req PrepareRequest) (*DubScript, error) {
	if o == nil || o.Media == nil {
		return nil, fmt.Errorf("dubbing orchestrator requires MediaClient")
	}
	srcURI := strings.TrimSpace(req.SourceVideoURI)
	if srcURI == "" {
		if len(req.SourceVideoBytes) == 0 {
			return nil, fmt.Errorf("PrepareScript requires SourceVideoBytes or SourceVideoURI")
		}
		filename := strings.TrimSpace(req.SourceFilename)
		if filename == "" {
			filename = "source.mp4"
		}
		ct := strings.TrimSpace(req.SourceContentType)
		if ct == "" {
			ct = "video/mp4"
		}
		var err error
		srcURI, err = o.Media.UploadInput(ctx, filename, ct, req.SourceVideoBytes)
		if err != nil {
			return nil, fmt.Errorf("stage 1 input upload failed: %w", err)
		}
	}

	prepRes, err := o.Media.Prep(ctx, PrepRequest{
		SourceVideoURI: srcURI,
		SourceLanguage: req.SourceLanguage,
		MaxSpeakers:    req.MaxSpeakers,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 1 prep failed: %w", err)
	}

	srcLang := normalizeLangCode(req.SourceLanguage)
	if srcLang == "" || srcLang == "auto" {
		srcLang = normalizeLangCode(prepRes.DetectedLanguage)
	}
	targetLang := normalizeLangCode(req.TargetLanguage)
	if targetLang == "" {
		targetLang = srcLang
	}

	lines := make([]DubLine, 0, len(prepRes.Segments))
	retried := false
	if o.Translator != nil && len(prepRes.Segments) > 0 {
		trRes, err := o.Translator.Translate(ctx, TranslateRequest{
			SourceLanguage: srcLang,
			TargetLanguage: targetLang,
			StyleHint:      req.StyleHint,
			Glossary:       req.Glossary,
			Segments:       prepRes.Segments,
		})
		if err != nil {
			return nil, fmt.Errorf("stage 2 equal-length translation failed: %w", err)
		}
		retried = trRes.RetriedForBudget
		segAssetByIdx := make(map[int]string, len(prepRes.Segments))
		for _, s := range prepRes.Segments {
			segAssetByIdx[s.Idx] = s.SegAsset
		}
		for _, ts := range trRes.Segments {
			lines = append(lines, DubLine{
				Idx:             ts.Idx,
				SpeakerID:       ts.SpeakerID,
				StartS:          ts.StartS,
				EndS:            ts.EndS,
				SlotMS:          ts.SlotMS,
				SourceText:      ts.SourceText,
				FixedSourceText: ts.FixedSourceText,
				TargetText:      ts.TargetText,
				EmotionHint:     ts.EmotionHint,
				SegAsset:        segAssetByIdx[ts.Idx],
				TargetBudget:    ts.TargetBudget,
				BudgetUnit:      ts.BudgetUnit,
				EstimatedUnits:  ts.EstimatedUnits,
				WithinBudget:    ts.WithinBudget,
			})
		}
	} else {
		for _, s := range prepRes.Segments {
			b, u := ComputeSlotBudget(s.SlotMS, targetLang)
			est := CountSpeakingUnits(s.Text, targetLang)
			lines = append(lines, DubLine{
				Idx:             s.Idx,
				SpeakerID:       s.SpeakerID,
				StartS:          s.StartS,
				EndS:            s.EndS,
				SlotMS:          s.SlotMS,
				SourceText:      s.Text,
				FixedSourceText: s.Text,
				TargetText:      s.Text,
				SegAsset:        s.SegAsset,
				TargetBudget:    b,
				BudgetUnit:      u,
				EstimatedUnits:  est,
				WithinBudget:    IsWithinSlotBudget(est, b),
			})
		}
	}

	return &DubScript{
		PrepJobID:        prepRes.PrepJobID,
		SourceLanguage:   srcLang,
		TargetLanguage:   targetLang,
		DurationMS:       prepRes.DurationMS,
		Separator:        prepRes.Separator,
		RetriedForBudget: retried,
		Speakers:         prepRes.Speakers,
		Lines:            lines,
	}, nil
}

// RenderFromScript runs Stage 3 (bounded-concurrent TTS with per-speaker voice clones +
// optional direct emo_audio & target_duration_ms slot locking) and Stage 4 (pure-CPU Mix).
func (o *Orchestrator) RenderFromScript(ctx context.Context, script *DubScript, opts RenderOptions) (*DubResult, error) {
	if o == nil || o.Media == nil {
		return nil, fmt.Errorf("dubbing orchestrator requires MediaClient")
	}
	if script == nil || strings.TrimSpace(script.PrepJobID) == "" {
		return nil, fmt.Errorf("RenderFromScript requires a prepared DubScript with PrepJobID")
	}
	if len(script.Lines) == 0 {
		return nil, fmt.Errorf("DubScript contains no dialogue lines")
	}

	defaultEngine, err := o.resolveEngine(opts.TTSEngine)
	if err != nil {
		return nil, err
	}

	useEmoAudio := true
	if opts.UseSourceEmoAudio != nil {
		useEmoAudio = *opts.UseSourceEmoAudio
	}
	defaultEmoAlpha := opts.DefaultEmoAlpha
	if defaultEmoAlpha <= 0 || defaultEmoAlpha > 1.0 {
		defaultEmoAlpha = 0.85
	}

	// Fetch each unique speaker's reference WAV once so multi-line scenes never re-download speaker refs.
	speakerAssetByID := make(map[string]string, len(script.Speakers))
	for _, sp := range script.Speakers {
		speakerAssetByID[sp.SpeakerID] = sp.RefAsset
	}
	speakerRefB64 := make(map[string]string, len(script.Speakers))
	activeIndices := make([]int, 0, len(script.Lines))
	for i, line := range script.Lines {
		if line.Skip || strings.TrimSpace(line.TargetText) == "" {
			continue
		}
		activeIndices = append(activeIndices, i)
		if _, cached := speakerRefB64[line.SpeakerID]; !cached {
			assetName := speakerAssetByID[line.SpeakerID]
			if assetName != "" {
				wavBytes, fetchErr := o.Media.FetchAsset(ctx, script.PrepJobID, assetName)
				if fetchErr != nil {
					return nil, fmt.Errorf("fetch speaker ref %s (%s): %w", line.SpeakerID, assetName, fetchErr)
				}
				speakerRefB64[line.SpeakerID] = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wavBytes)
			}
		}
	}
	if len(activeIndices) == 0 {
		return nil, fmt.Errorf("all dialogue lines were skipped or empty")
	}

	maxConc := o.MaxTTSConcurrency
	if maxConc <= 0 {
		maxConc = 3
	}
	if maxConc > len(activeIndices) {
		maxConc = len(activeIndices)
	}

	type lineOutcome struct {
		mixSeg     MixSegmentInput
		slotLocked bool
		err        error
	}
	outcomes := make([]lineOutcome, len(activeIndices))
	sem := make(chan struct{}, maxConc)
	var wg sync.WaitGroup
	renderCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ttsLang := strings.ToUpper(normalizeLangCode(script.TargetLanguage))
	if ttsLang == "" {
		ttsLang = "AUTO"
	}

	for pos, lineIdx := range activeIndices {
		wg.Add(1)
		go func(slotPos int, idxInScript int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-renderCtx.Done():
				outcomes[slotPos].err = renderCtx.Err()
				return
			}

			line := script.Lines[idxInScript]
			engine := defaultEngine
			if line.OverrideEngine != "" && line.OverrideEngine != TTSEngineAuto {
				resolved, rErr := o.resolveEngine(line.OverrideEngine)
				if rErr != nil {
					outcomes[slotPos].err = rErr
					cancel()
					return
				}
				engine = resolved
			}
			client := o.speechClientFor(engine)
			refDataURI := speakerRefB64[line.SpeakerID]
			normLoud := false

			synthReq := SpeechSynthRequest{
				Model:             string(engine),
				Input:             strings.TrimSpace(line.TargetText),
				Language:          ttsLang,
				ReferenceAudio:    refDataURI,
				ResponseFormat:    "wav",
				NormalizeLoudness: &normLoud,
			}

			if engine == TTSEngineIndexTTS25 {
				if line.SlotMS >= 500 {
					td := line.SlotMS
					synthReq.TargetDurationMS = &td
				}
				if line.DurationFactor != nil {
					df := *line.DurationFactor
					synthReq.DurationFactor = &df
				}
				if useEmoAudio && strings.TrimSpace(line.SegAsset) != "" {
					segWav, fErr := o.Media.FetchAsset(renderCtx, script.PrepJobID, line.SegAsset)
					if fErr != nil {
						outcomes[slotPos].err = fmt.Errorf("fetch segment emo_audio idx=%d (%s): %w", line.Idx, line.SegAsset, fErr)
						cancel()
						return
					}
					synthReq.EmoAudio = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(segWav)
					alpha := defaultEmoAlpha
					if line.EmoAlpha != nil {
						alpha = *line.EmoAlpha
					}
					synthReq.EmoAlpha = &alpha
				} else if strings.TrimSpace(line.EmotionHint) != "" {
					synthReq.Instructions = strings.TrimSpace(line.EmotionHint)
				}
			} else {
				// VoxCPM2: controllable clone via instructions + reference_audio
				if strings.TrimSpace(line.EmotionHint) != "" {
					synthReq.Instructions = strings.TrimSpace(line.EmotionHint)
				}
			}

			synthRes, sErr := client.Synthesize(renderCtx, synthReq)
			if sErr != nil {
				outcomes[slotPos].err = fmt.Errorf("stage 3 TTS (%s) failed on line %d: %w", engine, line.Idx, sErr)
				cancel()
				return
			}
			outcomes[slotPos] = lineOutcome{
				mixSeg: MixSegmentInput{
					Idx:      line.Idx,
					StartS:   line.StartS,
					EndS:     line.EndS,
					Text:     strings.TrimSpace(line.TargetText),
					AudioB64: base64.StdEncoding.EncodeToString(synthRes.AudioBytes),
				},
				slotLocked: synthRes.SlotLocked,
			}
		}(pos, lineIdx)
	}
	wg.Wait()

	mixSegments := make([]MixSegmentInput, 0, len(outcomes))
	slotLockedCount := 0
	for _, out := range outcomes {
		if out.err != nil {
			return nil, out.err
		}
		if out.slotLocked {
			slotLockedCount++
		}
		mixSegments = append(mixSegments, out.mixSeg)
	}

	ducking := opts.DuckingDB
	if ducking == 0 {
		ducking = -3.5
	}
	targetLUFS := opts.TargetLUFS
	if targetLUFS == 0 {
		targetLUFS = -14.0
	}
	maxAtempo := opts.MaxAtempo
	if maxAtempo == 0 {
		maxAtempo = 1.15
	}

	mixRes, err := o.Media.Mix(ctx, MixRequest{
		PrepJobID:      script.PrepJobID,
		DubbedSegments: mixSegments,
		DuckingDB:      ducking,
		TargetLUFS:     targetLUFS,
		MaxAtempo:      maxAtempo,
		EmitSRT:        opts.EmitSRT,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 4 mix failed: %w", err)
	}

	result := &DubResult{
		PrepJobID:       script.PrepJobID,
		MixJobID:        mixRes.MixJobID,
		LipSyncMode:     LipSyncOff,
		TTSEngine:       defaultEngine,
		DurationMS:      mixRes.DurationMS,
		MaxAbsDriftMS:   mixRes.MaxAbsDriftMS,
		AllFitSlot:      mixRes.AllFitSlot,
		Slots:           mixRes.Slots,
		TotalTTSCalls:   len(mixSegments),
		SlotLockedCount: slotLockedCount,
		ContentPath:     mixRes.ContentPath,
		SubtitlesPath:   mixRes.SubtitlesPath,
		Script:          script,
	}

	finalVideoJobID := mixRes.MixJobID
	lsMode := LipSyncMode(strings.ToLower(strings.TrimSpace(string(opts.LipSyncMode))))
	if lsMode != "" && lsMode != LipSyncOff {
		if lsMode != LipSyncFast && lsMode != LipSyncHQ {
			return nil, fmt.Errorf("unsupported lip_sync_mode %q (expected off, fast, or hq)", lsMode)
		}
		lsRes, lsErr := o.Media.LipSync(ctx, LipSyncRequest{
			LipSyncMode:        lsMode,
			MixJobID:           mixRes.MixJobID,
			MaxYawDeg:          opts.MaxYawDeg,
			MinFacePX:          opts.MinFacePX,
			MinASDScore:        opts.MinASDScore,
			MinMouthVisibility: opts.MinMouthVisibility,
			ForceAllFrames:     opts.ForceAllFrames,
		})
		if lsErr != nil {
			return nil, fmt.Errorf("stage 5 lip-sync (%s) failed: %w", lsMode, lsErr)
		}
		result.LipSyncJobID = lsRes.LipSyncJobID
		result.LipSyncMode = lsMode
		result.GatedInCount = lsRes.GatedInCount
		result.PassthroughCount = lsRes.PassthroughCount
		result.GPUFramesSavedPct = lsRes.GPUFramesSavedPct
		result.ContentPath = lsRes.ContentPath
		finalVideoJobID = lsRes.LipSyncJobID
	}

	if opts.FetchArtifacts {
		mp4, err := o.Media.FetchOutputVideo(ctx, finalVideoJobID)
		if err != nil {
			return nil, fmt.Errorf("fetch final dubbed video: %w", err)
		}
		result.VideoBytes = mp4
		if opts.EmitSRT {
			srt, err := o.Media.FetchSubtitles(ctx, mixRes.MixJobID)
			if err != nil {
				return nil, fmt.Errorf("fetch final SRT subtitles: %w", err)
			}
			result.SubtitlesSRT = srt
		}
	}

	return result, nil
}

// RenderDigitalHuman turns a creator's base loop video + script text into a lip-synced talking-head video
// (defaults to VoxCPM2 48kHz speech + MuseTalk 1.5 fast commercial-clean lip-sync).
func (o *Orchestrator) RenderDigitalHuman(ctx context.Context, req DigitalHumanRequest) (*DigitalHumanResult, error) {
	if o == nil || o.Media == nil {
		return nil, fmt.Errorf("dubbing orchestrator requires MediaClient")
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, fmt.Errorf("RenderDigitalHuman requires non-empty Text")
	}
	srcURI := strings.TrimSpace(req.BaseVideoURI)
	if srcURI == "" {
		if len(req.BaseVideoBytes) == 0 {
			return nil, fmt.Errorf("RenderDigitalHuman requires BaseVideoBytes or BaseVideoURI")
		}
		fn := strings.TrimSpace(req.BaseFilename)
		if fn == "" {
			fn = "digital_human_base.mp4"
		}
		var err error
		srcURI, err = o.Media.UploadInput(ctx, fn, "video/mp4", req.BaseVideoBytes)
		if err != nil {
			return nil, fmt.Errorf("upload digital human base video: %w", err)
		}
	}

	engine := req.TTSEngine
	if engine == "" || engine == TTSEngineAuto {
		if o.VoxCPM != nil {
			engine = TTSEngineVoxCPM2
		} else {
			engine = TTSEngineIndexTTS25
		}
	}
	resolvedEngine, err := o.resolveEngine(engine)
	if err != nil {
		return nil, err
	}
	speechRes, err := o.speechClientFor(resolvedEngine).Synthesize(ctx, SpeechSynthRequest{
		Model:          string(resolvedEngine),
		Input:          text,
		Language:       strings.ToUpper(normalizeLangCode(req.Language)),
		Instructions:   strings.TrimSpace(req.Instructions),
		ReferenceAudio: strings.TrimSpace(req.ReferenceAudio),
		ResponseFormat: "wav",
	})
	if err != nil {
		return nil, fmt.Errorf("digital human speech synthesis failed: %w", err)
	}

	lsMode := req.LipSyncMode
	if lsMode == "" || lsMode == LipSyncOff {
		lsMode = LipSyncFast
	}
	forceAll := true
	if req.ForceAllFrames != nil {
		forceAll = *req.ForceAllFrames
	}
	lsRes, err := o.Media.LipSync(ctx, LipSyncRequest{
		LipSyncMode:    lsMode,
		SourceVideoURI: srcURI,
		AudioB64:       "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(speechRes.AudioBytes),
		ForceAllFrames: forceAll,
	})
	if err != nil {
		return nil, fmt.Errorf("digital human lip-sync failed: %w", err)
	}

	out := &DigitalHumanResult{
		LipSyncJobID:      lsRes.LipSyncJobID,
		TTSEngine:         resolvedEngine,
		LipSyncMode:       lsMode,
		AudioDurationMS:   speechRes.DurationMS,
		DurationMS:        lsRes.DurationMS,
		GatedInCount:      lsRes.GatedInCount,
		PassthroughCount:  lsRes.PassthroughCount,
		GPUFramesSavedPct: lsRes.GPUFramesSavedPct,
		ContentPath:       lsRes.ContentPath,
	}
	if req.FetchArtifacts {
		mp4, err := o.Media.FetchOutputVideo(ctx, lsRes.LipSyncJobID)
		if err != nil {
			return nil, fmt.Errorf("fetch digital human video: %w", err)
		}
		out.VideoBytes = mp4
	}
	return out, nil
}

// Execute runs all 4 stages end-to-end without manual script edits.
func (o *Orchestrator) Execute(ctx context.Context, req ExecuteRequest) (*DubResult, error) {
	script, err := o.PrepareScript(ctx, req.Prepare)
	if err != nil {
		return nil, err
	}
	return o.RenderFromScript(ctx, script, req.Render)
}

func (o *Orchestrator) resolveEngine(requested TTSEngine) (TTSEngine, error) {
	switch requested {
	case "", TTSEngineAuto:
		if o.IndexTTS != nil {
			return TTSEngineIndexTTS25, nil
		}
		if o.VoxCPM != nil {
			return TTSEngineVoxCPM2, nil
		}
		return "", fmt.Errorf("no TTS SpeechClient configured on dubbing orchestrator")
	case TTSEngineIndexTTS25:
		if o.IndexTTS == nil {
			return "", fmt.Errorf("IndexTTS-2.5 SpeechClient is not configured")
		}
		return TTSEngineIndexTTS25, nil
	case TTSEngineVoxCPM2:
		if o.VoxCPM == nil {
			return "", fmt.Errorf("VoxCPM2 SpeechClient is not configured")
		}
		return TTSEngineVoxCPM2, nil
	default:
		return "", fmt.Errorf("unsupported TTS engine %q", requested)
	}
}

func (o *Orchestrator) speechClientFor(engine TTSEngine) SpeechClient {
	if engine == TTSEngineVoxCPM2 {
		return o.VoxCPM
	}
	return o.IndexTTS
}

// ---------------------------------------------------------------------------
// Concrete HTTP Worker Clients (video-dub-media + tts-indextts25 / tts-voxcpm2)
// ---------------------------------------------------------------------------

// HTTPMediaClient talks to a deployed video-dub-media Modal worker using Bearer auth.
type HTTPMediaClient struct {
	BaseURL      string
	BearerToken  string
	PollInterval time.Duration
	HTTPClient   *http.Client
}

func NewHTTPMediaClient(baseURL, bearerToken string, client *http.Client) *HTTPMediaClient {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &HTTPMediaClient{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		BearerToken:  strings.TrimSpace(bearerToken),
		PollInterval: 2 * time.Second,
		HTTPClient:   client,
	}
}

func (c *HTTPMediaClient) UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/inputs", bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	req.Header.Set("Content-Type", contentType)
	if filename != "" {
		req.Header.Set("X-Filename", filename)
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST /v1/inputs failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.URI == "" {
		return "", fmt.Errorf("invalid /v1/inputs response: %s", string(body))
	}
	return out.URI, nil
}

func (c *HTTPMediaClient) Prep(ctx context.Context, req PrepRequest) (PrepResult, error) {
	payload := map[string]any{"action": "prep"}
	if req.SourceVideoURI != "" {
		payload["source_video_uri"] = req.SourceVideoURI
	}
	if req.SourceVideoB64 != "" {
		payload["source_video_b64"] = req.SourceVideoB64
	}
	if req.SourceLanguage != "" {
		payload["source_language"] = req.SourceLanguage
	}
	if req.MaxSpeakers > 0 {
		payload["max_speakers"] = req.MaxSpeakers
	}
	jobID, err := c.submitDubbing(ctx, payload)
	if err != nil {
		return PrepResult{}, err
	}
	rawRec, err := c.pollDubbingUntilDone(ctx, jobID)
	if err != nil {
		return PrepResult{}, err
	}
	var parsed struct {
		Prep PrepResult `json:"prep"`
	}
	if err := json.Unmarshal(rawRec, &parsed); err != nil {
		return PrepResult{}, fmt.Errorf("decode prep manifest: %w", err)
	}
	if parsed.Prep.PrepJobID == "" {
		parsed.Prep.PrepJobID = jobID
	}
	return parsed.Prep, nil
}

func (c *HTTPMediaClient) Mix(ctx context.Context, req MixRequest) (MixResult, error) {
	payload := map[string]any{
		"action":          "mix",
		"prep_job_id":     req.PrepJobID,
		"dubbed_segments": req.DubbedSegments,
		"emit_srt":        req.EmitSRT,
	}
	if req.DuckingDB != 0 {
		payload["ducking_db"] = req.DuckingDB
	}
	if req.TargetLUFS != 0 {
		payload["target_lufs"] = req.TargetLUFS
	}
	if req.MaxAtempo != 0 {
		payload["max_atempo"] = req.MaxAtempo
	}
	jobID, err := c.submitDubbing(ctx, payload)
	if err != nil {
		return MixResult{}, err
	}
	rawRec, err := c.pollDubbingUntilDone(ctx, jobID)
	if err != nil {
		return MixResult{}, err
	}
	var parsed struct {
		DurationMS   int    `json:"duration_ms"`
		VideoURL     string `json:"video_url"`
		SubtitlesURL string `json:"subtitles_url"`
		Mix          struct {
			MaxAbsDriftMS int             `json:"max_abs_drift_ms"`
			AllFitSlot    bool            `json:"all_fit_slot"`
			Slots         []MixSlotReport `json:"slots"`
		} `json:"mix"`
		Metadata struct {
			MaxAbsDriftMS int             `json:"max_abs_drift_ms"`
			AllFitSlot    bool            `json:"all_fit_slot"`
			Slots         []MixSlotReport `json:"slots"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rawRec, &parsed); err != nil {
		return MixResult{}, fmt.Errorf("decode mix result: %w", err)
	}
	maxDrift := parsed.Mix.MaxAbsDriftMS
	allFit := parsed.Mix.AllFitSlot
	slots := parsed.Mix.Slots
	if len(slots) == 0 && len(parsed.Metadata.Slots) > 0 {
		maxDrift = parsed.Metadata.MaxAbsDriftMS
		allFit = parsed.Metadata.AllFitSlot
		slots = parsed.Metadata.Slots
	}
	contentPath := parsed.VideoURL
	if contentPath == "" {
		contentPath = "/v1/videos/dubbing/" + jobID + "/content"
	}
	return MixResult{
		MixJobID:      jobID,
		DurationMS:    parsed.DurationMS,
		MaxAbsDriftMS: maxDrift,
		AllFitSlot:    allFit,
		Slots:         slots,
		ContentPath:   contentPath,
		SubtitlesPath: parsed.SubtitlesURL,
	}, nil
}

func (c *HTTPMediaClient) LipSync(ctx context.Context, req LipSyncRequest) (LipSyncResult, error) {
	mode := req.LipSyncMode
	if mode == "" || mode == LipSyncOff {
		mode = LipSyncFast
	}
	payload := map[string]any{
		"action":           "lipsync",
		"lip_sync_mode":    string(mode),
		"force_all_frames": req.ForceAllFrames,
	}
	if req.MixJobID != "" {
		payload["mix_job_id"] = req.MixJobID
	}
	if req.SourceVideoURI != "" {
		payload["source_video_uri"] = req.SourceVideoURI
	}
	if req.SourceVideoB64 != "" {
		payload["source_video_b64"] = req.SourceVideoB64
	}
	if req.AudioURI != "" {
		payload["audio_uri"] = req.AudioURI
	}
	if req.AudioB64 != "" {
		payload["audio_b64"] = req.AudioB64
	}
	if req.MaxYawDeg > 0 {
		payload["max_yaw_deg"] = req.MaxYawDeg
	}
	if req.MinFacePX > 0 {
		payload["min_face_px"] = req.MinFacePX
	}
	if req.MinASDScore > 0 {
		payload["min_asd_score"] = req.MinASDScore
	}
	if req.MinMouthVisibility > 0 {
		payload["min_mouth_visibility"] = req.MinMouthVisibility
	}
	jobID, err := c.submitDubbing(ctx, payload)
	if err != nil {
		return LipSyncResult{}, err
	}
	rawRec, err := c.pollDubbingUntilDone(ctx, jobID)
	if err != nil {
		return LipSyncResult{}, err
	}
	var parsed struct {
		DurationMS int    `json:"duration_ms"`
		VideoURL   string `json:"video_url"`
		LipSync    struct {
			LipSyncMode       string         `json:"lip_sync_mode"`
			EngineUsed        string         `json:"engine_used"`
			GatedInCount      int            `json:"gated_in_count"`
			PassthroughCount  int            `json:"passthrough_count"`
			GPUFramesSavedPct float64        `json:"gpu_frames_saved_pct"`
			SkippedReasons    map[string]int `json:"skipped_reasons"`
		} `json:"lipsync"`
	}
	if err := json.Unmarshal(rawRec, &parsed); err != nil {
		return LipSyncResult{}, fmt.Errorf("decode lipsync result: %w", err)
	}
	contentPath := parsed.VideoURL
	if contentPath == "" {
		contentPath = "/v1/videos/dubbing/" + jobID + "/content"
	}
	return LipSyncResult{
		LipSyncJobID:      jobID,
		LipSyncMode:       LipSyncMode(parsed.LipSync.LipSyncMode),
		EngineUsed:        parsed.LipSync.EngineUsed,
		DurationMS:        parsed.DurationMS,
		GatedInCount:      parsed.LipSync.GatedInCount,
		PassthroughCount:  parsed.LipSync.PassthroughCount,
		GPUFramesSavedPct: parsed.LipSync.GPUFramesSavedPct,
		SkippedReasons:    parsed.LipSync.SkippedReasons,
		ContentPath:       contentPath,
	}, nil
}

func (c *HTTPMediaClient) FetchAsset(ctx context.Context, prepJobID, assetName string) ([]byte, error) {
	return c.getBytes(ctx, "/v1/videos/dubbing/"+prepJobID+"/assets/"+assetName, 32<<20)
}

func (c *HTTPMediaClient) FetchOutputVideo(ctx context.Context, mixJobID string) ([]byte, error) {
	return c.getBytes(ctx, "/v1/videos/dubbing/"+mixJobID+"/content", 256<<20)
}

func (c *HTTPMediaClient) FetchSubtitles(ctx context.Context, mixJobID string) (string, error) {
	b, err := c.getBytes(ctx, "/v1/videos/dubbing/"+mixJobID+"/subtitles", 4<<20)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (c *HTTPMediaClient) submitDubbing(ctx context.Context, payload map[string]any) (string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/videos/dubbing", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST /v1/videos/dubbing failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("missing job id in dubbing submit response: %s", string(body))
	}
	return out.ID, nil
}

func (c *HTTPMediaClient) pollDubbingUntilDone(ctx context.Context, jobID string) ([]byte, error) {
	return pollAsyncJSON(ctx, c.HTTPClient, c.BaseURL+"/v1/videos/dubbing/"+jobID, c.BearerToken, c.PollInterval)
}

func (c *HTTPMediaClient) getBytes(ctx context.Context, path string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.BearerToken)
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s failed (%d): %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// HTTPSpeechClient talks to a deployed tts-indextts25 or tts-voxcpm2 Modal worker.
type HTTPSpeechClient struct {
	BaseURL      string
	BearerToken  string
	PollInterval time.Duration
	HTTPClient   *http.Client
}

func NewHTTPSpeechClient(baseURL, bearerToken string, client *http.Client) *HTTPSpeechClient {
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	return &HTTPSpeechClient{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		BearerToken:  strings.TrimSpace(bearerToken),
		PollInterval: 1500 * time.Millisecond,
		HTTPClient:   client,
	}
}

func (c *HTTPSpeechClient) Synthesize(ctx context.Context, req SpeechSynthRequest) (SpeechSynthResult, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/audio/speech", bytes.NewReader(raw))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.BearerToken)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return SpeechSynthResult{}, fmt.Errorf("POST /v1/audio/speech failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var sub struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &sub); err != nil || sub.ID == "" {
		return SpeechSynthResult{}, fmt.Errorf("missing job id in speech submit response: %s", string(body))
	}

	rawDone, err := pollAsyncJSON(ctx, c.HTTPClient, c.BaseURL+"/v1/audio/speech/"+sub.ID, c.BearerToken, c.PollInterval)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	var done struct {
		DurationMS int `json:"duration_ms"`
		Metadata   struct {
			DurationMS         int     `json:"duration_ms"`
			DurationFactorUsed float64 `json:"duration_factor_used"`
			SlotLocked         bool    `json:"slot_locked"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(rawDone, &done); err != nil {
		return SpeechSynthResult{}, fmt.Errorf("decode speech status: %w", err)
	}
	durMS := done.DurationMS
	if durMS == 0 {
		durMS = done.Metadata.DurationMS
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/audio/speech/"+sub.ID+"/content", nil)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	dlReq.Header.Set("Authorization", "Bearer "+c.BearerToken)
	dlResp, err := c.HTTPClient.Do(dlReq)
	if err != nil {
		return SpeechSynthResult{}, err
	}
	defer dlResp.Body.Close()
	audioBytes, err := io.ReadAll(io.LimitReader(dlResp.Body, 32<<20))
	if err != nil {
		return SpeechSynthResult{}, err
	}
	if dlResp.StatusCode != http.StatusOK || len(audioBytes) == 0 {
		return SpeechSynthResult{}, fmt.Errorf("GET /v1/audio/speech/%s/content failed (%d)", sub.ID, dlResp.StatusCode)
	}
	return SpeechSynthResult{
		JobID:              sub.ID,
		AudioBytes:         audioBytes,
		DurationMS:         durMS,
		DurationFactorUsed: done.Metadata.DurationFactorUsed,
		SlotLocked:         done.Metadata.SlotLocked,
	}, nil
}

func pollAsyncJSON(ctx context.Context, client *http.Client, url, bearer string, interval time.Duration) ([]byte, error) {
	if interval <= 0 {
		interval = time.Second
	}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			// Transient error: sleep and retry
		} else if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("poll %s failed (%d): %s", url, resp.StatusCode, strings.TrimSpace(string(body)))
		} else {
			var probe struct {
				Status string `json:"status"`
				Error  *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(body, &probe); err != nil {
				return nil, fmt.Errorf("decode poll JSON: %w", err)
			}
			switch probe.Status {
			case "completed":
				return body, nil
			case "failed", "cancelled":
				msg := probe.Status
				if probe.Error != nil && probe.Error.Message != "" {
					msg = fmt.Sprintf("%s (%s)", probe.Error.Message, probe.Error.Code)
				}
				return nil, fmt.Errorf("remote job %s: %s", probe.Status, msg)
			}
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
