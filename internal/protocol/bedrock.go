package protocol

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

const protocolBedrockConverse domain.ProtocolType = "bedrock_converse"

func bedrockBinary(p domain.Provider) bool {
	if p.OutboundProfile.CloudProvider != domain.CloudAWS {
		return false
	}
	api := p.OutboundProfile.BedrockAPI()
	return api == "invoke" || api == "converse"
}

func encodeBedrockConverse(req CanonicalRequest) ([]byte, error) {
	type message struct {
		Role    string           `json:"role"`
		Content []map[string]any `json:"content"`
	}
	messages := make([]message, 0, len(req.Messages))
	var system []map[string]string
	if req.System != "" {
		system = append(system, map[string]string{"text": req.System})
	}
	for _, m := range req.Messages {
		var content []map[string]any
		role := m.Role
		if role == "system" || role == "developer" {
			for _, part := range m.Parts {
				if part.Type != "text" {
					return nil, domain.ErrUnsupportedProtocol
				}
				system = append(system, map[string]string{"text": part.Text})
			}
			continue
		}
		if role == "tool" {
			role = "user"
		}
		if role != "user" && role != "assistant" {
			return nil, domain.ErrUnsupportedProtocol
		}
		for _, part := range m.Parts {
			node, err := encodeBedrockPart(part)
			if err != nil {
				return nil, err
			}
			content = append(content, node)
		}
		if len(content) > 0 {
			if n := len(messages); n > 0 && messages[n-1].Role == role {
				messages[n-1].Content = append(messages[n-1].Content, content...)
			} else {
				messages = append(messages, message{Role: role, Content: content})
			}
		}
	}
	body := map[string]any{"messages": messages}
	if len(system) > 0 {
		body["system"] = system
	}
	settings := map[string]any{}
	if req.MaxTokens > 0 {
		settings["maxTokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		settings["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		settings["topP"] = *req.TopP
	}
	if len(settings) > 0 {
		body["inferenceConfig"] = settings
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, tool := range req.Tools {
			schema := tool.Parameters
			if schema == nil {
				schema = map[string]string{"type": "object"}
			}
			spec := map[string]any{"name": tool.Name, "inputSchema": map[string]any{"json": schema}}
			if tool.Description != "" {
				spec["description"] = tool.Description
			}
			tools = append(tools, map[string]any{"toolSpec": spec})
		}
		body["toolConfig"] = map[string]any{"tools": tools}
	}
	return json.Marshal(body)
}

func encodeBedrockPart(part CanonicalPart) (map[string]any, error) {
	switch part.Type {
	case "text":
		return map[string]any{"text": part.Text}, nil
	case "image":
		format := strings.TrimPrefix(part.MediaType, "image/")
		if part.ImageBase64 == "" || (part.Detail != "" && part.Detail != "auto") ||
			(format != "png" && format != "jpeg" && format != "gif" && format != "webp") {
			return nil, fmt.Errorf("%w: Bedrock Converse requires inline image bytes", domain.ErrUnsupportedProtocol)
		}
		return map[string]any{"image": map[string]any{"format": format, "source": map[string]string{"bytes": part.ImageBase64}}}, nil
	case "tool_call":
		input := json.RawMessage(part.Arguments)
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		if !json.Valid(input) {
			return nil, fmt.Errorf("%w: invalid tool arguments", domain.ErrInvalidConfig)
		}
		return map[string]any{"toolUse": map[string]any{"toolUseId": part.ToolCallID, "name": part.ToolName, "input": input}}, nil
	case "tool_result":
		var content any = []map[string]string{{"text": part.Text}}
		if len(part.ToolImages) > 0 {
			blocks := make([]map[string]any, 0, len(part.ToolImages)+1)
			if part.Text != "" {
				blocks = append(blocks, map[string]any{"text": part.Text})
			}
			for _, img := range part.ToolImages {
				if img.Type != "image" {
					return nil, unsupportedImage()
				}
				node, err := encodeBedrockPart(img)
				if err != nil {
					return nil, err
				}
				blocks = append(blocks, node)
			}
			content = blocks
		}
		result := map[string]any{"toolUseId": part.ToolCallID, "content": content}
		if part.ToolIsError {
			result["status"] = "error"
		}
		return map[string]any{"toolResult": result}, nil
	case "thinking":
		if part.Signature != "" {
			return map[string]any{"reasoningContent": map[string]any{"reasoningText": map[string]string{
				"text": part.Text, "signature": part.Signature,
			}}}, nil
		}
	}
	return nil, fmt.Errorf("%w: unrepresentable Bedrock content block", domain.ErrUnsupportedProtocol)
}

func bedrockResponse(obj map[string]any, resp CanonicalResponse) (CanonicalResponse, error) {
	output, _ := obj["output"].(map[string]any)
	message, _ := output["message"].(map[string]any)
	parts, ok := message["content"].([]any)
	if !ok {
		return CanonicalResponse{}, fmt.Errorf("invalid Bedrock Converse response")
	}
	resp.StopReason = normalizeStopReason(strField(obj["stopReason"]))
	for _, raw := range parts {
		part, _ := raw.(map[string]any)
		if txt, ok := part["text"].(string); ok {
			resp.Parts = append(resp.Parts, CanonicalPart{Type: "text", Text: txt})
		}
		if reasoning, ok := part["reasoningContent"].(map[string]any); ok {
			text, _ := reasoning["reasoningText"].(map[string]any)
			if t := strField(text["text"]); t != "" {
				resp.Parts = append(resp.Parts, CanonicalPart{Type: "thinking", Text: t, Signature: strField(text["signature"])})
			}
		}
		if tool, ok := part["toolUse"].(map[string]any); ok {
			args, _ := json.Marshal(tool["input"])
			resp.Parts = append(resp.Parts, CanonicalPart{Type: "tool_call", ToolCallID: strField(tool["toolUseId"]),
				ToolName: strField(tool["name"]), Arguments: string(args)})
		}
	}
	return resp, nil
}

func bedrockStreamEvents(event string, obj map[string]any, out []CanonicalEvent) []CanonicalEvent {
	index := int(int64Field(obj["contentBlockIndex"]))
	switch event {
	case "messageStart":
		return append(out, CanonicalEvent{Kind: EventMessageStart})
	case "contentBlockStart":
		start, _ := obj["start"].(map[string]any)
		if tool, ok := start["toolUse"].(map[string]any); ok {
			return append(out, CanonicalEvent{Kind: EventToolCallDelta, ToolIndex: index,
				ToolID: strField(tool["toolUseId"]), ToolName: strField(tool["name"])})
		}
	case "contentBlockDelta":
		delta, _ := obj["delta"].(map[string]any)
		if s := strField(delta["text"]); s != "" {
			out = append(out, CanonicalEvent{Kind: EventTextDelta, Text: s})
		}
		if tool, ok := delta["toolUse"].(map[string]any); ok {
			out = append(out, CanonicalEvent{Kind: EventToolCallDelta, ToolIndex: index, ToolArgs: strField(tool["input"])})
		}
		if reasoning, ok := delta["reasoningContent"].(map[string]any); ok {
			if s := strField(reasoning["text"]); s != "" {
				out = append(out, CanonicalEvent{Kind: EventThinkingDelta, Text: s})
			}
			if s := strField(reasoning["signature"]); s != "" {
				out = append(out, CanonicalEvent{Kind: EventThinkingSignature, Signature: s})
			}
		}
	case "messageStop":
		return append(out, CanonicalEvent{Kind: EventFinish, StopReason: normalizeStopReason(strField(obj["stopReason"]))})
	}
	return out
}
