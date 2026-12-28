package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	DefaultTranscriptionMaxUploadBytes int64 = 128 << 20 // 134217728 bytes (128 MiB)
	DefaultTranscriptionMinDurationMs  int64 = 2000
	DefaultTranscriptionMaxDurationMs  int64 = 300000
)

var (
	KnownTranscriptionInputTypes   = []string{"upload", "asset"}
	KnownTranscriptionAudioFormats = []string{"wav", "flac", "mp3"}
	KnownTranscriptionOutputs      = []string{"beats", "melody", "chords", "key", "structure", "abc", "midi", "events"}
	AnalysisTranscriptionOutputs   = []string{"beats", "melody", "chords", "key", "structure"}
)

// MusicTranscriptionCapabilities declares the public capability contract for a music transcription model.
type MusicTranscriptionCapabilities struct {
	InputTypes           []string `json:"input_types"`
	AudioFormats         []string `json:"audio_formats"`
	MaxUploadBytes       int64    `json:"max_upload_bytes"`
	MinDurationMs        int64    `json:"min_duration_ms"`
	MaxDurationMs        int64    `json:"max_duration_ms"`
	OutputFormats        []string `json:"output_formats"`
	DefaultOutputFormats []string `json:"default_output_formats"`
}

// ModelCapabilities wraps structured per-modality capability declarations stored in models.capabilities_json.
type ModelCapabilities struct {
	MusicTranscription *MusicTranscriptionCapabilities `json:"music_transcription,omitempty"`
}

// DefaultSheetSage2Capabilities returns the standard M15 capability declaration for sheetsage2.
func DefaultSheetSage2Capabilities() ModelCapabilities {
	return ModelCapabilities{
		MusicTranscription: &MusicTranscriptionCapabilities{
			InputTypes:           slices.Clone(KnownTranscriptionInputTypes),
			AudioFormats:         slices.Clone(KnownTranscriptionAudioFormats),
			MaxUploadBytes:       DefaultTranscriptionMaxUploadBytes,
			MinDurationMs:        DefaultTranscriptionMinDurationMs,
			MaxDurationMs:        DefaultTranscriptionMaxDurationMs,
			OutputFormats:        slices.Clone(KnownTranscriptionOutputs),
			DefaultOutputFormats: slices.Clone(KnownTranscriptionOutputs),
		},
	}
}

// DefaultSheetSage2CapabilitiesJSON serializes the standard M15 capability declaration for sheetsage2.
func DefaultSheetSage2CapabilitiesJSON() string {
	b, _ := json.Marshal(DefaultSheetSage2Capabilities())
	return string(b)
}

// Validate checks that a MusicTranscriptionCapabilities declaration is well-formed and self-consistent.
func (c MusicTranscriptionCapabilities) Validate() error {
	if err := validateUniqueStringSubset("input_types", c.InputTypes, KnownTranscriptionInputTypes); err != nil {
		return err
	}
	if err := validateUniqueStringSubset("audio_formats", c.AudioFormats, KnownTranscriptionAudioFormats); err != nil {
		return err
	}
	if c.MaxUploadBytes <= 0 || c.MaxUploadBytes > 512<<20 {
		return fmt.Errorf("%w: music_transcription.max_upload_bytes must be positive", ErrInvalidConfig)
	}
	if c.MinDurationMs <= 0 || c.MaxDurationMs < c.MinDurationMs {
		return fmt.Errorf("%w: music_transcription duration bounds are invalid", ErrInvalidConfig)
	}
	if err := validateUniqueStringSubset("output_formats", c.OutputFormats, KnownTranscriptionOutputs); err != nil {
		return err
	}
	if len(c.DefaultOutputFormats) > 0 {
		if err := validateUniqueStringSubset("default_output_formats", c.DefaultOutputFormats, c.OutputFormats); err != nil {
			return err
		}
	}
	return nil
}

// EffectiveDefaultOutputFormats returns default_output_formats or falls back to output_formats.
func (c MusicTranscriptionCapabilities) EffectiveDefaultOutputFormats() []string {
	if len(c.DefaultOutputFormats) > 0 {
		return slices.Clone(c.DefaultOutputFormats)
	}
	return slices.Clone(c.OutputFormats)
}

// SupportsInputType checks whether inputType ("upload" or "asset") is declared by this model.
func (c MusicTranscriptionCapabilities) SupportsInputType(inputType string) bool {
	return slices.Contains(c.InputTypes, inputType)
}

// SupportsAudioFormat checks whether audioFormat ("wav", "flac", or "mp3") is declared by this model.
func (c MusicTranscriptionCapabilities) SupportsAudioFormat(audioFormat string) bool {
	return slices.Contains(c.AudioFormats, audioFormat)
}

// ValidateRequestedOutputFormats verifies a client-selected output_formats list strictly against capabilities.
// Empty request resolves to EffectiveDefaultOutputFormats(). Returns normalized ordered list or error code.
func (c MusicTranscriptionCapabilities) ValidateRequestedOutputFormats(requested []string, explicit bool) ([]string, string, error) {
	if !explicit {
		return c.EffectiveDefaultOutputFormats(), "", nil
	}
	if len(requested) == 0 {
		return nil, "invalid_request", fmt.Errorf("%w: output_formats must not be empty", ErrInvalidConfig)
	}
	seen := make(map[string]struct{}, len(requested))
	out := make([]string, 0, len(requested))
	for _, raw := range requested {
		item := strings.TrimSpace(raw)
		if item == "" {
			return nil, "invalid_request", fmt.Errorf("%w: output_formats contains empty item", ErrInvalidConfig)
		}
		if _, dup := seen[item]; dup {
			return nil, "invalid_request", fmt.Errorf("%w: duplicate output_formats item %q", ErrInvalidConfig, item)
		}
		if !slices.Contains(c.OutputFormats, item) {
			return nil, "unsupported_output_format", fmt.Errorf("%w: output format %q is not supported by this model", ErrInvalidConfig, item)
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out, "", nil
}

// NormalizeCapabilitiesJSON validates a models.capabilities_json string and returns canonical compact JSON.
func NormalizeCapabilitiesJSON(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return "{}", nil
	}
	if !strings.HasPrefix(trimmed, "{") || !json.Valid([]byte(trimmed)) {
		return "", fmt.Errorf("%w: capabilities_json must be a JSON object", ErrInvalidConfig)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return "", fmt.Errorf("%w: capabilities_json must be a JSON object", ErrInvalidConfig)
	}
	if reasoningRaw, ok := obj["reasoning"]; ok && strings.TrimSpace(string(reasoningRaw)) != "null" {
		var supportsReasoning bool
		if err := json.Unmarshal(reasoningRaw, &supportsReasoning); err != nil {
			return "", fmt.Errorf("%w: capabilities.reasoning must be a boolean", ErrInvalidConfig)
		}
	}
	if rpRaw, ok := obj["reasoning_policy"]; ok && strings.TrimSpace(string(rpRaw)) != "null" {
		rp, err := decodeStrictReasoningPolicy(rpRaw)
		if err != nil {
			return "", err
		}
		normRP, err := json.Marshal(rp)
		if err != nil {
			return "", err
		}
		obj["reasoning_policy"] = normRP
	}
	if mtRaw, ok := obj["music_transcription"]; ok && strings.TrimSpace(string(mtRaw)) != "null" {
		var mt MusicTranscriptionCapabilities
		dec := json.NewDecoder(strings.NewReader(string(mtRaw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&mt); err != nil {
			return "", fmt.Errorf("%w: invalid music_transcription capability: %v", ErrInvalidConfig, err)
		}
		if err := mt.Validate(); err != nil {
			return "", err
		}
	}
	compact, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	return string(compact), nil
}

// ParseModelCapabilities decodes models.capabilities_json into a map for API output, returning nil when empty.
func ParseModelCapabilities(raw string) map[string]any {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || len(obj) == 0 {
		return nil
	}
	return obj
}

// ParseMusicTranscriptionCapabilities extracts and validates capabilities.music_transcription if configured.
func ParseMusicTranscriptionCapabilities(raw string) (*MusicTranscriptionCapabilities, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil, nil
	}
	var caps ModelCapabilities
	if err := json.Unmarshal([]byte(trimmed), &caps); err != nil {
		return nil, fmt.Errorf("%w: invalid model capabilities_json", ErrInvalidConfig)
	}
	if caps.MusicTranscription == nil {
		return nil, nil
	}
	if err := caps.MusicTranscription.Validate(); err != nil {
		return nil, err
	}
	return caps.MusicTranscription, nil
}

func validateUniqueStringSubset(field string, values, allowed []string) error {
	if len(values) == 0 {
		return fmt.Errorf("%w: music_transcription.%s must not be empty", ErrInvalidConfig, field)
	}
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		if _, dup := seen[v]; dup {
			return fmt.Errorf("%w: duplicate value %q in music_transcription.%s", ErrInvalidConfig, v, field)
		}
		if !slices.Contains(allowed, v) {
			return fmt.Errorf("%w: unsupported value %q in music_transcription.%s", ErrInvalidConfig, v, field)
		}
		seen[v] = struct{}{}
	}
	return nil
}
