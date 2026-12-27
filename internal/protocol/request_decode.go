package protocol

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// DecodeRequest parses any of the 4 supported client request protocols into CanonicalRequest.
func DecodeRequest(proto domain.ProtocolType, raw []byte, pathModel string, pathStream bool) (CanonicalRequest, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return CanonicalRequest{}, fmt.Errorf("invalid json payload: %w", err)
	}

	req := CanonicalRequest{
		Model:          strings.TrimSpace(strField(m["model"])),
		Stream:         boolField(m["stream"]) || pathStream,
		PromptCacheKey: strings.TrimSpace(strField(m["prompt_cache_key"])),
		RawBodyMap:     m,
		SourceProtocol: proto,
	}
	if req.Model == "" {
		req.Model = strings.TrimSpace(pathModel)
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		req.MetadataUserID = strings.TrimSpace(strField(meta["user_id"]))
	}
	if t, ok := floatPtr(m["temperature"]); ok {
		req.Temperature = t
	}
	if tp, ok := floatPtr(m["top_p"]); ok {
		req.TopP = tp
	}

	var err error
	switch proto {
	case domain.ProtocolOpenAIChat:
		err = decodeOpenAIChatRequest(m, &req)
	case domain.ProtocolOpenAIResponses:
		err = decodeOpenAIResponsesRequest(m, &req)
	case domain.ProtocolAnthropic:
		err = decodeAnthropicRequest(m, &req)
	case domain.ProtocolGemini:
		err = decodeGeminiRequest(m, &req)
	default:
		return CanonicalRequest{}, fmt.Errorf("%w: %s", domain.ErrUnsupportedProtocol, proto)
	}
	return req, err
}

func decodeOpenAIChatRequest(m map[string]any, req *CanonicalRequest) error {
	req.MaxTokens = firstPosInt64(m["max_completion_tokens"], m["max_tokens"])
	req.Reasoning = decodeOpenAIChatReasoning(m)
	if msgs, ok := m["messages"].([]any); ok {
		for _, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(strField(mm["role"]))
			if role == "tool" {
				txt, images, hasNative, err := decodeOpenAIToolOutput(mm["content"], domain.ProtocolOpenAIChat)
				if err != nil {
					return err
				}
				if hasNative {
					images = append(images, CanonicalPart{Type: "native_media"})
				}
				req.Messages = append(req.Messages, CanonicalMessage{
					Role: "tool",
					Parts: []CanonicalPart{{
						Type:       "tool_result",
						ToolCallID: strField(mm["tool_call_id"]),
						Text:       txt,
						ToolImages: images,
					}},
				})
				continue
			}
			parts, err := decodeOpenAIContent(mm["content"], domain.ProtocolOpenAIChat)
			if err != nil {
				return err
			}
			if role != "user" && hasImage(parts) {
				return unsupportedImage()
			}
			if role == "system" || role == "developer" {
				txt := extractTextContent(mm["content"])
				if txt != "" {
					if req.System != "" {
						req.System += "\n"
					}
					req.System += txt
				}
				continue
			}
			if tcs, ok := mm["tool_calls"].([]any); ok {
				for _, tcRaw := range tcs {
					tc, ok := tcRaw.(map[string]any)
					if !ok {
						continue
					}
					fn, _ := tc["function"].(map[string]any)
					parts = append(parts, CanonicalPart{
						Type:       "tool_call",
						ToolCallID: strField(tc["id"]),
						ToolName:   strField(fn["name"]),
						Arguments:  strField(fn["arguments"]),
					})
				}
			}
			req.Messages = append(req.Messages, CanonicalMessage{Role: role, Parts: parts})
		}
	}
	decodeOpenAITools(m["tools"], req)
	return nil
}

func decodeOpenAIResponsesRequest(m map[string]any, req *CanonicalRequest) error {
	req.MaxTokens = firstPosInt64(m["max_output_tokens"], m["max_tokens"])
	req.Reasoning = decodeOpenAIResponsesReasoning(m)
	req.System = strField(m["instructions"])
	switch inp := m["input"].(type) {
	case string:
		req.Messages = append(req.Messages, CanonicalMessage{
			Role:  "user",
			Parts: []CanonicalPart{{Type: "text", Text: inp}},
		})
	case []any:
		for _, item := range inp {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch strField(mm["type"]) {
			case "function_call":
				call := CanonicalPart{Type: "tool_call", ToolCallID: responsesCallID(mm), ToolName: strField(mm["name"]), Arguments: strField(mm["arguments"])}
				if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "assistant" {
					req.Messages[n-1].Parts = append(req.Messages[n-1].Parts, call)
				} else {
					req.Messages = append(req.Messages, CanonicalMessage{Role: "assistant", Parts: []CanonicalPart{call}})
				}
				continue
			case "function_call_output":
				txt, images, hasNative, err := decodeOpenAIToolOutput(mm["output"], domain.ProtocolOpenAIResponses)
				if err != nil {
					return err
				}
				if hasNative {
					images = append(images, CanonicalPart{Type: "native_media"})
				}
				req.Messages = append(req.Messages, CanonicalMessage{Role: "tool", Parts: []CanonicalPart{{
					Type: "tool_result", ToolCallID: strField(mm["call_id"]), Text: txt, ToolImages: images,
				}}})
				continue
			case "reasoning":
				continue
			}
			role := strings.ToLower(strField(mm["role"]))
			if role == "" {
				continue
			}
			parts, err := decodeOpenAIContent(mm["content"], domain.ProtocolOpenAIResponses)
			if err != nil {
				return err
			}
			if len(parts) == 0 && strField(mm["text"]) != "" {
				parts = []CanonicalPart{{Type: "text", Text: strField(mm["text"])}}
			}
			if role == "system" || role == "developer" {
				if hasImage(parts) {
					return unsupportedImage()
				}
				for _, p := range parts {
					if p.Type == "text" && p.Text != "" {
						if req.System != "" {
							req.System += "\n"
						}
						req.System += p.Text
					}
				}
			} else if len(parts) > 0 {
				if n := len(req.Messages); role == "assistant" && n > 0 && req.Messages[n-1].Role == role {
					req.Messages[n-1].Parts = append(req.Messages[n-1].Parts, parts...)
				} else {
					req.Messages = append(req.Messages, CanonicalMessage{Role: role, Parts: parts})
				}
			}
		}
	}
	decodeOpenAITools(m["tools"], req)
	return nil
}

func responsesCallID(item map[string]any) string {
	if id := strField(item["call_id"]); id != "" {
		return id
	}
	return strField(item["id"])
}

func decodeAnthropicRequest(m map[string]any, req *CanonicalRequest) error {
	req.MaxTokens = firstPosInt64(m["max_tokens"])
	req.Reasoning = decodeAnthropicReasoning(m)
	req.System = extractTextContent(m["system"])
	if msgs, ok := m["messages"].([]any); ok {
		for _, item := range msgs {
			mm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(strField(mm["role"]))
			var parts []CanonicalPart
			switch c := mm["content"].(type) {
			case string:
				parts = append(parts, CanonicalPart{Type: "text", Text: c})
			case []any:
				for _, blkRaw := range c {
					blk, ok := blkRaw.(map[string]any)
					if !ok {
						continue
					}
					switch strField(blk["type"]) {
					case "text":
						parts = append(parts, CanonicalPart{Type: "text", Text: strField(blk["text"])})
					case "image":
						image, err := anthropicImage(blk)
						if err != nil {
							return err
						}
						parts = append(parts, image)
					case "thinking":
						parts = append(parts, CanonicalPart{Type: "thinking", Text: strField(blk["thinking"]), Signature: strField(blk["signature"])})
					case "tool_use":
						argsB, _ := json.Marshal(blk["input"])
						parts = append(parts, CanonicalPart{
							Type:       "tool_call",
							ToolCallID: strField(blk["id"]),
							ToolName:   strField(blk["name"]),
							Arguments:  string(argsB),
						})
					case "tool_result":
						var toolImages []CanonicalPart
						if nested, ok := blk["content"].([]any); ok {
							for _, item := range nested {
								block, _ := item.(map[string]any)
								if strField(block["type"]) == "image" {
									img, err := anthropicImage(block)
									if err != nil {
										return err
									}
									toolImages = append(toolImages, img)
								}
							}
						}
						parts = append(parts, CanonicalPart{
							Type:        "tool_result",
							ToolCallID:  strField(blk["tool_use_id"]),
							Text:        extractTextContent(blk["content"]),
							ToolIsError: boolField(blk["is_error"]),
							ToolImages:  toolImages,
						})
					}
				}
			}
			req.Messages = append(req.Messages, CanonicalMessage{Role: role, Parts: parts})
		}
	}
	if tools, ok := m["tools"].([]any); ok {
		for _, tRaw := range tools {
			tm, ok := tRaw.(map[string]any)
			if !ok {
				continue
			}
			req.Tools = append(req.Tools, CanonicalTool{
				Name:        strField(tm["name"]),
				Description: strField(tm["description"]),
				Parameters:  tm["input_schema"],
			})
		}
	}
	return nil
}

func decodeGeminiRequest(m map[string]any, req *CanonicalRequest) error {
	if gc, ok := m["generationConfig"].(map[string]any); ok {
		req.MaxTokens = firstPosInt64(gc["maxOutputTokens"])
		req.Reasoning = decodeGeminiReasoning(gc)
		if t, ok := floatPtr(gc["temperature"]); ok {
			req.Temperature = t
		}
		if tp, ok := floatPtr(gc["topP"]); ok {
			req.TopP = tp
		}
	}
	if si, ok := m["systemInstruction"].(map[string]any); ok {
		if parts, ok := si["parts"].([]any); ok {
			for _, raw := range parts {
				part, _ := raw.(map[string]any)
				if _, found, err := geminiMedia(part); err != nil {
					return err
				} else if found {
					return unsupportedImage()
				}
			}
		}
		req.System = extractGeminiPartsText(si["parts"])
	}
	callCount := 0
	pending := make(map[string][]string)
	if contents, ok := m["contents"].([]any); ok {
		for _, cRaw := range contents {
			cm, ok := cRaw.(map[string]any)
			if !ok {
				continue
			}
			role := strings.ToLower(strField(cm["role"]))
			if role == "model" {
				role = "assistant"
			}
			if role == "" {
				role = "user"
			}
			var parts []CanonicalPart
			if pList, ok := cm["parts"].([]any); ok {
				for _, pRaw := range pList {
					pm, ok := pRaw.(map[string]any)
					if !ok {
						continue
					}
					image, found, err := geminiMedia(pm)
					if err != nil {
						return err
					}
					if found {
						parts = append(parts, image)
						continue
					}
					if txt := strField(pm["text"]); txt != "" {
						if boolField(pm["thought"]) {
							parts = append(parts, CanonicalPart{Type: "thinking", Text: txt})
						} else {
							parts = append(parts, CanonicalPart{Type: "text", Text: txt})
						}
					}
					if fc, ok := pm["functionCall"].(map[string]any); ok {
						name, id := strField(fc["name"]), strField(fc["id"])
						if id == "" {
							id = fmt.Sprintf("call_gemini_%d", callCount)
						}
						callCount++
						pending[name] = append(pending[name], id)
						parts = append(parts, CanonicalPart{
							Type:       "tool_call",
							ToolName:   name,
							ToolCallID: id,
							Arguments:  geminiArguments(fc),
						})
					}
					if fr, ok := pm["functionResponse"].(map[string]any); ok {
						name, id := strField(fr["name"]), strField(fr["id"])
						ids := pending[name]
						index := slices.Index(ids, id)
						if id == "" && len(ids) > 0 {
							id, index = ids[0], 0
						}
						if index >= 0 {
							pending[name] = slices.Delete(ids, index, index+1)
						}
						result, _ := json.Marshal(fr["response"])
						parts = append(parts, CanonicalPart{
							Type: "tool_result", ToolCallID: id, ToolName: name, Text: string(result),
						})
					}
				}
			}
			req.Messages = append(req.Messages, CanonicalMessage{Role: role, Parts: parts})
		}
	}
	if groups, ok := m["tools"].([]any); ok {
		for _, raw := range groups {
			group, _ := raw.(map[string]any)
			declarations, _ := group["functionDeclarations"].([]any)
			for _, declaration := range declarations {
				fn, _ := declaration.(map[string]any)
				if name := strField(fn["name"]); name != "" {
					params := fn["parameters"]
					if params == nil {
						params = fn["parametersJsonSchema"]
					}
					req.Tools = append(req.Tools, CanonicalTool{
						Name: name, Description: strField(fn["description"]), Parameters: params,
					})
				}
			}
		}
	}
	return nil
}

func geminiArguments(call map[string]any) string {
	if args := call["args"]; args != nil {
		raw, _ := json.Marshal(args)
		return string(raw)
	}
	return "{}"
}

func decodeOpenAITools(raw any, req *CanonicalRequest) {
	tools, ok := raw.([]any)
	if !ok {
		return
	}
	for _, tRaw := range tools {
		tm, ok := tRaw.(map[string]any)
		if !ok {
			continue
		}
		if fn, ok := tm["function"].(map[string]any); ok {
			req.Tools = append(req.Tools, CanonicalTool{
				Name:        strField(fn["name"]),
				Description: strField(fn["description"]),
				Parameters:  fn["parameters"],
			})
		} else if name := strField(tm["name"]); name != "" {
			req.Tools = append(req.Tools, CanonicalTool{
				Name:        name,
				Description: strField(tm["description"]),
				Parameters:  tm["parameters"],
			})
		}
	}
}

func strField(v any) string {
	s, _ := v.(string)
	return s
}

func boolField(v any) bool {
	b, _ := v.(bool)
	return b
}

func int64Field(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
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

func firstPosInt64(vals ...any) int64 {
	for _, v := range vals {
		if n := int64Field(v); n > 0 {
			return n
		}
	}
	return 0
}

func floatPtr(v any) (*float64, bool) {
	if f, ok := v.(float64); ok {
		return &f, true
	}
	return nil, false
}

func extractTextContent(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			switch m := item.(type) {
			case string:
				parts = append(parts, m)
			case map[string]any:
				if txt := strField(m["text"]); txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func extractGeminiPartsText(v any) string {
	items, ok := v.([]any)
	if !ok {
		return ""
	}
	var out []string
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if txt := strField(m["text"]); txt != "" {
				out = append(out, txt)
			}
		}
	}
	return strings.Join(out, "\n")
}
