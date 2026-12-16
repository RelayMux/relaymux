package protocol

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// BuildUpstreamEndpoint builds the exact provider URL and auth headers for a given protocol.
func BuildUpstreamEndpoint(p domain.Provider, upstreamModel string, isStream bool) (string, http.Header) {
	base := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	for k, v := range p.ExtraHeaders {
		if strings.TrimSpace(k) != "" {
			headers.Set(k, v)
		}
	}

	var targetURL string
	switch p.ProtocolType {
	case domain.ProtocolOpenAIResponses:
		if strings.HasSuffix(base, "/v1") {
			targetURL = base + "/responses"
		} else {
			targetURL = base + "/v1/responses"
		}
		if p.APIKey != "" {
			headers.Set("Authorization", "Bearer "+p.APIKey)
		}
	case domain.ProtocolAnthropic:
		if strings.HasSuffix(base, "/v1") {
			targetURL = base + "/messages"
		} else {
			targetURL = base + "/v1/messages"
		}
		if p.APIKey != "" {
			headers.Set("x-api-key", p.APIKey)
		}
		if headers.Get("anthropic-version") == "" {
			headers.Set("anthropic-version", "2023-06-01")
		}
	case domain.ProtocolGemini:
		action := ":generateContent"
		if isStream {
			action = ":streamGenerateContent?alt=sse"
		}
		escaped := url.PathEscape(upstreamModel)
		if strings.HasSuffix(base, "/v1beta") {
			targetURL = base + "/models/" + escaped + action
		} else {
			targetURL = base + "/v1beta/models/" + escaped + action
		}
		if p.APIKey != "" {
			headers.Set("x-goog-api-key", p.APIKey)
		}
	default:
		if strings.HasSuffix(base, "/v1") {
			targetURL = base + "/chat/completions"
		} else {
			targetURL = base + "/v1/chat/completions"
		}
		if p.APIKey != "" {
			headers.Set("Authorization", "Bearer "+p.APIKey)
		}
	}
	return targetURL, headers
}

// PrepareSameProtocolBody rewrites model to upstreamModel while preserving vendor-specific fields.
// For streaming OpenAI Chat requests, it ensures stream_options.include_usage=true so trailing usage arrives.
func PrepareSameProtocolBody(proto domain.ProtocolType, raw []byte, upstreamModel string, isStream bool) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("invalid json request body: %w", err)
	}
	if proto != domain.ProtocolGemini {
		m["model"] = upstreamModel
	}
	if proto == domain.ProtocolOpenAIChat && isStream {
		so, ok := m["stream_options"].(map[string]any)
		if !ok || so == nil {
			m["stream_options"] = map[string]any{"include_usage": true}
		} else if _, has := so["include_usage"]; !has {
			so["include_usage"] = true
		}
	}
	return json.Marshal(m)
}

// EncodeRequest encodes CanonicalRequest into any of the 4 southbound wire protocols.
func EncodeRequest(target domain.ProtocolType, req CanonicalRequest, upstreamModel string) ([]byte, error) {
	switch target {
	case domain.ProtocolOpenAIChat:
		return encodeOpenAIChatRequest(req, upstreamModel)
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

func encodeOpenAIChatRequest(req CanonicalRequest, upstreamModel string) ([]byte, error) {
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
			continue
		}
		entry := map[string]any{"role": m.Role, "content": strings.Join(texts, "\n")}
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
	if req.Stream {
		payload["stream_options"] = map[string]any{"include_usage": true}
	}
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
		input = append(input, map[string]any{
			"role":    role,
			"content": strings.Join(texts, "\n"),
		})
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
	return json.Marshal(payload)
}
