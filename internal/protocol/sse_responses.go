package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/RelayMux/relaymux/internal/domain"
)

type byteCountReader struct {
	r io.Reader
	n int64
}

func (b *byteCountReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.n += int64(n)
	return n, err
}

var errStreamTerminal = errors.New("explicit stream terminal")

func decodeResponseObject(proto domain.ProtocolType, raw []byte, obj *map[string]any) error {
	if proto != domain.ProtocolOpenAIResponses || !json.Valid(raw) {
		return json.Unmarshal(raw, obj)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	return decoder.Decode(obj)
}

func responsesTerminalKind(event string, obj map[string]any) string {
	for _, kind := range []string{strField(obj["type"]), event} {
		switch kind {
		case "response.completed", "response.done", "response.incomplete",
			"response.failed", "response.cancelled", "response.canceled", "error":
			return kind
		}
	}
	if obj["error"] != nil {
		return "error"
	}
	return ""
}

func responsesOutcome(kind string, obj map[string]any) (reason string, failed bool) {
	resp, _ := obj["response"].(map[string]any)
	status := strField(resp["status"])
	if status == "" {
		status = strField(obj["status"])
	}
	switch kind {
	case "response.failed", "response.cancelled", "response.canceled", "error":
		return "stop", true
	}
	switch status {
	case "failed", "cancelled", "canceled", "error":
		return "stop", true
	}
	if kind != "response.incomplete" && status != "incomplete" {
		return "stop", false
	}
	details, _ := resp["incomplete_details"].(map[string]any)
	raw := strField(details["reason"])
	if raw == "" {
		details, _ = obj["incomplete_details"].(map[string]any)
		raw = strField(details["reason"])
	}
	if normalizeStopReason(raw) == "content_filter" {
		return "content_filter", false
	}
	return "length", false
}

func parseResponsesSSE(event string, obj map[string]any, events []CanonicalEvent) []CanonicalEvent {
	if kind := responsesTerminalKind(event, obj); kind != "" {
		stop, _ := responsesOutcome(kind, obj)
		return append(events, CanonicalEvent{Kind: EventFinish, StopReason: stop})
	}
	kind := strField(obj["type"])
	if kind == "" {
		kind = event
	}
	switch kind {
	case "response.output_text.delta", "response.refusal.delta":
		if d := strField(obj["delta"]); d != "" {
			events = append(events, CanonicalEvent{Kind: EventTextDelta, Text: d})
		}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		if d := strField(obj["delta"]); d != "" {
			events = append(events, CanonicalEvent{Kind: EventThinkingDelta, Text: d})
		}
	case "response.output_item.added", "response.output_item.done":
		if item, ok := obj["item"].(map[string]any); ok && strField(item["type"]) == "function_call" {
			events = append(events, CanonicalEvent{
				Kind: EventToolCallDelta, ToolIndex: int(int64Field(obj["output_index"])),
				ToolID: responsesCallID(item), ToolName: strField(item["name"]),
				ToolArgs: strField(item["arguments"]), ToolArgsComplete: kind == "response.output_item.done",
			})
		}
	case "response.function_call_arguments.delta":
		events = append(events, CanonicalEvent{
			Kind: EventToolCallDelta, ToolIndex: int(int64Field(obj["output_index"])), ToolArgs: strField(obj["delta"]),
		})
	}
	return events
}

func responsesIncompleteReason(stop string) string {
	switch stop {
	case "length":
		return "max_output_tokens"
	case "content_filter":
		return "content_filter"
	default:
		return ""
	}
}

func anthropicStopReason(stop string) string {
	switch stop {
	case "length":
		return "max_tokens"
	case "content_filter":
		return "refusal"
	case "tool_calls":
		return "tool_use"
	default:
		return "end_turn"
	}
}

func geminiStopReason(stop string) string {
	switch stop {
	case "length":
		return "MAX_TOKENS"
	case "content_filter":
		return "SAFETY"
	default:
		return "STOP"
	}
}

func streamErrorPayload(target domain.ProtocolType, code, message string) map[string]any {
	if code == "" {
		code = "upstream_error"
	}
	if message == "" {
		message = "upstream response failed"
	}
	switch target {
	case domain.ProtocolAnthropic:
		return map[string]any{"type": "error", "error": map[string]any{"type": "api_error", "message": message}}
	case domain.ProtocolGemini:
		return map[string]any{"error": map[string]any{"code": 502, "status": "UNAVAILABLE", "message": message}}
	default:
		return map[string]any{"error": map[string]any{"code": code, "type": code, "message": message}}
	}
}

func responsesFailurePayload(target domain.ProtocolType) map[string]any {
	return streamErrorPayload(target, "upstream_error", "upstream response failed")
}
