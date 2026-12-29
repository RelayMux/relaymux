package ledger

import (
	"encoding/json"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

const (
	imageTokensEstimate int64 = 1000
	maxWalkRunes        int64 = 2_000_000
	maxToolsJSONBytes         = 200_000
)

// HoldConfig configures global dynamic pre-authorization bounds in exact micro-credits.
type HoldConfig struct {
	GlobalMinMicro    int64
	GlobalMaxMicro    int64
	OutputTokenBuffer int64
}

// DefaultHoldConfig returns conservative production bounds (0.001..500 credits, 512 out tokens).
func DefaultHoldConfig() HoldConfig {
	return HoldConfig{
		GlobalMinMicro:    1_000,
		GlobalMaxMicro:    500 * domain.MicroScale,
		OutputTokenBuffer: 512,
	}
}

type textStats struct {
	runes       int64
	cjk         int64
	mediaBlocks int64
}

func isCJKRune(r rune) bool {
	return (r >= 0x3000 && r <= 0x9FFF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xAC00 && r <= 0xD7AF)
}

func (s *textStats) addString(str string) {
	if str == "" || s.runes >= maxWalkRunes {
		return
	}
	for _, r := range str {
		if s.runes >= maxWalkRunes {
			return
		}
		s.runes++
		if isCJKRune(r) {
			s.cjk++
		}
	}
}

func (s *textStats) tokens() int64 {
	if s.runes == 0 && s.mediaBlocks == 0 {
		return 0
	}
	nonCJK := s.runes - s.cjk
	if nonCJK < 0 {
		nonCJK = 0
	}
	// Exact integer math for ceil(cjk * 1.2 + nonCJK / 3.5) = ceil((cjk*42 + nonCJK*10) / 35).
	textToks := domain.CeilDivInt64(s.cjk*42+nonCJK*10, 35)
	total := textToks + s.mediaBlocks*imageTokensEstimate
	if total < 1 {
		return 1
	}
	return total
}

// EstimateTextTokens deterministically estimates tokens for arbitrary UTF-8 text (CJK-aware).
func EstimateTextTokens(text string) int64 {
	if text == "" {
		return 0
	}
	var st textStats
	st.addString(text)
	return st.tokens()
}

func walkPayload(val any, st *textStats) {
	if val == nil || st.runes >= maxWalkRunes {
		return
	}
	switch v := val.(type) {
	case string:
		st.addString(v)
	case []any:
		for _, item := range v {
			if st.runes >= maxWalkRunes {
				return
			}
			walkPayload(item, st)
		}
	case map[string]any:
		if rawType, ok := v["type"].(string); ok {
			switch strings.ToLower(rawType) {
			case "image_url", "image", "input_image":
				st.mediaBlocks++
				return
			}
		}
		for _, field := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
			if _, ok := v[field]; ok {
				st.mediaBlocks++
				return
			}
		}
		for _, key := range []string{"text", "content", "parts", "prompt", "arguments", "input", "output"} {
			if sub, exists := v[key]; exists {
				walkPayload(sub, st)
			}
		}
		if fn, ok := v["function"].(map[string]any); ok {
			if args, exists := fn["arguments"]; exists {
				walkPayload(args, st)
			}
		}
	}
}

// EstimateRequestInputTokens estimates input tokens across OpenAI Chat, Responses, Anthropic, and Gemini payloads.
func EstimateRequestInputTokens(body map[string]any, rawBodyLen int) int64 {
	if len(body) > 0 {
		var st textStats
		for _, key := range []string{"messages", "input", "contents", "system", "systemInstruction", "instructions", "prompt"} {
			if sub, ok := body[key]; ok {
				walkPayload(sub, &st)
			}
		}
		if tools, ok := body["tools"]; ok && tools != nil {
			if raw, err := json.Marshal(tools); err == nil && len(raw) > 0 {
				if len(raw) > maxToolsJSONBytes {
					raw = raw[:maxToolsJSONBytes]
				}
				st.addString(string(raw))
			}
		}
		if st.runes > 0 || st.mediaBlocks > 0 {
			return st.tokens()
		}
	}
	if rawBodyLen > 0 {
		toks := domain.CeilDivInt64(int64(rawBodyLen), 4)
		if toks < 1 {
			return 1
		}
		return toks
	}
	return 0
}

func extractRequestedMaxOutputTokens(body map[string]any) int64 {
	if len(body) == 0 {
		return 0
	}
	for _, key := range []string{"max_tokens", "max_output_tokens", "max_completion_tokens"} {
		if v := numericInt64(body[key]); v > 0 {
			return v
		}
	}
	if gc, ok := body["generationConfig"].(map[string]any); ok {
		if v := numericInt64(gc["maxOutputTokens"]); v > 0 {
			return v
		}
	}
	return 0
}

func numericInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return int64(n)
		}
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	return 0
}

// EstimateHoldOutputTokens returns the deterministic output token buffer used at pre-hold time.
func EstimateHoldOutputTokens(model domain.Model, body map[string]any, cfg HoldConfig) int64 {
	if model.Modality == domain.ModalityEmbedding {
		return 0
	}
	if cfg.OutputTokenBuffer < 64 {
		cfg.OutputTokenBuffer = 512
	}
	estOut := cfg.OutputTokenBuffer
	if reqMax := extractRequestedMaxOutputTokens(body); reqMax > 0 {
		if reqMax < 32 {
			estOut = 32
		} else if reqMax < estOut {
			estOut = reqMax
		}
	}
	return estOut
}

// ExtractRequestedCount returns the requested generation multiplicity (e.g. n=4), clamped to [1, 128].
func ExtractRequestedCount(body map[string]any) int64 {
	if len(body) == 0 {
		return 1
	}
	n := numericInt64(body["n"])
	if n < 1 {
		return 1
	}
	if n > 128 {
		return 128
	}
	return n
}

// ComputeDynamicHoldMicro computes an exact int64 pre-auth hold amount for an inference request.
func ComputeDynamicHoldMicro(model domain.Model, book pricing.Book, body map[string]any, estIn int64, cfg HoldConfig) (int64, error) {
	if model.BillingMode == domain.BillingPerCall {
		if model.FixedMicro > 0 {
			return model.FixedMicro, nil
		}
		return model.MinHoldMicro, nil
	}
	if cfg.GlobalMinMicro <= 0 {
		cfg = DefaultHoldConfig()
	}
	if cfg.OutputTokenBuffer < 64 {
		cfg.OutputTokenBuffer = 512
	}
	if cfg.GlobalMaxMicro < cfg.GlobalMinMicro {
		cfg.GlobalMaxMicro = cfg.GlobalMinMicro
	}

	baseStatic := model.MinHoldMicro
	if baseStatic < cfg.GlobalMinMicro {
		baseStatic = cfg.GlobalMinMicro
	}

	estOut := EstimateHoldOutputTokens(model, body, cfg)

	quote, err := book.RetailQuote(pricing.TokenUsage(estIn, estOut, 0, 0, 0))
	if err != nil {
		return 0, err
	}
	if quote.Total == 0 && model.MinHoldMicro == 0 {
		return 0, nil
	}
	clamped := quote.Total
	if clamped < cfg.GlobalMinMicro {
		clamped = cfg.GlobalMinMicro
	}
	if clamped > cfg.GlobalMaxMicro {
		clamped = cfg.GlobalMaxMicro
	}
	if baseStatic > clamped {
		return baseStatic, nil
	}
	return clamped, nil
}
