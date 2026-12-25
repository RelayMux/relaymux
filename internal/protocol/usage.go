package protocol

import (
	"encoding/json"
	"math"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ledger"
)

// Usage exposes disjoint billable quantities. Keep the original totals until the
// last frame because a provider can send the breakdown separately.
type Usage struct {
	CacheWrite5m, CacheWrite1h, SearchRequests           int64
	InputTokens, OutputTokens                            int64
	CachedInputTokens, CacheWriteTokens, ReasoningTokens int64
	Observed                                             bool
	EstimatedInput, EstimatedOutput, EstimatedReasoning  bool
	raw                                                  usageCounts
}

type count struct {
	value   int64
	present bool
}

type usageCounts struct {
	shortWrite, longWrite, searches           count
	proto                                     domain.ProtocolType
	input, output, cached, written, reasoning count
	uncached                                  count
}

func tokenCount(v any) count {
	var n int64
	switch x := v.(type) {
	case float64:
		if x < 0 || x >= 1<<63 || x != math.Trunc(x) {
			return count{}
		}
		n = int64(x)
	case int:
		n = int64(x)
	case int64:
		n = x
	case json.Number:
		var err error
		if n, err = x.Int64(); err != nil {
			return count{}
		}
	default:
		return count{}
	}
	if n < 0 {
		return count{}
	}
	return count{value: n, present: true}
}

func (c *count) overlay(next count) {
	if next.present {
		*c = next
	}
}

// Merge applies cumulative counters. Omitted fields keep their prior values,
// including a previously reported zero.
func (u *Usage) Merge(next Usage) {
	if !next.Observed {
		return
	}
	r := &u.raw
	r.proto = next.raw.proto
	r.input.overlay(next.raw.input)
	r.output.overlay(next.raw.output)
	r.cached.overlay(next.raw.cached)
	r.uncached.overlay(next.raw.uncached)
	r.written.overlay(next.raw.written)
	r.shortWrite.overlay(next.raw.shortWrite)
	r.longWrite.overlay(next.raw.longWrite)
	r.searches.overlay(next.raw.searches)
	r.reasoning.overlay(next.raw.reasoning)
	*u = r.normalized()
}

func (r usageCounts) normalized() Usage {
	u := Usage{raw: r, Observed: r.input.present || r.output.present || r.cached.present || r.uncached.present || r.written.present || r.reasoning.present || r.shortWrite.present || r.longWrite.present || r.searches.present,
		InputTokens: r.input.value, OutputTokens: r.output.value, CachedInputTokens: r.cached.value,
		CacheWriteTokens: r.written.value, ReasoningTokens: r.reasoning.value}
	u.CacheWrite5m, u.CacheWrite1h, u.SearchRequests = r.shortWrite.value, r.longWrite.value, r.searches.value
	if !r.written.present && u.CacheWrite5m <= math.MaxInt64-u.CacheWrite1h {
		u.CacheWriteTokens = u.CacheWrite5m + u.CacheWrite1h
	}
	// Anthropic reports new input separately from cache reads and writes.
	if r.proto != domain.ProtocolAnthropic && r.proto != protocolBedrockConverse {
		if !r.cached.present && r.uncached.present && r.input.present {
			u.CachedInputTokens = max(0, r.input.value-r.uncached.value)
		}
		u.InputTokens = max(0, u.InputTokens-u.CachedInputTokens)
		if !r.input.present && r.uncached.present {
			u.InputTokens = r.uncached.value
		}
	}
	if r.proto == domain.ProtocolOpenAIChat || r.proto == domain.ProtocolOpenAIResponses || r.proto == protocolBedrockConverse {
		u.OutputTokens = max(0, u.OutputTokens-u.ReasoningTokens)
	}
	return u
}

func ExtractUsageFromMap(proto domain.ProtocolType, obj map[string]any) Usage {
	r := usageCounts{proto: proto}
	fields, _ := obj["usage"].(map[string]any)
	switch proto {
	case protocolBedrockConverse:
		r.input = tokenCount(fields["inputTokens"])
		r.output = tokenCount(fields["outputTokens"])
		r.cached = tokenCount(fields["cacheReadInputTokens"])
		r.written = tokenCount(fields["cacheWriteInputTokens"])
		r.reasoning = tokenCount(fields["reasoningTokens"])
		if details, ok := fields["cacheDetails"].([]any); ok {
			for _, raw := range details {
				row, _ := raw.(map[string]any)
				switch strField(row["ttl"]) {
				case "5m":
					r.shortWrite = tokenCount(row["inputTokens"])
				case "1h":
					r.longWrite = tokenCount(row["inputTokens"])
				}
			}
		}
	case domain.ProtocolOpenAIChat, domain.ProtocolOpenAIResponses:
		input, output := "prompt_tokens", "completion_tokens"
		if proto == domain.ProtocolOpenAIResponses {
			input, output = "input_tokens", "output_tokens"
		}
		inDetails, _ := fields[input+"_details"].(map[string]any)
		outDetails, _ := fields[output+"_details"].(map[string]any)
		r.input = tokenCount(fields[input])
		r.output = tokenCount(fields[output])
		r.cached = tokenCount(inDetails["cached_tokens"])
		if proto == domain.ProtocolOpenAIChat {
			if !r.cached.present {
				r.cached = tokenCount(fields["prompt_cache_hit_tokens"])
			}
			r.uncached = tokenCount(fields["prompt_cache_miss_tokens"])
		}
		r.reasoning = tokenCount(outDetails["reasoning_tokens"])
	case domain.ProtocolAnthropic:
		if fields == nil {
			msg, _ := obj["message"].(map[string]any)
			fields, _ = msg["usage"].(map[string]any)
		}
		r.input = tokenCount(fields["input_tokens"])
		r.output = tokenCount(fields["output_tokens"])
		if metrics, ok := obj["amazon-bedrock-invocationMetrics"].(map[string]any); ok {
			if !r.input.present {
				r.input = tokenCount(metrics["inputTokenCount"])
			}
			if !r.output.present {
				r.output = tokenCount(metrics["outputTokenCount"])
			}
		}
		r.cached = tokenCount(fields["cache_read_input_tokens"])
		r.written = tokenCount(fields["cache_creation_input_tokens"])
		cache, _ := fields["cache_creation"].(map[string]any)
		r.shortWrite = tokenCount(cache["ephemeral_5m_input_tokens"])
		r.longWrite = tokenCount(cache["ephemeral_1h_input_tokens"])
		tools, _ := fields["server_tool_use"].(map[string]any)
		r.searches = tokenCount(tools["web_search_requests"])
	case domain.ProtocolGemini:
		fields, _ = obj["usageMetadata"].(map[string]any)
		r.input = tokenCount(fields["promptTokenCount"])
		r.output = tokenCount(fields["candidatesTokenCount"])
		r.cached = tokenCount(fields["cachedContentTokenCount"])
		r.reasoning = tokenCount(fields["thoughtsTokenCount"])
	}
	u := r.normalized()
	if proto == domain.ProtocolOpenAIResponses {
		if failure, ok := obj["error"].(map[string]any); ok {
			u.Merge(ExtractUsageFromMap(proto, failure))
		}
		if response, ok := obj["response"].(map[string]any); ok {
			u.Merge(ExtractUsageFromMap(proto, response))
		}
	}
	return u
}

// FinalizeUsage estimates only missing counters. OpenAI and Anthropic output
// totals already cover thinking. Gemini reports thoughts separately.
func FinalizeUsage(u Usage, estimatedInput int64, emittedText, emittedThinking, emittedToolArgs string) Usage {
	if !u.raw.input.present && !u.raw.uncached.present {
		remaining := max(0, estimatedInput-u.CachedInputTokens)
		u.InputTokens = max(0, remaining-u.CacheWriteTokens)
		u.EstimatedInput = true
	}
	if !u.raw.output.present && (emittedText != "" || emittedToolArgs != "") {
		u.OutputTokens = ledger.EstimateTextTokens(emittedText + emittedToolArgs)
		u.EstimatedOutput = true
	}
	if !u.raw.reasoning.present && (!u.raw.output.present || u.raw.proto == domain.ProtocolGemini) && emittedThinking != "" {
		u.ReasoningTokens = ledger.EstimateTextTokens(emittedThinking)
		u.EstimatedReasoning = true
	}
	return u
}

func (u Usage) EstimatedFields() []string {
	fields := []string{}
	if u.EstimatedInput {
		fields = append(fields, "input_tokens")
	}
	if u.EstimatedOutput {
		fields = append(fields, "output_tokens")
	}
	if u.EstimatedReasoning {
		fields = append(fields, "reasoning_tokens")
	}
	return fields
}
