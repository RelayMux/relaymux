package protocol

import (
	"encoding/json"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

func decodeUsage(t *testing.T, p domain.ProtocolType, raw string) Usage {
	t.Helper()
	var msg map[string]any
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	return ExtractUsageFromMap(p, msg)
}

func TestAuthoritativeZeroAndMissingUsage(t *testing.T) {
	for _, tc := range []struct {
		proto                    domain.ProtocolType
		record                   string
		input, output, reasoning int64
	}{
		{domain.ProtocolAnthropic, `{"usage":{"input_tokens":0,"cache_creation_input_tokens":5000,"output_tokens":0}}`, 0, 0, 0},
		{domain.ProtocolAnthropic, `{"usage":{"input_tokens":0,"cache_read_input_tokens":5000,"output_tokens":0}}`, 0, 0, 0},
		{domain.ProtocolAnthropic, `{"usage":{"cache_creation_input_tokens":3000,"output_tokens":0}}`, 2000, 0, 0},
		{domain.ProtocolAnthropic, `{"usage":{"input_tokens":null,"output_tokens":5}}`, 5000, 5, 0},
		{domain.ProtocolOpenAIChat, `{"usage":{"prompt_tokens":0,"completion_tokens":0}}`, 0, 0, 0},
		{domain.ProtocolOpenAIResponses, `{"response":{"usage":{"input_tokens":0,"output_tokens":5,"output_tokens_details":{"reasoning_tokens":5}}}}`, 0, 0, 5},
		{domain.ProtocolGemini, `{"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":0,"thoughtsTokenCount":0}}`, 0, 0, 0},
		{domain.ProtocolOpenAIChat, `{"usage":{"prompt_tokens":50,"completion_tokens":2}}`, 50, 2, 0},
		{domain.ProtocolAnthropic, `{}`, 5000, 1, 1},
	} {
		u := decodeUsage(t, tc.proto, tc.record)
		got := FinalizeUsage(u, 5000, "hi", "ok", "")
		if got.InputTokens != tc.input || got.OutputTokens != tc.output || got.ReasoningTokens != tc.reasoning {
			t.Errorf("%s: got %+v, want (%d,%d,%d)", tc.record, got, tc.input, tc.output, tc.reasoning)
		}
	}
}

func TestUsageMergePartialAndZeroFrames(t *testing.T) {
	var u Usage
	u.Merge(decodeUsage(t, domain.ProtocolAnthropic, `{"message":{"usage":{"input_tokens":20,"cache_creation_input_tokens":50,"output_tokens":1}}}`))
	u.Merge(decodeUsage(t, domain.ProtocolAnthropic, `{"usage":{"output_tokens":0,"cache_creation_input_tokens":0}}`))
	if got := FinalizeUsage(u, 5000, "message", "", ""); got.InputTokens != 20 || got.CacheWriteTokens != 0 || got.OutputTokens != 0 {
		t.Fatalf("final=%+v", got)
	}
	var chat Usage
	for _, raw := range []string{`{"usage":{"prompt_tokens":52,"completion_tokens":26}}`, `{"usage":{"prompt_tokens_details":{"cached_tokens":20},"completion_tokens_details":{"reasoning_tokens":8}}}`} {
		chat.Merge(decodeUsage(t, domain.ProtocolOpenAIChat, raw))
	}
	if chat.InputTokens != 32 || chat.OutputTokens != 18 || chat.ReasoningTokens != 8 || chat.CachedInputTokens != 20 {
		t.Fatalf("split detail frames: %+v", chat)
	}
}

func TestCacheDetailMerge(t *testing.T) {
	u := decodeUsage(t, domain.ProtocolAnthropic, `{"usage":{"input_tokens":0,"cache_creation_input_tokens":5000,"cache_creation":{"ephemeral_5m_input_tokens":3000,"ephemeral_1h_input_tokens":2000}}}`)
	u.Merge(decodeUsage(t, domain.ProtocolAnthropic, `{"usage":{"output_tokens":4,"server_tool_use":{"web_search_requests":2}}}`))
	got := FinalizeUsage(u, 5000, "answer", "", "")
	if got.InputTokens != 0 || got.CacheWriteTokens != 5000 || got.CacheWrite5m != 3000 || got.CacheWrite1h != 2000 || got.SearchRequests != 2 || got.OutputTokens != 4 {
		t.Fatal(got)
	}
}

func TestUsageSettlementPriceRegression(t *testing.T) {
	book, err := pricing.Retail(domain.Model{BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000, CacheWriteMicroPer1M: 2_000_000, CacheReadMicroPer1M: 100_000})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, record string
		want         int64
	}{
		{"write_only", `{"usage":{"input_tokens":0,"cache_creation_input_tokens":5000,"output_tokens":20}}`, 10020},
		{"read_only", `{"usage":{"input_tokens":0,"cache_read_input_tokens":5000,"output_tokens":20}}`, 520},
		{"ordinary", `{"usage":{"input_tokens":5000,"output_tokens":20}}`, 5020},
		{"explicit_zero", `{"usage":{"input_tokens":0,"output_tokens":0}}`, 0},
		{"missing", `{}`, 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := FinalizeUsage(decodeUsage(t, domain.ProtocolAnthropic, tc.record), 5000, "", "", "")
			q, err := book.RetailQuote(pricing.TokenUsage(u.InputTokens, u.OutputTokens, u.CachedInputTokens, u.CacheWriteTokens, u.ReasoningTokens))
			if err != nil || q.Total != tc.want {
				t.Fatalf("got %d want %d: %v", q.Total, tc.want, err)
			}
			if u.EstimatedInput != (tc.name == "missing") {
				t.Fatalf("unexpected estimate: %+v", u)
			}
		})
	}
}
