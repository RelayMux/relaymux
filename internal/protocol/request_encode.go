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
	return prepareSameProtocolBody(proto, raw, upstreamModel, isStream, streamUsagePolicy(policies), OutboundSession{})
}

func prepareSameProtocolBody(proto domain.ProtocolType, raw []byte, upstreamModel string, isStream bool, policy domain.StreamUsagePolicy, session OutboundSession) ([]byte, error) {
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
	session.applyBody(m, proto)
	return json.Marshal(m)
}

// EncodeRequest encodes CanonicalRequest into any of the 4 southbound wire protocols.
func EncodeRequest(target domain.ProtocolType, req CanonicalRequest, upstreamModel string, policies ...domain.StreamUsagePolicy) ([]byte, error) {
	for _, message := range req.Messages {
		seenContent, image := false, hasImage(message.Parts)
		for _, part := range message.Parts {
			if part.Type == "native_media" || (part.Type == "image" &&
				message.Role != "user" && target != domain.ProtocolGemini) {
				return nil, unsupportedImage()
			}
			if image && part.Type == "tool_result" &&
				(target == domain.ProtocolOpenAIResponses || (target == domain.ProtocolOpenAIChat && seenContent)) {
				return nil, unsupportedImage()
			}
			seenContent = seenContent || part.Type != "tool_result"
		}
	}
	switch target {
	case domain.ProtocolOpenAIChat:
		return encodeOpenAIChatRequest(req, upstreamModel, streamUsagePolicy(policies))
	case domain.ProtocolOpenAIResponses:
		return encodeOpenAIResponsesRequest(req, upstreamModel)
	case domain.ProtocolAnthropic:
		return encodeAnthropicRequest(req, upstreamModel)
	case domain.ProtocolGemini:
		return encodeGeminiRequest(req)
	default:
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProtocol, target)
	}
}

func encodeOpenAIChatRequest(req CanonicalRequest, upstreamModel string, policy domain.StreamUsagePolicy) ([]byte, error) {
	msgs := make([]map[string]any, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		var texts []string
		var tcs []map[string]any
		var toolResults []CanonicalPart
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
			case "tool_result":
				toolResults = append(toolResults, p)
			}
		}
		if len(toolResults) > 0 {
			for _, tr := range toolResults {
				msgs = append(msgs, map[string]any{
					"role":         "tool",
					"tool_call_id": tr.ToolCallID,
					"content":      tr.Text,
				})
			}
			if !hasImage(m.Parts) {
				continue
			}
		}
		content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIChat, m, strings.Join(texts, "\n"))
		if err != nil {
			return nil, err
		}
		entry := map[string]any{"role": m.Role, "content": content}
		if len(tcs) > 0 {
			entry["tool_calls"] = tcs
		}
		msgs = append(msgs, entry)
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

func encodeOpenAIResponsesRequest(req CanonicalRequest, upstreamModel string) ([]byte, error) {
	input := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		var texts []string
		for _, p := range m.Parts {
			if p.Type == "text" || p.Type == "tool_result" {
				texts = append(texts, p.Text)
			}
		}
		role := m.Role
		if role == "tool" {
			role = "user"
		}
		content, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIResponses, m, strings.Join(texts, "\n"))
		if err != nil {
			return nil, err
		}
		input = append(input, map[string]any{"role": role, "content": content})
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
	req.session.applyBody(payload, domain.ProtocolOpenAIResponses)
	return json.Marshal(payload)
}

func encodeAnthropicRequest(req CanonicalRequest, upstreamModel string) ([]byte, error) {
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
				blocks = append(blocks, map[string]any{
					"type":        "tool_result",
					"tool_use_id": p.ToolCallID,
					"content":     p.Text,
					"is_error":    p.ToolIsError,
				})
			}
		}
		if len(blocks) > 0 {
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

func encodeGeminiRequest(req CanonicalRequest) ([]byte, error) {
	contents := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts := make([]map[string]any, 0, len(m.Parts))
		for _, p := range m.Parts {
			switch p.Type {
			case "text":
				parts = append(parts, map[string]any{"text": p.Text})
			case "image":
				image, err := encodeImage(domain.ProtocolGemini, p)
				if err != nil {
					return nil, err
				}
				parts = append(parts, image)
			case "tool_call":
				var args any = map[string]any{}
				if p.Arguments != "" {
					_ = json.Unmarshal([]byte(p.Arguments), &args)
				}
				parts = append(parts, map[string]any{
					"functionCall": map[string]any{"name": p.ToolName, "args": args},
				})
			case "tool_result":
				parts = append(parts, map[string]any{"text": p.Text})
			}
		}
		if len(parts) > 0 {
			contents = append(contents, map[string]any{"role": role, "parts": parts})
		}
	}
	payload := map[string]any{"contents": contents}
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
	if len(gc) > 0 {
		payload["generationConfig"] = gc
	}
	req.session.applyBody(payload, domain.ProtocolGemini)
	return json.Marshal(payload)
}
