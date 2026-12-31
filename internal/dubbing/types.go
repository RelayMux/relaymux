package dubbing

import "context"

// TTSEngine selects which managed TTS worker synthesizes dubbed dialogue lines.
type TTSEngine string

const (
	TTSEngineAuto       TTSEngine = "auto"
	TTSEngineIndexTTS25 TTSEngine = "indextts25"
	TTSEngineVoxCPM2    TTSEngine = "voxcpm2"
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
	OutputVideoURI string          `json:"output_video_uri,omitempty"`
}

// LipSyncRequest drives Stage 5 (Apache-2.0 TBDub V1.1 Mask-Free Visual Dubbing Lip-Sync).
type LipSyncRequest struct {
	SourceVideoURI          string   `json:"source_video_uri,omitempty"`
	SourceVideoB64          string   `json:"source_video_b64,omitempty"`
	DrivingAudioURI         string   `json:"driving_audio_uri,omitempty"`
	DrivingAudioB64         string   `json:"driving_audio_b64,omitempty"`
	InferenceMode           string   `json:"inference_mode,omitempty"`
	NumSteps                *int     `json:"num_steps,omitempty"`
	SigmaShift              *float64 `json:"sigma_shift,omitempty"`
	RefCFGScale             *float64 `json:"ref_cfg_scale,omitempty"`
	AudioCFGScale           *float64 `json:"audio_cfg_scale,omitempty"`
	MotionFromLatents       *bool    `json:"motion_from_latents,omitempty"`
	StudentFirstClipPadding *bool    `json:"student_first_clip_padding,omitempty"`
	PerChunkAudio           *bool    `json:"per_chunk_audio,omitempty"`
	CroppedInput            *bool    `json:"cropped_input,omitempty"`
	CPUOffload              *bool    `json:"cpu_offload,omitempty"`
	Seed                    *int     `json:"seed,omitempty"`
	OutputCRF               *int     `json:"output_crf,omitempty"`
	FaceGateEnabled         *bool    `json:"face_gate_enabled,omitempty"`
	MinFaceRatio            *float64 `json:"min_face_ratio,omitempty"`
	MaxYawDeg               *float64 `json:"max_yaw_deg,omitempty"`
	MinWindowSec            *float64 `json:"min_window_sec,omitempty"`
	WindowMergeGapSec       *float64 `json:"window_merge_gap_sec,omitempty"`
	AudioPreserveMix        *bool    `json:"audio_preserve_mix,omitempty"`
}

// LipSyncResult summarizes Stage 5 TBDub visual lip-sync execution.
type LipSyncResult struct {
	LipSyncJobID      string  `json:"lipsync_job_id"`
	DurationMS        int     `json:"duration_ms"`
	InferenceMode     string  `json:"inference_mode"`
	NumSteps          int     `json:"num_steps"`
	GatedInCount      int     `json:"gated_in_count"`
	PassthroughCount  int     `json:"passthrough_count"`
	GPUFramesSavedPct float64 `json:"gpu_frames_saved_pct"`
	ContentPath       string  `json:"content_path"`
	OutputVideoURI    string  `json:"output_video_uri,omitempty"`
}

// LipSyncClient abstracts the video-lipsync-tbdub Modal worker (Stage 5 optional L40S lip-sync).
type LipSyncClient interface {
	UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error)
	LipSync(ctx context.Context, req LipSyncRequest) (LipSyncResult, error)
	FetchOutputVideo(ctx context.Context, jobID string) ([]byte, error)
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

// MediaClient abstracts the video-dub-media Modal worker (Stage 1 L4 Prep + Stage 4 pure-CPU lossless Mix).
type MediaClient interface {
	UploadInput(ctx context.Context, filename, contentType string, data []byte) (string, error)
	Prep(ctx context.Context, req PrepRequest) (PrepResult, error)
	FetchAsset(ctx context.Context, prepJobID, assetName string) ([]byte, error)
	Mix(ctx context.Context, req MixRequest) (MixResult, error)
	FetchOutputVideo(ctx context.Context, mixJobID string) ([]byte, error)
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

// RenderOptions configures Stage 3 (TTS), Stage 4 (pure-CPU Sidechain Mix & lossless -c:v copy),
// and optional Stage 5 (TBDub V1.1 Mask-Free Visual Lip-Sync).
type RenderOptions struct {
	TTSEngine         TTSEngine      `json:"tts_engine,omitempty"`
	UseSourceEmoAudio *bool          `json:"use_source_emo_audio,omitempty"`
	DefaultEmoAlpha   float64        `json:"default_emo_alpha,omitempty"`
	DuckingDB         float64        `json:"ducking_db,omitempty"`
	TargetLUFS        float64        `json:"target_lufs,omitempty"`
	MaxAtempo         float64        `json:"max_atempo,omitempty"`
	EmitSRT           bool           `json:"emit_srt"`
	EnableLipSync     bool           `json:"enable_lip_sync,omitempty"`
	LipSync           LipSyncRequest `json:"lip_sync,omitempty"`
	FetchArtifacts    bool           `json:"fetch_artifacts,omitempty"`
}

// ExecuteRequest runs the full end-to-end 4-stage (or 5-stage with Lip-Sync) pipeline without pausing for manual review.
type ExecuteRequest struct {
	Prepare PrepareRequest
	Render  RenderOptions
}

// DubResult summarizes the completed video dubbing pipeline output.
type DubResult struct {
	PrepJobID       string          `json:"prep_job_id"`
	MixJobID        string          `json:"mix_job_id"`
	LipSyncJobID    string          `json:"lipsync_job_id,omitempty"`
	LipSync         *LipSyncResult  `json:"lipsync,omitempty"`
	TTSEngine       TTSEngine       `json:"tts_engine"`
	DurationMS      int             `json:"duration_ms"`
	MaxAbsDriftMS   int             `json:"max_abs_drift_ms"`
	AllFitSlot      bool            `json:"all_fit_slot"`
	Slots           []MixSlotReport `json:"slots"`
	TotalTTSCalls   int             `json:"total_tts_calls"`
	SlotLockedCount int             `json:"slot_locked_count"`
	ContentPath     string          `json:"content_path"`
	SubtitlesPath   string          `json:"subtitles_path,omitempty"`
	VideoBytes      []byte          `json:"-"`
	SubtitlesSRT    string          `json:"subtitles_srt,omitempty"`
	Script          *DubScript      `json:"script,omitempty"`
}

// Orchestrator coordinates Prep -> Equal-Length Translate -> Bounded-Concurrent TTS -> Pure-CPU Mix -> Optional Stage 5 TBDub Lip-Sync.
type Orchestrator struct {
	Media             MediaClient
	Translator        ScriptTranslator
	IndexTTS          SpeechClient
	VoxCPM            SpeechClient
	LipSync           LipSyncClient
	MaxTTSConcurrency int
}

// PrepareScript runs Stage 1 (video-dub-media prep) and Stage 2 (equal-length translation),
