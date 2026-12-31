package dubbing

import (
	"fmt"
	"strings"
)

// H3Tier selects one of RelayMux's existing 3-tier MiniMax-H3 deployments (no Wan2.2 worker needed).
type H3Tier string

const (
	H3TierLite      H3Tier = "minimax-h3-lite"
	H3TierHighspeed H3Tier = "minimax-h3-highspeed"
	H3TierPro       H3Tier = "minimax-h3"
)

// H3CharacterSwapSpec describes a viral reference-video character replacement request
// targeting RelayMux's existing /v1/videos MiniMax-H3 route (Ref2VA).
type H3CharacterSwapSpec struct {
	Tier              H3Tier
	CharacterImageURL string
	ReferenceVideoURL string
	ReferenceAudioURL string
	StyleNote         string
	Seconds           int
	Resolution        string
	AspectRatio       string
	Seed              *int
}

// BuildH3CharacterSwapPayload returns a /v1/videos payload using managed-video's
// `character_swap` preset on RelayMux's existing MiniMax-H3 stack (zero M8 artifact churn).
func BuildH3CharacterSwapPayload(spec H3CharacterSwapSpec) (map[string]any, error) {
	img := strings.TrimSpace(spec.CharacterImageURL)
	vid := strings.TrimSpace(spec.ReferenceVideoURL)
	if img == "" || vid == "" {
		return nil, fmt.Errorf("character_swap requires both CharacterImageURL and ReferenceVideoURL")
	}
	model := string(spec.Tier)
	if model == "" {
		model = string(H3TierHighspeed)
	}
	sec := spec.Seconds
	if sec <= 0 {
		sec = 5
	}
	res := strings.TrimSpace(spec.Resolution)
	if res == "" {
		res = "768p"
	}

	payload := map[string]any{
		"model":                model,
		"preset":               "character_swap",
		"prompt":               strings.TrimSpace(spec.StyleNote),
		"reference_image_urls": []string{img},
		"reference_video_urls": []string{vid},
		"seconds":              sec,
		"resolution":           res,
		"generate_audio":       strings.TrimSpace(spec.ReferenceAudioURL) != "",
	}
	if aud := strings.TrimSpace(spec.ReferenceAudioURL); aud != "" {
		payload["reference_audio_urls"] = []string{aud}
	}
	if ar := strings.TrimSpace(spec.AspectRatio); ar != "" {
		payload["aspect_ratio"] = ar
	} else {
		payload["aspect_ratio"] = "9:16"
	}
	if spec.Seed != nil {
		payload["seed"] = *spec.Seed
	}
	return payload, nil
}
