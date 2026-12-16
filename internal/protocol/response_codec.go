package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ExtractUsageFromMap extracts normalized, non-overlapping billable token usage from a protocol JSON object.
func ExtractUsageFromMap(proto domain.ProtocolType, obj map[string]any) Usage {
	if len(obj) == 0 {
		return Usage{}
	}
	switch proto {
	case domain.ProtocolOpenAIChat:
		u, ok := obj["usage"].(map[string]any)
		if !ok || len(u) == 0 {
			return Usage{}
		}
		prompt := int64Field(u["prompt_tokens"])
		comp := int64Field(u["completion_tokens"])
		var cached, reasoning int64
		if pd, ok := u["prompt_tokens_details"].(map[string]any); ok {
			cached = int64Field(pd["cached_tokens"])
		}
		if cd, ok := u["completion_tokens_details"].(map[string]any); ok {
			reasoning = int64Field(cd["reasoning_tokens"])
		}
		uncached := prompt - cached
		if uncached < 0 {
			uncached = 0
		}
		plainOut := comp - reasoning
		if plainOut < 0 {
			plainOut = 0
		}
		return Usage{
			InputTokens:       uncached,
			OutputTokens:      plainOut,
			CachedInputTokens: cached,
			ReasoningTokens:   reasoning,
			Observed:          true,
		}

	case domain.ProtocolOpenAIResponses:
		u, ok := obj["usage"].(map[string]any)
		if !ok {
			if respObj, ok2 := obj["response"].(map[string]any); ok2 {
				u, ok = respObj["usage"].(map[string]any)
			}
		}
		if !ok || len(u) == 0 {
			return Usage{}
		}
		inp := int64Field(u["input_tokens"])
		outp := int64Field(u["output_tokens"])
		var cached, reasoning int64
		if id, ok := u["input_tokens_details"].(map[string]any); ok {
			cached = int64Field(id["cached_tokens"])
		}
		if od, ok := u["output_tokens_details"].(map[string]any); ok {
			reasoning = int64Field(od["reasoning_tokens"])
		}
		uncached := inp - cached
		if uncached < 0 {
			uncached = 0
		}
		plainOut := outp - reasoning
		if plainOut < 0 {
			plainOut = 0
		}
		return Usage{
			InputTokens:       uncached,
			OutputTokens:      plainOut,
			CachedInputTokens: cached,
			ReasoningTokens:   reasoning,
			Observed:          true,
		}

	case domain.ProtocolAnthropic:
		// Anthropic usage appears either at top-level ("usage") or nested under "message.usage".
		// Crucially, Anthropic's input_tokens EXCLUDES cache_read_input_tokens and cache_creation_input_tokens.
		u, ok := obj["usage"].(map[string]any)
		if !ok {
			if msg, ok2 := obj["message"].(map[string]any); ok2 {
				u, ok = msg["usage"].(map[string]any)
			}
		}
		if !ok || len(u) == 0 {
			return Usage{}
		}
		return Usage{
			InputTokens:       int64Field(u["input_tokens"]),
			OutputTokens:      int64Field(u["output_tokens"]),
			CachedInputTokens: int64Field(u["cache_read_input_tokens"]),
			CacheWriteTokens:  int64Field(u["cache_creation_input_tokens"]),
			Observed:          true,
		}

	case domain.ProtocolGemini:
		u, ok := obj["usageMetadata"].(map[string]any)
		if !ok || len(u) == 0 {
			return Usage{}
		}
		prompt := int64Field(u["promptTokenCount"])
		cached := int64Field(u["cachedContentTokenCount"])
		candOut := int64Field(u["candidatesTokenCount"])
		thoughts := int64Field(u["thoughtsTokenCount"])
		uncached := prompt - cached
		if uncached < 0 {
			uncached = 0
		}
		return Usage{
			InputTokens:       uncached,
			OutputTokens:      candOut,
			CachedInputTokens: cached,
			ReasoningTokens:   thoughts,
			Observed:          true,
		}
	}
	return Usage{}
}

// RestoreModelAndExtractUsage rewrites upstream model identifiers back to canonicalModel
// for same-protocol non-streaming JSON responses and extracts normalized Usage.
func RestoreModelAndExtractUsage(proto domain.ProtocolType, raw []byte, canonicalModel string) ([]byte, Usage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw, Usage{}, nil
	}
	usage := ExtractUsageFromMap(proto, obj)
	if canonicalModel != "" {
		if _, has := obj["model"]; has {
			obj["model"] = canonicalModel
		}
		if _, has := obj["modelVersion"]; has {
			obj["modelVersion"] = canonicalModel
		}
		if respObj, ok := obj["response"].(map[string]any); ok {
			if _, has := respObj["model"]; has {
				respObj["model"] = canonicalModel
			}
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return raw, usage, err
	}
	return out, usage, nil
}

// DecodeResponse converts any of the 4 southbound JSON responses into CanonicalResponse.
func DecodeResponse(proto domain.ProtocolType, raw []byte) (CanonicalResponse, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return CanonicalResponse{}, fmt.Errorf("decode upstream response json: %w", err)
	}
	resp := CanonicalResponse{
		ID:         strField(obj["id"]),
		Model:      strField(obj["model"]),
		Usage:      ExtractUsageFromMap(proto, obj),
		StopReason: "stop",
	}

	switch proto {
	case domain.ProtocolOpenAIChat:
		if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
			if c0, ok := choices[0].(map[string]any); ok {
				resp.StopReason = normalizeStopReason(strField(c0["finish_reason"]))
				if msg, ok := c0["message"].(map[string]any); ok {
					if rc := strField(msg["reasoning_content"]); rc != "" {
						resp.Parts = append(resp.Parts, CanonicalPart{Type: "thinking", Text: rc})
					}
					if content := strField(msg["content"]); content != "" {
						resp.Parts = append(resp.Parts, CanonicalPart{Type: "text", Text: content})
					}
					if tcs, ok := msg["tool_calls"].([]any); ok {
						for _, tcRaw := range tcs {
							tc, ok := tcRaw.(map[string]any)
							if !ok {
								continue
							}
							fn, _ := tc["function"].(map[string]any)
							resp.Parts = append(resp.Parts, CanonicalPart{
								Type:       "tool_call",
								ToolCallID: strField(tc["id"]),
								ToolName:   strField(fn["name"]),
								Arguments:  strField(fn["arguments"]),
							})
						}
					}
				}
			}
		}

	case domain.ProtocolOpenAIResponses:
		if outputs, ok := obj["output"].([]any); ok {
			for _, oRaw := range outputs {
				om, ok := oRaw.(map[string]any)
				if !ok {
					continue
				}
				switch strField(om["type"]) {
				case "message":
					if content, ok := om["content"].([]any); ok {
						for _, cRaw := range content {
							cm, ok := cRaw.(map[string]any)
							if ok && strField(cm["text"]) != "" {
								resp.Parts = append(resp.Parts, CanonicalPart{Type: "text", Text: strField(cm["text"])})
							}
						}
					}
				case "function_call":
					resp.StopReason = "tool_calls"
					resp.Parts = append(resp.Parts, CanonicalPart{
						Type:       "tool_call",
						ToolCallID: strField(om["call_id"]),
						ToolName:   strField(om["name"]),
						Arguments:  strField(om["arguments"]),
					})
				}
			}
		}

	case domain.ProtocolAnthropic:
		resp.StopReason = normalizeStopReason(strField(obj["stop_reason"]))
		if blocks, ok := obj["content"].([]any); ok {
			for _, bRaw := range blocks {
				bm, ok := bRaw.(map[string]any)
				if !ok {
					continue
				}
				switch strField(bm["type"]) {
				case "text":
					resp.Parts = append(resp.Parts, CanonicalPart{Type: "text", Text: strField(bm["text"])})
				case "thinking":
					resp.Parts = append(resp.Parts, CanonicalPart{Type: "thinking", Text: strField(bm["thinking"]), Signature: strField(bm["signature"])})
				case "tool_use":
					argsB, _ := json.Marshal(bm["input"])
					resp.Parts = append(resp.Parts, CanonicalPart{
						Type:       "tool_call",
						ToolCallID: strField(bm["id"]),
						ToolName:   strField(bm["name"]),
						Arguments:  string(argsB),
					})
				}
			}
		}

	case domain.ProtocolGemini:
		resp.Model = strField(obj["modelVersion"])
		if cands, ok := obj["candidates"].([]any); ok && len(cands) > 0 {
			if c0, ok := cands[0].(map[string]any); ok {
				resp.StopReason = normalizeStopReason(strField(c0["finishReason"]))
				if content, ok := c0["content"].(map[string]any); ok {
					if parts, ok := content["parts"].([]any); ok {
						for _, pRaw := range parts {
							pm, ok := pRaw.(map[string]any)
							if !ok {
								continue
							}
							if txt := strField(pm["text"]); txt != "" {
								if boolField(pm["thought"]) {
									resp.Parts = append(resp.Parts, CanonicalPart{Type: "thinking", Text: txt})
								} else {
									resp.Parts = append(resp.Parts, CanonicalPart{Type: "text", Text: txt})
								}
							}
							if fc, ok := pm["functionCall"].(map[string]any); ok {
								argsB, _ := json.Marshal(fc["args"])
								resp.StopReason = "tool_calls"
								resp.Parts = append(resp.Parts, CanonicalPart{
									Type:       "tool_call",
									ToolCallID: "call_" + strField(fc["name"]),
									ToolName:   strField(fc["name"]),
									Arguments:  string(argsB),
								})
							}
						}
					}
				}
			}
		}
	}
	return resp, nil
}

// EncodeResponse renders CanonicalResponse into any of the 4 northbound client wire formats.
func EncodeResponse(clientProto domain.ProtocolType, resp CanonicalResponse, canonicalModel string) ([]byte, error) {
	id := resp.ID
	if id == "" {
		id = fmt.Sprintf("rmx_%d", time.Now().UnixNano())
	}
	model := canonicalModel
	if model == "" {
		model = resp.Model
	}

	var texts, thinkings []string
	var toolCalls []CanonicalPart
	for _, p := range resp.Parts {
		switch p.Type {
		case "text":
			texts = append(texts, p.Text)
		case "thinking":
			thinkings = append(thinkings, p.Text)
		case "tool_call":
			toolCalls = append(toolCalls, p)
		}
	}

	switch clientProto {
	case domain.ProtocolOpenAIChat:
		msg := map[string]any{
			"role":    "assistant",
			"content": strings.Join(texts, ""),
		}
		if len(thinkings) > 0 {
			msg["reasoning_content"] = strings.Join(thinkings, "")
		}
		if len(toolCalls) > 0 {
			tcs := make([]map[string]any, 0, len(toolCalls))
			for _, tc := range toolCalls {
				tcs = append(tcs, map[string]any{
					"id":   tc.ToolCallID,
					"type": "function",
					"function": map[string]any{
						"name":      tc.ToolName,
						"arguments": tc.Arguments,
					},
				})
			}
			msg["tool_calls"] = tcs
		}
		promptTok := resp.Usage.InputTokens + resp.Usage.CachedInputTokens
		compTok := resp.Usage.OutputTokens + resp.Usage.ReasoningTokens
		return json.Marshal(map[string]any{
			"id":      id,
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"message":       msg,
				"finish_reason": resp.StopReason,
			}},
			"usage": map[string]any{
				"prompt_tokens":     promptTok,
				"completion_tokens": compTok,
				"total_tokens":      promptTok + compTok,
				"prompt_tokens_details": map[string]any{
					"cached_tokens": resp.Usage.CachedInputTokens,
				},
				"completion_tokens_details": map[string]any{
					"reasoning_tokens": resp.Usage.ReasoningTokens,
				},
			},
		})

	case domain.ProtocolOpenAIResponses:
		output := []map[string]any{}
		if len(texts) > 0 {
			output = append(output, map[string]any{
				"type": "message",
				"role": "assistant",
				"content": []map[string]any{{
					"type": "output_text",
					"text": strings.Join(texts, ""),
				}},
			})
		}
		for _, tc := range toolCalls {
			output = append(output, map[string]any{
				"type":      "function_call",
				"call_id":   tc.ToolCallID,
				"name":      tc.ToolName,
				"arguments": tc.Arguments,
			})
		}
		inpTok := resp.Usage.InputTokens + resp.Usage.CachedInputTokens
		outTok := resp.Usage.OutputTokens + resp.Usage.ReasoningTokens
		return json.Marshal(map[string]any{
			"id":     id,
			"object": "response",
			"status": "completed",
			"model":  model,
			"output": output,
			"usage": map[string]any{
				"input_tokens":  inpTok,
				"output_tokens": outTok,
				"total_tokens":  inpTok + outTok,
				"input_tokens_details": map[string]any{
					"cached_tokens": resp.Usage.CachedInputTokens,
				},
				"output_tokens_details": map[string]any{
					"reasoning_tokens": resp.Usage.ReasoningTokens,
				},
			},
		})

	case domain.ProtocolAnthropic:
		blocks := make([]map[string]any, 0, len(resp.Parts))
		for _, p := range resp.Parts {
			switch p.Type {
			case "thinking":
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": p.Text, "signature": p.Signature})
			case "text":
				blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
			case "tool_call":
				var inp any = map[string]any{}
				if p.Arguments != "" {
					_ = json.Unmarshal([]byte(p.Arguments), &inp)
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    p.ToolCallID,
					"name":  p.ToolName,
					"input": inp,
				})
			}
		}
		stopReason := "end_turn"
		if resp.StopReason == "tool_calls" {
			stopReason = "tool_use"
		} else if resp.StopReason == "length" {
			stopReason = "max_tokens"
		}
		return json.Marshal(map[string]any{
			"id":          id,
			"type":        "message",
			"role":        "assistant",
			"model":       model,
			"content":     blocks,
			"stop_reason": stopReason,
			"usage": map[string]any{
				"input_tokens":                resp.Usage.InputTokens,
				"output_tokens":               resp.Usage.OutputTokens,
				"cache_read_input_tokens":     resp.Usage.CachedInputTokens,
				"cache_creation_input_tokens": resp.Usage.CacheWriteTokens,
			},
		})

	case domain.ProtocolGemini:
		parts := make([]map[string]any, 0, len(resp.Parts))
		for _, p := range resp.Parts {
			switch p.Type {
			case "thinking":
				parts = append(parts, map[string]any{"text": p.Text, "thought": true})
			case "text":
				parts = append(parts, map[string]any{"text": p.Text})
			case "tool_call":
				var args any = map[string]any{}
				if p.Arguments != "" {
					_ = json.Unmarshal([]byte(p.Arguments), &args)
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{"name": p.ToolName, "args": args},
				})
			}
		}
		return json.Marshal(map[string]any{
			"modelVersion": model,
			"candidates": []map[string]any{{
				"index":        0,
				"finishReason": "STOP",
				"content":      map[string]any{"role": "model", "parts": parts},
			}},
			"usageMetadata": map[string]any{
				"promptTokenCount":        resp.Usage.InputTokens + resp.Usage.CachedInputTokens,
				"cachedContentTokenCount": resp.Usage.CachedInputTokens,
				"candidatesTokenCount":    resp.Usage.OutputTokens,
				"thoughtsTokenCount":      resp.Usage.ReasoningTokens,
			},
		})
	}
	return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProtocol, clientProto)
}

func normalizeStopReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tool_calls", "tool_use":
		return "tool_calls"
	case "length", "max_tokens":
		return "length"
	default:
		return "stop"
	}
}
