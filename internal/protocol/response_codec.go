package protocol

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// RestoreModelAndExtractUsage rewrites upstream model identifiers back to canonicalModel
// for same-protocol non-streaming JSON responses and extracts normalized Usage.
func RestoreModelAndExtractUsage(proto domain.ProtocolType, raw []byte, canonicalModel string, session OutboundSession) ([]byte, Usage, error) {
	var obj map[string]any
	if err := decodeResponseObject(proto, raw, &obj); err != nil {
		return raw, Usage{}, nil
	}
	usage := ExtractUsageFromMap(proto, obj)
	session.restoreEcho(obj)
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
	if err := decodeResponseObject(proto, raw, &obj); err != nil {
		return CanonicalResponse{}, fmt.Errorf("decode upstream response json: %w", err)
	}
	usage := ExtractUsageFromMap(proto, obj)
	stop, failed := "stop", false
	if proto == domain.ProtocolOpenAIResponses {
		stop, failed = responsesOutcome(responsesTerminalKind("", obj), obj)
		if response, ok := obj["response"].(map[string]any); ok {
			obj = response
		}
	}
	resp := CanonicalResponse{
		ID:         strField(obj["id"]),
		Model:      strField(obj["model"]),
		Usage:      usage,
		StopReason: stop,
		Failed:     failed,
	}

	switch proto {
	case protocolBedrockConverse:
		return bedrockResponse(obj, resp)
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
				case "reasoning":
					for _, text := range extractResponsesReasoningTexts(om) {
						resp.Parts = append(resp.Parts, CanonicalPart{Type: "thinking", Text: text})
					}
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
					if resp.StopReason == "stop" && !resp.Failed {
						resp.StopReason = "tool_calls"
					}
					resp.Parts = append(resp.Parts, CanonicalPart{
						Type:       "tool_call",
						ToolCallID: responsesCallID(om),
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
		resp.ID = strField(obj["responseId"])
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
								id := strField(fc["id"])
								if id == "" {
									if resp.ID == "" {
										resp.ID = "rmx_" + rand.Text()
									}
									id = fmt.Sprintf("call_%s_%d", resp.ID, len(resp.Parts))
								}
								resp.StopReason = "tool_calls"
								resp.Parts = append(resp.Parts, CanonicalPart{
									Type:       "tool_call",
									ToolCallID: id,
									ToolName:   strField(fc["name"]),
									Arguments:  geminiArguments(fc),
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
	if resp.Failed {
		payload := responsesFailurePayload(clientProto)
		if clientProto == domain.ProtocolOpenAIResponses {
			payload["id"], payload["model"], payload["object"] = id, model, "response"
			payload["status"], payload["output"], payload["usage"] = "failed", []any{}, responsesUsage(resp.Usage)
		}
		return json.Marshal(payload)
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
			output = append(output, responsesMessageItem("msg_"+id+"_0", "completed",
				[]any{responsesTextPart(strings.Join(texts, ""))}))
		}
		for _, tc := range toolCalls {
			index := len(output)
			callID := tc.ToolCallID
			if callID == "" {
				callID = fmt.Sprintf("call_%s_%d", id, index)
			}
			output = append(output, responsesFunctionItem(fmt.Sprintf("fc_%s_%d", id, index),
				"completed", callID, tc.ToolName, tc.Arguments))
		}
		payload := map[string]any{
			"id":     id,
			"object": "response",
			"status": "completed",
			"model":  model,
			"output": output,
			"usage":  responsesUsage(resp.Usage),
		}
		if reason := responsesIncompleteReason(resp.StopReason); reason != "" {
			payload["status"] = "incomplete"
			payload["incomplete_details"] = map[string]any{"reason": reason}
		}
		return json.Marshal(payload)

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
		return json.Marshal(map[string]any{
			"id":          id,
			"type":        "message",
			"role":        "assistant",
			"model":       model,
			"content":     blocks,
			"stop_reason": anthropicStopReason(resp.StopReason),
			"usage": map[string]any{
				"input_tokens":                resp.Usage.InputTokens,
				"output_tokens":               resp.Usage.OutputTokens + resp.Usage.ReasoningTokens,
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
				parts = append(parts, map[string]any{
					"functionCall": geminiFunctionCall(p.ToolCallID, p.ToolName, p.Arguments),
				})
			}
		}
		return json.Marshal(map[string]any{
			"modelVersion": model,
			"candidates": []map[string]any{{
				"index":        0,
				"finishReason": geminiStopReason(resp.StopReason),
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

func extractResponsesReasoningTexts(om map[string]any) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(s string) {
		if s == "" {
			return
		}
		if _, dup := seen[s]; dup {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	collect := func(v any) {
		switch items := v.(type) {
		case string:
			add(items)
		case []any:
			for _, raw := range items {
				switch item := raw.(type) {
				case string:
					add(item)
				case map[string]any:
					add(strField(item["text"]))
				}
			}
		}
	}
	collect(om["summary"])
	collect(om["content"])
	if len(out) == 0 {
		add(strField(om["text"]))
	}
	return out
}

func normalizeStopReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tool_calls", "tool_use":
		return "tool_calls"
	case "length", "max_tokens", "max_output_tokens":
		return "length"
	case "content_filter", "safety", "recitation", "refusal":
		return "content_filter"
	default:
		return "stop"
	}
}
