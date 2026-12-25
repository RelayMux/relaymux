package protocol

import (
	"fmt"
	"strings"
)

type responsesStream struct {
	sequence int
	items    []*responsesStreamItem
	message  *responsesStreamItem
	tools    map[int]*responsesStreamItem
}

type responsesStreamItem struct {
	index      int
	id, callID string
	name       string
	content    strings.Builder
}

func (cw *crossStreamWriter) writeResponsesEvent(kind string, data map[string]any) error {
	data["type"] = kind
	data["sequence_number"] = cw.responses.sequence
	cw.responses.sequence++
	return cw.writeSSE(kind, data)
}

func (cw *crossStreamWriter) addResponsesItem(prefix string) *responsesStreamItem {
	index := len(cw.responses.items)
	item := &responsesStreamItem{index: index, id: fmt.Sprintf("%s_%s_%d", prefix, cw.id, index)}
	cw.responses.items = append(cw.responses.items, item)
	return item
}

func (cw *crossStreamWriter) emitResponses(ev CanonicalEvent) error {
	switch ev.Kind {
	case EventTextDelta:
		item := cw.responses.message
		if item == nil {
			item = cw.addResponsesItem("msg")
			cw.responses.message = item
			if err := cw.writeResponsesEvent("response.output_item.added", map[string]any{
				"output_index": item.index,
				"item":         responsesMessageItem(item.id, "in_progress", []any{}),
			}); err != nil {
				return err
			}
			if err := cw.writeResponsesEvent("response.content_part.added", map[string]any{
				"item_id": item.id, "output_index": item.index, "content_index": 0, "part": responsesTextPart(""),
			}); err != nil {
				return err
			}
		}
		item.content.WriteString(ev.Text)
		return cw.writeResponsesEvent("response.output_text.delta", map[string]any{
			"item_id": item.id, "output_index": item.index, "content_index": 0, "delta": ev.Text, "logprobs": []any{},
		})
	case EventThinkingDelta:
		return cw.writeResponsesEvent("response.reasoning_summary_text.delta", map[string]any{"delta": ev.Text})
	case EventToolCallDelta:
		item := cw.responses.tools[ev.ToolIndex]
		if item == nil {
			if cw.responses.tools == nil {
				cw.responses.tools = make(map[int]*responsesStreamItem)
			}
			item = cw.addResponsesItem("fc")
			item.callID, item.name = ev.ToolID, ev.ToolName
			if item.callID == "" {
				item.callID = fmt.Sprintf("call_%s_%d", cw.id, item.index)
			}
			cw.responses.tools[ev.ToolIndex] = item
			if err := cw.writeResponsesEvent("response.output_item.added", map[string]any{
				"output_index": item.index,
				"item":         responsesFunctionItem(item.id, "in_progress", item.callID, item.name, ""),
			}); err != nil {
				return err
			}
		}
		if ev.ToolArgs != "" {
			item.content.WriteString(ev.ToolArgs)
			return cw.writeResponsesEvent("response.function_call_arguments.delta", map[string]any{
				"item_id": item.id, "output_index": item.index, "delta": ev.ToolArgs,
			})
		}
	}
	return nil
}

func (cw *crossStreamWriter) finishResponses(u Usage) error {
	output := make([]map[string]any, 0, len(cw.responses.items))
	for _, item := range cw.responses.items {
		content := item.content.String()
		var completed map[string]any
		if item.callID != "" {
			if err := cw.writeResponsesEvent("response.function_call_arguments.done", map[string]any{
				"item_id": item.id, "output_index": item.index, "name": item.name, "arguments": content,
			}); err != nil {
				return err
			}
			completed = responsesFunctionItem(item.id, "completed", item.callID, item.name, content)
		} else {
			if err := cw.writeResponsesEvent("response.output_text.done", map[string]any{
				"item_id": item.id, "output_index": item.index, "content_index": 0, "text": content, "logprobs": []any{},
			}); err != nil {
				return err
			}
			part := responsesTextPart(content)
			if err := cw.writeResponsesEvent("response.content_part.done", map[string]any{
				"item_id": item.id, "output_index": item.index, "content_index": 0, "part": part,
			}); err != nil {
				return err
			}
			completed = responsesMessageItem(item.id, "completed", []any{part})
		}
		if err := cw.writeResponsesEvent("response.output_item.done", map[string]any{
			"output_index": item.index, "item": completed,
		}); err != nil {
			return err
		}
		output = append(output, completed)
	}
	event := "response.completed"
	response := map[string]any{
		"id": cw.id, "object": "response", "model": cw.model, "status": "completed",
		"output": output, "usage": responsesUsage(u),
	}
	if reason := responsesIncompleteReason(cw.stopReason); reason != "" {
		event = "response.incomplete"
		response["status"] = "incomplete"
		response["incomplete_details"] = map[string]any{"reason": reason}
	}
	return cw.writeResponsesEvent(event, map[string]any{"response": response})
}

func responsesMessageItem(id, status string, content []any) map[string]any {
	return map[string]any{"id": id, "type": "message", "role": "assistant", "status": status, "content": content}
}

func responsesTextPart(text string) map[string]any {
	return map[string]any{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}
}

func responsesFunctionItem(id, status, callID, name, arguments string) map[string]any {
	return map[string]any{
		"id": id, "type": "function_call", "status": status, "call_id": callID, "name": name, "arguments": arguments,
	}
}

func responsesUsage(u Usage) map[string]any {
	input := u.InputTokens + u.CachedInputTokens + u.CacheWriteTokens
	output := u.OutputTokens + u.ReasoningTokens
	return map[string]any{
		"input_tokens": input, "output_tokens": output, "total_tokens": input + output,
		"input_tokens_details":  map[string]any{"cached_tokens": u.CachedInputTokens},
		"output_tokens_details": map[string]any{"reasoning_tokens": u.ReasoningTokens},
	}
}
