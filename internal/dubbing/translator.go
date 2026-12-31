package dubbing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode"
)

// SourceSegment is a single diarized ASR utterance extracted from the source video.
type SourceSegment struct {
	Idx         int     `json:"idx"`
	SpeakerID   string  `json:"speaker_id"`
	StartS      float64 `json:"start_s"`
	EndS        float64 `json:"end_s"`
	SlotMS      int     `json:"slot_ms"`
	Text        string  `json:"text"`
	SegAsset    string  `json:"seg_asset,omitempty"`
	SegAudioURL string  `json:"seg_audio_url,omitempty"`
}

// TranslatedSegment holds the ASR-corrected source text, equal-length target script,
// and speaking-budget telemetry for a single utterance slot.
type TranslatedSegment struct {
	Idx             int     `json:"idx"`
	SpeakerID       string  `json:"speaker_id"`
	StartS          float64 `json:"start_s"`
	EndS            float64 `json:"end_s"`
	SlotMS          int     `json:"slot_ms"`
	SourceText      string  `json:"source_text"`
	FixedSourceText string  `json:"fixed_source_text"`
	TargetText      string  `json:"target_text"`
	EmotionHint     string  `json:"emotion_hint,omitempty"`
	TargetBudget    int     `json:"target_budget"`
	BudgetUnit      string  `json:"budget_unit"`
	EstimatedUnits  int     `json:"estimated_units"`
	WithinBudget    bool    `json:"within_budget"`
}

// TranslateRequest feeds an entire episode/scene to the equal-length translator so
// ASR homophones can be repaired using full-dialogue context.
type TranslateRequest struct {
	SourceLanguage string            `json:"source_language"`
	TargetLanguage string            `json:"target_language"`
	StyleHint      string            `json:"style_hint,omitempty"`
	Glossary       map[string]string `json:"glossary,omitempty"`
	Segments       []SourceSegment   `json:"segments"`
}

// TranslateResult is returned by ScriptTranslator.Translate.
type TranslateResult struct {
	Model            string              `json:"model"`
	RetriedForBudget bool                `json:"retried_for_budget"`
	Segments         []TranslatedSegment `json:"segments"`
}

// ScriptTranslator repairs ASR homophones and translates scripts into slot-locked target lines.
type ScriptTranslator interface {
	Translate(ctx context.Context, req TranslateRequest) (TranslateResult, error)
}

// ComputeSlotBudget returns the natural speaking budget (unit count + "chars" or "words")
// for a single dialogue slot so dubbed audio fits the original video timing without rushing.
func ComputeSlotBudget(slotMS int, targetLang string) (int, string) {
	if slotMS < 400 {
		slotMS = 400
	}
	slotSec := float64(slotMS) / 1000.0
	lang := normalizeLangCode(targetLang)
	switch lang {
	case "zh":
		return maxInt(2, int(math.Round(slotSec*4.3))), "chars"
	case "ja", "ko":
		return maxInt(2, int(math.Round(slotSec*5.0))), "chars"
	default:
		return maxInt(2, int(math.Round(slotSec*2.65))), "words"
	}
}

// CountSpeakingUnits measures CJK characters (plus inline Latin words) for CJK targets,
// or space-delimited spoken words for Latin targets.
func CountSpeakingUnits(text, targetLang string) int {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0
	}
	lang := normalizeLangCode(targetLang)
	if lang == "zh" || lang == "ja" || lang == "ko" {
		count := 0
		inLatinWord := false
		for _, r := range trimmed {
			switch {
			case isCJKRune(r):
				if inLatinWord {
					count++
					inLatinWord = false
				}
				count++
			case unicode.IsLetter(r) || unicode.IsDigit(r):
				inLatinWord = true
			default:
				if inLatinWord {
					count++
					inLatinWord = false
				}
			}
		}
		if inLatinWord {
			count++
		}
		return count
	}
	words := 0
	for _, tok := range strings.Fields(trimmed) {
		hasAlphaNum := false
		for _, r := range tok {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				hasAlphaNum = true
				break
			}
		}
		if hasAlphaNum {
			words++
		}
	}
	return words
}

// IsWithinSlotBudget permits up to 20% headroom above target budget before triggering tightening.
func IsWithinSlotBudget(estimatedUnits, targetBudget int) bool {
	if targetBudget <= 0 {
		return true
	}
	hardLimit := maxInt(targetBudget+1, int(math.Ceil(float64(targetBudget)*1.20)))
	return estimatedUnits <= hardLimit
}

// EqualLengthTranslator calls any OpenAI-compatible /v1/chat/completions endpoint
// (such as RelayMux itself) to perform full-context ASR typo repair + equal-length translation.
type EqualLengthTranslator struct {
	BaseURL    string
	APIKey     string
	Model      string
	HTTPClient *http.Client
}

// NewEqualLengthTranslator creates an OpenAI-compatible equal-length script translator.
func NewEqualLengthTranslator(baseURL, apiKey, model string, client *http.Client) *EqualLengthTranslator {
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	return &EqualLengthTranslator{
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:     strings.TrimSpace(apiKey),
		Model:      strings.TrimSpace(model),
		HTTPClient: client,
	}
}

type llmSegmentInput struct {
	Idx        int     `json:"idx"`
	SpeakerID  string  `json:"speaker_id"`
	SlotMS     int     `json:"slot_ms"`
	SlotSec    float64 `json:"slot_sec"`
	MaxUnits   int     `json:"max_units"`
	Unit       string  `json:"unit"`
	SourceText string  `json:"source_text"`
}

type llmSegmentOutput struct {
	Idx             int    `json:"idx"`
	FixedSourceText string `json:"fixed_source_text"`
	TargetText      string `json:"target_text"`
	EmotionHint     string `json:"emotion_hint"`
}

type llmTranslateEnvelope struct {
	Segments []llmSegmentOutput `json:"segments"`
}

// Translate repairs ASR homophones and produces slot-locked translations, automatically
// running one focused tightening pass if any line overflows its speaking budget.
func (t *EqualLengthTranslator) Translate(ctx context.Context, req TranslateRequest) (TranslateResult, error) {
	if len(req.Segments) == 0 {
		return TranslateResult{Model: t.Model}, nil
	}
	if t.BaseURL == "" || t.Model == "" {
		return TranslateResult{}, fmt.Errorf("dubbing translator requires base URL and model")
	}

	targetLang := normalizeLangCode(req.TargetLanguage)
	if targetLang == "" {
		targetLang = "en"
	}
	sourceLang := normalizeLangCode(req.SourceLanguage)
	if sourceLang == "" {
		sourceLang = "auto"
	}

	inputs := make([]llmSegmentInput, len(req.Segments))
	budgets := make([]int, len(req.Segments))
	units := make([]string, len(req.Segments))
	for i, seg := range req.Segments {
		slotMS := seg.SlotMS
		if slotMS <= 0 {
			slotMS = int(math.Round((seg.EndS - seg.StartS) * 1000.0))
		}
		b, u := ComputeSlotBudget(slotMS, targetLang)
		budgets[i] = b
		units[i] = u
		inputs[i] = llmSegmentInput{
			Idx:        seg.Idx,
			SpeakerID:  seg.SpeakerID,
			SlotMS:     slotMS,
			SlotSec:    math.Round(float64(slotMS)/10.0) / 100.0,
			MaxUnits:   b,
			Unit:       u,
			SourceText: seg.Text,
		}
	}

	firstPass, err := t.invokeLLM(ctx, buildInitialTranslateMessages(sourceLang, targetLang, req.StyleHint, req.Glossary, inputs))
	if err != nil {
		return TranslateResult{}, err
	}

	byIdx := make(map[int]llmSegmentOutput, len(firstPass.Segments))
	for _, item := range firstPass.Segments {
		byIdx[item.Idx] = item
	}

	out := make([]TranslatedSegment, len(req.Segments))
	var overflowInputs []map[string]any
	for i, seg := range req.Segments {
		slotMS := inputs[i].SlotMS
		res := byIdx[seg.Idx]
		fixed := strings.TrimSpace(res.FixedSourceText)
		if fixed == "" {
			fixed = seg.Text
		}
		target := strings.TrimSpace(res.TargetText)
		if target == "" {
			target = fixed
		}
		est := CountSpeakingUnits(target, targetLang)
		within := IsWithinSlotBudget(est, budgets[i])
		out[i] = TranslatedSegment{
			Idx:             seg.Idx,
			SpeakerID:       seg.SpeakerID,
			StartS:          seg.StartS,
			EndS:            seg.EndS,
			SlotMS:          slotMS,
			SourceText:      seg.Text,
			FixedSourceText: fixed,
			TargetText:      target,
			EmotionHint:     strings.TrimSpace(res.EmotionHint),
			TargetBudget:    budgets[i],
			BudgetUnit:      units[i],
			EstimatedUnits:  est,
			WithinBudget:    within,
		}
		if !within {
			overflowInputs = append(overflowInputs, map[string]any{
				"idx":            seg.Idx,
				"speaker_id":     seg.SpeakerID,
				"slot_ms":        slotMS,
				"max_units":      budgets[i],
				"unit":           units[i],
				"current_units":  est,
				"current_target": target,
				"source_text":    fixed,
			})
		}
	}

	retried := false
	if len(overflowInputs) > 0 {
		retried = true
		tightened, retryErr := t.invokeLLM(ctx, buildTightenMessages(targetLang, overflowInputs))
		if retryErr != nil {
			return TranslateResult{}, fmt.Errorf("equal-length tightening pass failed: %w", retryErr)
		}
		tightByIdx := make(map[int]llmSegmentOutput, len(tightened.Segments))
		for _, item := range tightened.Segments {
			tightByIdx[item.Idx] = item
		}
		for i := range out {
			upd, ok := tightByIdx[out[i].Idx]
			if !ok {
				continue
			}
			cand := strings.TrimSpace(upd.TargetText)
			if cand == "" {
				continue
			}
			est := CountSpeakingUnits(cand, targetLang)
			out[i].TargetText = cand
			if strings.TrimSpace(upd.EmotionHint) != "" {
				out[i].EmotionHint = strings.TrimSpace(upd.EmotionHint)
			}
			out[i].EstimatedUnits = est
			out[i].WithinBudget = IsWithinSlotBudget(est, out[i].TargetBudget)
		}
	}

	return TranslateResult{
		Model:            t.Model,
		RetriedForBudget: retried,
		Segments:         out,
	}, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func buildInitialTranslateMessages(sourceLang, targetLang, styleHint string, glossary map[string]string, inputs []llmSegmentInput) []chatMessage {
	payload := map[string]any{
		"source_language": sourceLang,
		"target_language": targetLang,
		"style_hint":      strings.TrimSpace(styleHint),
		"glossary":        glossary,
		"segments":        inputs,
	}
	raw, _ := json.Marshal(payload)
	sys := "You are a senior short-drama and commercial film dubbing script adapter. " +
		"Given ASR dialogue segments from one scene: " +
		"1) First fix obvious ASR homophone/character typos in fixed_source_text using full-scene context. " +
		"2) Translate or adapt each line into natural spoken target_language in target_text, STRICTLY obeying max_units (words or chars) so the dubbed line fits slot_ms naturally without rushing. " +
		"3) Provide a concise 2-5 word spoken acting direction in emotion_hint (no BGM/music words). " +
		"Return ONLY valid JSON: {\"segments\":[{\"idx\":0,\"fixed_source_text\":\"...\",\"target_text\":\"...\",\"emotion_hint\":\"...\"}]}."
	return []chatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(raw)},
	}
}

func buildTightenMessages(targetLang string, overflow []map[string]any) []chatMessage {
	raw, _ := json.Marshal(map[string]any{
		"target_language":   targetLang,
		"overflow_segments": overflow,
	})
	sys := "Some dubbed dialogue lines exceeded their strict speaking-time budget (max_units). " +
		"Condense ONLY the provided lines into punchy, natural spoken dialogue that fits AT OR BELOW max_units while preserving meaning and emotion. " +
		"Return ONLY valid JSON: {\"segments\":[{\"idx\":0,\"target_text\":\"...\",\"emotion_hint\":\"...\"}]}."
	return []chatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(raw)},
	}
}

func (t *EqualLengthTranslator) invokeLLM(ctx context.Context, messages []chatMessage) (llmTranslateEnvelope, error) {
	reqBody, err := json.Marshal(map[string]any{
		"model":           t.Model,
		"temperature":     0.2,
		"response_format": map[string]string{"type": "json_object"},
		"messages":        messages,
	})
	if err != nil {
		return llmTranslateEnvelope{}, err
	}
	endpoint := t.BaseURL + "/v1/chat/completions"
	if strings.HasSuffix(t.BaseURL, "/v1") {
		endpoint = t.BaseURL + "/chat/completions"
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return llmTranslateEnvelope{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if t.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+t.APIKey)
	}
	resp, err := t.HTTPClient.Do(httpReq)
	if err != nil {
		return llmTranslateEnvelope{}, fmt.Errorf("chat completions request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return llmTranslateEnvelope{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return llmTranslateEnvelope{}, fmt.Errorf("chat completions returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &completion); err != nil {
		return llmTranslateEnvelope{}, fmt.Errorf("decode chat completions response: %w", err)
	}
	if len(completion.Choices) == 0 {
		return llmTranslateEnvelope{}, fmt.Errorf("chat completions returned zero choices")
	}
	content := stripJSONCodeFence(completion.Choices[0].Message.Content)
	var env llmTranslateEnvelope
	if err := json.Unmarshal([]byte(content), &env); err != nil {
		return llmTranslateEnvelope{}, fmt.Errorf("parse translator JSON output: %w", err)
	}
	return env, nil
}

func stripJSONCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "```") {
		if nl := strings.IndexByte(trimmed, '\n'); nl != -1 {
			trimmed = trimmed[nl+1:]
		}
		if end := strings.LastIndex(trimmed, "```"); end != -1 {
			trimmed = trimmed[:end]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	return trimmed
}

func normalizeLangCode(raw string) string {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return ""
	}
	if i := strings.IndexAny(low, "-_"); i > 0 {
		low = low[:i]
	}
	switch low {
	case "chinese", "mandarin", "cn":
		return "zh"
	case "english":
		return "en"
	case "japanese", "jp":
		return "ja"
	case "korean", "kr":
		return "ko"
	default:
		return low
	}
}

func isCJKRune(r rune) bool {
	return (r >= 0x3400 && r <= 0x9FFF) ||
		(r >= 0x3040 && r <= 0x30FF) ||
		(r >= 0xAC00 && r <= 0xD7AF)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
