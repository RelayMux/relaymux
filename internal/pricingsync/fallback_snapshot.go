package pricingsync

import (
	"slices"

	"github.com/RelayMux/relaymux/internal/domain"
)

const builtinFallbackVersionID = "builtin-fallback-v1"

// BuiltinFallbackModels provides exact USD micro-unit per 1M token reference prices
// for major models when no remote reference version has ever been activated.
var BuiltinFallbackModels = []domain.UnifiedReferenceModel{
	// OpenAI
	fallbackModel("gpt-5.2", "openai", 1_750_000, 14_000_000, 175_000, 0),
	fallbackModel("gpt-5", "openai", 1_250_000, 10_000_000, 125_000, 0),
	fallbackModel("gpt-5-mini", "openai", 250_000, 2_000_000, 25_000, 0),
	fallbackModel("gpt-4.1", "openai", 2_000_000, 8_000_000, 500_000, 0),
	fallbackModel("gpt-4.1-mini", "openai", 400_000, 1_600_000, 100_000, 0),
	fallbackModel("gpt-4o", "openai", 2_500_000, 10_000_000, 1_250_000, 0),
	fallbackModel("gpt-4o-mini", "openai", 150_000, 600_000, 75_000, 0),
	fallbackModel("o3", "openai", 2_000_000, 8_000_000, 500_000, 0),
	fallbackModel("o4-mini", "openai", 1_100_000, 4_400_000, 275_000, 0),

	// Anthropic
	fallbackModel("claude-opus-4-6", "anthropic", 5_000_000, 25_000_000, 500_000, 6_250_000),
	fallbackModel("claude-sonnet-4-6", "anthropic", 3_000_000, 15_000_000, 300_000, 3_750_000),
	fallbackModel("claude-opus-4-5", "anthropic", 5_000_000, 25_000_000, 500_000, 6_250_000),
	fallbackModel("claude-sonnet-4-5", "anthropic", 3_000_000, 15_000_000, 300_000, 3_750_000),
	fallbackModel("claude-haiku-4-5", "anthropic", 1_000_000, 5_000_000, 100_000, 1_250_000),
	fallbackModel("claude-3-7-sonnet-20250219", "anthropic", 3_000_000, 15_000_000, 300_000, 3_750_000),
	fallbackModel("claude-3-5-sonnet-20241022", "anthropic", 3_000_000, 15_000_000, 300_000, 3_750_000),

	// Google
	fallbackModel("gemini-2.5-pro", "google", 1_250_000, 10_000_000, 125_000, 0),
	fallbackModel("gemini-2.5-flash", "google", 300_000, 2_500_000, 30_000, 0),
	fallbackModel("gemini-2.0-flash", "google", 100_000, 400_000, 25_000, 0),

	// DeepSeek
	fallbackModel("deepseek-chat", "deepseek", 270_000, 1_100_000, 70_000, 0),
	fallbackModel("deepseek-reasoner", "deepseek", 550_000, 2_190_000, 140_000, 0),
}

func fallbackModel(model, vendor string, input, output, cacheRead, cacheWrite int64) domain.UnifiedReferenceModel {
	return domain.UnifiedReferenceModel{
		ReferenceModel:       model,
		Vendor:               vendor,
		SourceID:             domain.PriceSourceBuiltinFallback,
		SourceLabel:          "fallback",
		VersionID:            builtinFallbackVersionID,
		InputMicroPer1M:      input,
		OutputMicroPer1M:     output,
		CacheReadMicroPer1M:  cacheRead,
		CacheWriteMicroPer1M: cacheWrite,
		Currency:             domain.USD,
	}
}

// BuiltinFallbackSnapshot returns a defensive copy of BuiltinFallbackModels.
func BuiltinFallbackSnapshot() []domain.UnifiedReferenceModel {
	return slices.Clone(BuiltinFallbackModels)
}
