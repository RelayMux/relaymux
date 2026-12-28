package protocol

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// PrepareSameProtocolBody rewrites model to upstreamModel while preserving vendor-specific fields.
// Streaming OpenAI Chat requests apply the provider's usage policy.
func PrepareSameProtocolBody(proto domain.ProtocolType, raw []byte, upstreamModel string, isStream bool, policies ...domain.StreamUsagePolicy) ([]byte, error) {
	return prepareSameProtocolBody(proto, raw, upstreamModel, isStream, streamUsagePolicy(policies), OutboundSession{}, false, domain.ReasoningDialectAuto)
}

func prepareSameProtocolBody(proto domain.ProtocolType, raw []byte, upstreamModel string, isStream bool, policy domain.StreamUsagePolicy, session OutboundSession, forceDisableReasoning bool, dialect domain.ReasoningDialect) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("invalid json request body: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("%w: expected JSON object", domain.ErrInvalidConfig)
	}
	if proto != domain.ProtocolGemini {
		m["model"] = upstreamModel
	}
	if proto == domain.ProtocolOpenAIChat {
		applyStreamUsage(m, isStream, policy)
	}
	if forceDisableReasoning {
		applyForceDisableReasoning(proto, dialect, m)
	}
	session.applyBody(m, proto)
	return json.Marshal(m)
}

// EncodeRequest encodes CanonicalRequest into any of the 4 southbound wire protocols.
func EncodeRequest(target domain.ProtocolType, req CanonicalRequest, upstreamModel string, policies ...domain.StreamUsagePolicy) ([]byte, error) {
	return encodeRequestWithDialect(target, req, upstreamModel, streamUsagePolicy(policies), domain.ReasoningDialectAuto)
}

func encodeRequestWithDialect(target domain.ProtocolType, req CanonicalRequest, upstreamModel string, policy domain.StreamUsagePolicy, dialect domain.ReasoningDialect) ([]byte, error) {
	for _, message := range req.Messages {
		for _, part := range message.Parts {
			if part.Type == "native_media" || (part.Type == "image" &&
				message.Role != "user" && target != domain.ProtocolGemini) {
				return nil, unsupportedImage()
			}
			for _, nested := range part.ToolImages {
				if nested.Type == "native_media" {
					return nil, unsupportedImage()
				}
			}
		}
	}
	switch target {
	case domain.ProtocolOpenAIChat:
		return encodeOpenAIChatRequest(req, upstreamModel, policy, dialect)
	case domain.ProtocolOpenAIResponses:
		return encodeOpenAIResponsesRequest(req, upstreamModel, dialect)
	case domain.ProtocolAnthropic:
		return encodeAnthropicRequest(req, upstreamModel, dialect)
	case domain.ProtocolGemini:
		return encodeGeminiRequest(req, dialect)
	default:
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProtocol, target)
	}
}

func encodeOpenAIChatRequest(req CanonicalRequest, upstreamModel string, policy domain.StreamUsagePolicy, dialect domain.ReasoningDialect) ([]byte, error) {
	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	var deferredUserParts []CanonicalPart
	flushDeferredUser := func() error {
		if len(deferredUserParts) == 0 {
			return nil
		}
		msg := CanonicalMessage{Role: "user", Parts: deferredUserParts}
		deferredUserParts = nil
		content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIChat, msg, joinTextParts(msg.Parts))
		if err != nil {
			return err
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": content})
		return nil
	}
	for _, m := range req.Messages {
		role := m.Role
		if role == "developer" {
			role = "system"
		}
		if len(deferredUserParts) > 0 && !hasToolResult(m.Parts) {
			if role == "user" && !hasToolCall(m.Parts) {
				deferredUserParts = appendMergedUserParts(deferredUserParts, m.Parts)
				if err := flushDeferredUser(); err != nil {
					return nil, err
				}
				continue
			}
			if err := flushDeferredUser(); err != nil {
				return nil, err
			}
		}
		if hasToolResult(m.Parts) {
			var tcs []map[string]any
			for _, p := range m.Parts {
				switch p.Type {
				case "tool_result":
					msgs = append(msgs, map[string]any{
						"role":         "tool",
						"tool_call_id": p.ToolCallID,
						"content":      toolResultText(p),
					})
				case "tool_call":
					tcs = append(tcs, map[string]any{
						"id":   p.ToolCallID,
						"type": "function",
						"function": map[string]any{
							"name":      p.ToolName,
							"arguments": p.Arguments,
						},
					})
				}
			}
			deferredUserParts = append(deferredUserParts, collectDeferredToolUserParts(m.Parts)...)
			if len(tcs) > 0 {
				if err := flushDeferredUser(); err != nil {
					return nil, err
				}
				msgs = append(msgs, map[string]any{"role": "assistant", "content": "", "tool_calls": tcs})
			}
			continue
		}
		var texts []string
		var tcs []map[string]any
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				texts = append(texts, p.Text)
			case "tool_call":
				tcs = append(tcs, map[string]any{
					"id":   p.ToolCallID,
					"type": "function",
					"function": map[string]any{
						"name":      p.ToolName,
						"arguments": p.Arguments,
					},
				})
			}
		}
		content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIChat, m, strings.Join(texts, "\n"))
		if err != nil {
			return nil, err
		}
		entry := map[string]any{"role": role, "content": content}
		if len(tcs) > 0 {
			entry["tool_calls"] = tcs
		}
		msgs = append(msgs, entry)
	}
	if err := flushDeferredUser(); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":    upstreamModel,
		"messages": msgs,
		"stream":   req.Stream,
	}
	applyStreamUsage(payload, req.Stream, policy)
	if req.MaxTokens > 0 {
		payload["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	applyOpenAIChatReasoningWithDialect(payload, req, dialect)
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  t.Parameters,
				},
			})
		}
		payload["tools"] = tools
	}
	req.session.applyBody(payload, domain.ProtocolOpenAIChat)
	return json.Marshal(payload)
}

func encodeOpenAIResponsesRequest(req CanonicalRequest, upstreamModel string, dialect domain.ReasoningDialect) ([]byte, error) {
	input := make([]map[string]any, 0, len(req.Messages))
	var deferredUserParts []CanonicalPart
	flushDeferredUser := func() error {
		if len(deferredUserParts) == 0 {
			return nil
		}
		msg := CanonicalMessage{Role: "user", Parts: deferredUserParts}
		deferredUserParts = nil
		content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIResponses, msg, joinTextParts(msg.Parts))
		if err != nil {
			return err
		}
		input = append(input, map[string]any{"role": "user", "content": content})
		return nil
	}
	for _, m := range req.Messages {
		if len(deferredUserParts) > 0 && !hasToolResult(m.Parts) {
			if m.Role == "user" && !hasToolCall(m.Parts) {
				deferredUserParts = appendMergedUserParts(deferredUserParts, m.Parts)
				if err := flushDeferredUser(); err != nil {
					return nil, err
				}
				continue
			}
			if err := flushDeferredUser(); err != nil {
				return nil, err
			}
		}
		if hasToolResult(m.Parts) {
			var toolCalls []CanonicalPart
			for _, p := range m.Parts {
				switch p.Type {
				case "tool_result":
					input = append(input, map[string]any{
						"type": "function_call_output", "call_id": p.ToolCallID, "output": toolResultText(p),
					})
				case "tool_call":
					toolCalls = append(toolCalls, p)
				}
			}
			deferredUserParts = append(deferredUserParts, collectDeferredToolUserParts(m.Parts)...)
			if len(toolCalls) > 0 {
				if err := flushDeferredUser(); err != nil {
					return nil, err
				}
				for _, p := range toolCalls {
					input = append(input, map[string]any{
						"type": "function_call", "call_id": p.ToolCallID, "name": p.ToolName, "arguments": p.Arguments,
					})
				}
			}
			continue
		}
		message := CanonicalMessage{Role: m.Role}
		if message.Role == "tool" {
			message.Role = "user"
		}
		var texts []string
		flush := func() error {
			if len(message.Parts) == 0 {
				return nil
			}
			content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIResponses, message, strings.Join(texts, "\n"))
			if err != nil {
				return err
			}
			entry := map[string]any{"role": message.Role, "content": content}
			if message.Role == "assistant" {
				entry["type"] = "message"
			}
			input = append(input, entry)
			message.Parts, texts = nil, nil
			return nil
		}
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				if p.Text != "" {
					texts = append(texts, p.Text)
					message.Parts = append(message.Parts, p)
				}
			case "image":
				message.Parts = append(message.Parts, p)
			case "tool_call":
				if err := flush(); err != nil {
					return nil, err
				}
				input = append(input, map[string]any{
					"type": "function_call", "call_id": p.ToolCallID, "name": p.ToolName, "arguments": p.Arguments,
				})
			}
		}
		if err := flush(); err != nil {
			return nil, err
		}
	}
	if err := flushDeferredUser(); err != nil {
		return nil, err
	}
	payload := map[string]any{
		"model":  upstreamModel,
		"input":  input,
		"stream": req.Stream,
	}
	if req.System != "" {
		payload["instructions"] = req.System
	}
	if req.MaxTokens > 0 {
		payload["max_output_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		payload["top_p"] = *req.TopP
	}
	applyOpenAIResponsesReasoningWithDialect(payload, req, dialect)
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tool := map[string]any{"type": "function", "name": t.Name, "description": t.Description}
			if t.Parameters != nil {
				tool["parameters"] = t.Parameters
			}
			tools = append(tools, tool)
		}
		payload["tools"] = tools
	}
	req.session.applyBody(payload, domain.ProtocolOpenAIResponses)
	return json.Marshal(payload)
}

func encodeAnthropicRequest(req CanonicalRequest, upstreamModel string, dialect domain.ReasoningDialect) ([]byte, error) {
	msgs := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := m.Role
		if role == "tool" {
			role = "user"
		}
		blocks := make([]map[string]any, 0, len(m.Parts))
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
			case "image":
				image, err := encodeImage(domain.ProtocolAnthropic, p)
				if err != nil {
					return nil, err
				}
				blocks = append(blocks, image)
			case "thinking":
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": p.Text, "signature": p.Signature})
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
			case "tool_result":
				var content any = p.Text
				if len(p.ToolImages) > 0 {
					nested := make([]map[string]any, 0, len(p.ToolImages)+1)
					if p.Text != "" {
						nested = append(nested, map[string]any{"type": "text", "text": p.Text})
					}
					for _, img := range p.ToolImages {
						if img.Type != "image" {
							return nil, unsupportedImage()
						}
						encodedImg, err := encodeImage(domain.ProtocolAnthropic, img)
						if err != nil {
							return nil, err
						}
						nested = append(nested, encodedImg)
					}
					content = nested
				}
				blocks = append(blocks, map[string]any{
					"type":        "tool_result",
					"tool_use_id": p.ToolCallID,
					"content":     content,
					"is_error":    p.ToolIsError,
				})
			}
		}
		if len(blocks) > 0 {
			if n := len(msgs); n > 0 && role == "user" && msgs[n-1]["role"] == role {
				previous := msgs[n-1]["content"].([]map[string]any)
				if previous[0]["type"] == "tool_result" || blocks[0]["type"] == "tool_result" {
					msgs[n-1]["content"] = append(previous, blocks...)
					continue
				}
			}
			msgs = append(msgs, map[string]any{"role": role, "content": blocks})
		}
	}
	maxTok := req.MaxTokens
	if maxTok <= 0 {
		maxTok = 4096
	}
	payload := map[string]any{
		"model":      upstreamModel,
		"messages":   msgs,
		"max_tokens": maxTok,
		"stream":     req.Stream,
	}
	if req.System != "" {
		payload["system"] = req.System
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	applyAnthropicReasoningWithDialect(payload, req, maxTok, dialect)
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			schema := t.Parameters
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			tools = append(tools, map[string]any{
				"name":         t.Name,
				"description":  t.Description,
				"input_schema": schema,
			})
		}
		payload["tools"] = tools
	}
	req.session.applyBody(payload, domain.ProtocolAnthropic)
	return json.Marshal(payload)
}

func encodeGeminiRequest(req CanonicalRequest, dialect domain.ReasoningDialect) ([]byte, error) {
	contents := make([]map[string]any, 0, len(req.Messages))
	callNames := make(map[string]string)
	var userFR, userOther []map[string]any
	flushUser := func() {
		if len(userFR) == 0 && len(userOther) == 0 {
			return
		}
		parts := make([]map[string]any, 0, len(userFR)+len(userOther))
		parts = append(parts, userFR...)
		parts = append(parts, userOther...)
		contents = append(contents, map[string]any{"role": "user", "parts": parts})
		userFR, userOther = nil, nil
	}
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
			flushUser()
		}
		parts := make([]map[string]any, 0, len(m.Parts))
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				node := map[string]any{"text": p.Text}
				if role == "user" {
					userOther = append(userOther, node)
				} else {
					parts = append(parts, node)
				}
			case "image":
				image, err := encodeImage(domain.ProtocolGemini, p)
				if err != nil {
					return nil, err
				}
				if role == "user" {
					userOther = append(userOther, image)
				} else {
					parts = append(parts, image)
				}
			case "tool_call":
				callNames[p.ToolCallID] = p.ToolName
				parts = append(parts, map[string]any{
					"functionCall": geminiFunctionCall(p.ToolCallID, p.ToolName, p.Arguments),
				})
			case "tool_result":
				name := p.ToolName
				if name == "" {
					name = callNames[p.ToolCallID]
				}
				rawText := toolResultText(p)
				var result map[string]any
				if err := json.Unmarshal([]byte(rawText), &result); err != nil || result == nil {
					result = map[string]any{"result": rawText}
				}
				fn := map[string]any{"name": name, "response": result}
				if p.ToolCallID != "" {
					fn["id"] = p.ToolCallID
				}
				userFR = append(userFR, map[string]any{"functionResponse": fn})
				for _, img := range p.ToolImages {
					if img.Type != "image" {
						return nil, unsupportedImage()
					}
					encodedImg, err := encodeImage(domain.ProtocolGemini, img)
					if err != nil {
						return nil, err
					}
					userOther = append(userOther, encodedImg)
				}
			}
		}
		if role == "model" && len(parts) > 0 {
			contents = append(contents, map[string]any{"role": role, "parts": parts})
		}
	}
	flushUser()
	payload := map[string]any{"contents": contents}
	if len(req.Tools) > 0 {
		declarations := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			fn := map[string]any{"name": t.Name, "description": t.Description}
			if t.Parameters != nil {
				fn["parameters"] = t.Parameters
			}
			declarations = append(declarations, fn)
		}
		payload["tools"] = []map[string]any{{"functionDeclarations": declarations}}
	}
	if req.System != "" {
		payload["systemInstruction"] = map[string]any{
			"parts": []map[string]any{{"text": req.System}},
		}
	}
	gc := map[string]any{}
	if req.MaxTokens > 0 {
		gc["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		gc["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		gc["topP"] = *req.TopP
	}
	applyGeminiReasoningWithDialect(payload, gc, req, dialect)
	if len(gc) > 0 {
		payload["generationConfig"] = gc
	}
	req.session.applyBody(payload, domain.ProtocolGemini)
	return json.Marshal(payload)
}

func geminiFunctionCall(id, name, arguments string) map[string]any {
	args := map[string]any{}
	if arguments != "" {
		_ = json.Unmarshal([]byte(arguments), &args)
	}
	fn := map[string]any{"name": name, "args": args}
	if id != "" {
		fn["id"] = id
	}
	return fn
}
