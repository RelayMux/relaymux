package protocol

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type crossStreamWriter struct {
	w              io.Writer
	flusher        http.Flusher
	clientProto    domain.ProtocolType
	model          string
	id             string
	started        bool
	finished       bool
	openBlockType  string
	blockIndex     int
	stopReason     string
	responses      responsesStream
	chatTools      map[int]int
	anthropicTools map[int]int
	geminiTools    map[int]*ToolCallState
}

func newCrossStreamWriter(w io.Writer, flusher http.Flusher, clientProto domain.ProtocolType, model string) *crossStreamWriter {
	return &crossStreamWriter{
		w:           w,
		flusher:     flusher,
		clientProto: clientProto,
		model:       model,
		id:          "rmx_" + rand.Text(),
		stopReason:  "stop",
	}
}

func (cw *crossStreamWriter) writeSSE(eventName string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if eventName != "" {
		buf.WriteString("event: ")
		buf.WriteString(eventName)
		buf.WriteByte('\n')
	}
	buf.WriteString("data: ")
	buf.Write(b)
	buf.WriteString("\n\n")
	if _, err := cw.w.Write(buf.Bytes()); err != nil {
		return err
	}
	if cw.flusher != nil {
		cw.flusher.Flush()
	}
	return nil
}

func (cw *crossStreamWriter) ensureStart() error {
	if cw.started {
		return nil
	}
	cw.started = true
	switch cw.clientProto {
	case domain.ProtocolAnthropic:
		return cw.writeSSE("message_start", map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":      cw.id,
				"type":    "message",
				"role":    "assistant",
				"model":   cw.model,
				"content": []any{},
				"usage":   map[string]any{"input_tokens": 0, "output_tokens": 0},
			},
		})
	case domain.ProtocolOpenAIResponses:
		return cw.writeResponsesEvent("response.created", map[string]any{
			"response": map[string]any{"id": cw.id, "object": "response", "model": cw.model, "status": "in_progress", "output": []any{}},
		})
	}
	return nil
}

func (cw *crossStreamWriter) emit(ev CanonicalEvent) error {
	if ev.Kind == EventFinish && ev.StopReason != "" {
		cw.stopReason = ev.StopReason
		return nil
	}
	if ev.Kind == EventUsage {
		return nil
	}
	if err := cw.ensureStart(); err != nil {
		return err
	}

	switch cw.clientProto {
	case domain.ProtocolOpenAIChat:
		delta := map[string]any{}
		switch ev.Kind {
		case EventTextDelta:
			delta["content"] = ev.Text
		case EventThinkingDelta:
			delta["reasoning_content"] = ev.Text
		case EventToolCallDelta:
			fn := map[string]any{"arguments": ev.ToolArgs}
			if cw.chatTools == nil {
				cw.chatTools = make(map[int]int)
			}
			index, found := cw.chatTools[ev.ToolIndex]
			if !found {
				index = len(cw.chatTools)
				cw.chatTools[ev.ToolIndex] = index
			}
			tool := map[string]any{"index": index, "function": fn}
			if ev.ToolID != "" {
				tool["id"], tool["type"] = ev.ToolID, "function"
			}
			if ev.ToolName != "" {
				fn["name"] = ev.ToolName
			}
			delta["tool_calls"] = []map[string]any{tool}
		default:
			return nil
		}
		return cw.writeSSE("", map[string]any{
			"id":      cw.id,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   cw.model,
			"choices": []map[string]any{{"index": 0, "delta": delta}},
		})

	case domain.ProtocolOpenAIResponses:
		return cw.emitResponses(ev)

	case domain.ProtocolAnthropic:
		return cw.emitAnthropic(ev)

	case domain.ProtocolGemini:
		switch ev.Kind {
		case EventTextDelta:
			return cw.writeSSE("", map[string]any{
				"modelVersion": cw.model,
				"candidates": []map[string]any{{
					"index":   0,
					"content": map[string]any{"role": "model", "parts": []map[string]any{{"text": ev.Text}}},
				}},
			})
		case EventThinkingDelta:
			return cw.writeSSE("", map[string]any{
				"modelVersion": cw.model,
				"candidates": []map[string]any{{
					"index":   0,
					"content": map[string]any{"role": "model", "parts": []map[string]any{{"text": ev.Text, "thought": true}}},
				}},
			})
		case EventToolCallDelta:
			if cw.geminiTools == nil {
				cw.geminiTools = make(map[int]*ToolCallState)
			}
			call := cw.geminiTools[ev.ToolIndex]
			if call == nil {
				call = &ToolCallState{ID: ev.ToolID, Name: ev.ToolName}
				cw.geminiTools[ev.ToolIndex] = call
			}
			call.Arguments += ev.ToolArgs
		}
	}
	return nil
}

func (cw *crossStreamWriter) emitAnthropic(ev CanonicalEvent) error {
	switch ev.Kind {
	case EventTextDelta:
		if cw.openBlockType != "text" {
			if err := cw.closeAnthropicBlock(); err != nil {
				return err
			}
			cw.openBlockType = "text"
			if err := cw.writeSSE("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         cw.blockIndex,
				"content_block": map[string]any{"type": "text", "text": ""},
			}); err != nil {
				return err
			}
		}
		return cw.writeSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": cw.blockIndex,
			"delta": map[string]any{"type": "text_delta", "text": ev.Text},
		})
	case EventThinkingDelta:
		if cw.openBlockType != "thinking" {
			if err := cw.closeAnthropicBlock(); err != nil {
				return err
			}
			cw.openBlockType = "thinking"
			if err := cw.writeSSE("content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         cw.blockIndex,
				"content_block": map[string]any{"type": "thinking", "thinking": ""},
			}); err != nil {
				return err
			}
		}
		return cw.writeSSE("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": cw.blockIndex,
			"delta": map[string]any{"type": "thinking_delta", "thinking": ev.Text},
		})
	case EventToolCallDelta:
		index, found := cw.anthropicTools[ev.ToolIndex]
		if !found {
			if err := cw.closeAnthropicBlock(); err != nil {
				return err
			}
			if cw.anthropicTools == nil {
				cw.anthropicTools = make(map[int]int)
			}
			index = cw.blockIndex
			cw.blockIndex++
			cw.anthropicTools[ev.ToolIndex] = index
			if err := cw.writeSSE("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": index,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    ev.ToolID,
					"name":  ev.ToolName,
					"input": map[string]any{},
				},
			}); err != nil {
				return err
			}
		}
		if ev.ToolArgs != "" {
			return cw.writeSSE("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": ev.ToolArgs},
			})
		}
	}
	return nil
}

func (cw *crossStreamWriter) closeAnthropicBlock() error {
	if cw.openBlockType == "" {
		return nil
	}
	err := cw.writeSSE("content_block_stop", map[string]any{"type": "content_block_stop", "index": cw.blockIndex})
	cw.openBlockType = ""
	cw.blockIndex++
	return err
}

func (cw *crossStreamWriter) openAnthropicBlockIndices() []int {
	if cw.clientProto != domain.ProtocolAnthropic {
		return nil
	}
	var indices []int
	if cw.openBlockType != "" {
		indices = append(indices, cw.blockIndex)
	}
	for _, index := range cw.anthropicTools {
		indices = append(indices, index)
	}
	slices.Sort(indices)
	return slices.Compact(indices)
}

func (cw *crossStreamWriter) closeAllAnthropicBlocks() error {
	if err := cw.closeAnthropicBlock(); err != nil {
		return err
	}
	for _, index := range slices.Sorted(maps.Values(cw.anthropicTools)) {
		if err := cw.writeSSE("content_block_stop", map[string]any{"type": "content_block_stop", "index": index}); err != nil {
			return err
		}
	}
	clear(cw.anthropicTools)
	return nil
}

func (cw *crossStreamWriter) finish(u Usage) error {
	if cw.finished {
		return nil
	}
	cw.finished = true
	if err := cw.ensureStart(); err != nil {
		return err
	}
	switch cw.clientProto {
	case domain.ProtocolOpenAIChat:
		promptTok := u.InputTokens + u.CachedInputTokens
		compTok := u.OutputTokens + u.ReasoningTokens
		if err := cw.writeSSE("", map[string]any{
			"id":      cw.id,
			"object":  "chat.completion.chunk",
			"created": time.Now().Unix(),
			"model":   cw.model,
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": cw.stopReason}},
			"usage": map[string]any{
				"prompt_tokens":             promptTok,
				"completion_tokens":         compTok,
				"total_tokens":              promptTok + compTok,
				"prompt_tokens_details":     map[string]any{"cached_tokens": u.CachedInputTokens},
				"completion_tokens_details": map[string]any{"reasoning_tokens": u.ReasoningTokens},
			},
		}); err != nil {
			return err
		}
		if _, err := io.WriteString(cw.w, "data: [DONE]\n\n"); err != nil {
			return err
		}
		if cw.flusher != nil {
			cw.flusher.Flush()
		}
		return nil

	case domain.ProtocolOpenAIResponses:
		return cw.finishResponses(u)

	case domain.ProtocolAnthropic:
		if err := cw.closeAllAnthropicBlocks(); err != nil {
			return err
		}
		if err := cw.writeSSE("message_delta", map[string]any{
			"type":  "message_delta",
			"delta": map[string]any{"stop_reason": anthropicStopReason(cw.stopReason)},
			"usage": map[string]any{
				"input_tokens":                u.InputTokens,
				"output_tokens":               u.OutputTokens + u.ReasoningTokens,
				"cache_read_input_tokens":     u.CachedInputTokens,
				"cache_creation_input_tokens": u.CacheWriteTokens,
			},
		}); err != nil {
			return err
		}
		return cw.writeSSE("message_stop", map[string]any{"type": "message_stop"})

	case domain.ProtocolGemini:
		if len(cw.geminiTools) > 0 {
			parts := make([]map[string]any, 0, len(cw.geminiTools))
			for _, index := range slices.Sorted(maps.Keys(cw.geminiTools)) {
				call := cw.geminiTools[index]
				parts = append(parts, map[string]any{"functionCall": geminiFunctionCall(call.ID, call.Name, call.Arguments)})
			}
			if err := cw.writeSSE("", map[string]any{
				"modelVersion": cw.model,
				"candidates": []map[string]any{{
					"index": 0, "content": map[string]any{"role": "model", "parts": parts},
				}},
			}); err != nil {
				return err
			}
		}
		return cw.writeSSE("", map[string]any{
			"modelVersion": cw.model,
			"candidates":   []map[string]any{{"index": 0, "finishReason": geminiStopReason(cw.stopReason)}},
			"usageMetadata": map[string]any{
				"promptTokenCount":        u.InputTokens + u.CachedInputTokens,
				"cachedContentTokenCount": u.CachedInputTokens,
				"candidatesTokenCount":    u.OutputTokens,
				"thoughtsTokenCount":      u.ReasoningTokens,
			},
		})
	}
	return nil
}

func (cw *crossStreamWriter) failResponsesUpstream() error {
	cw.finished = true
	event := ""
	if cw.clientProto == domain.ProtocolAnthropic {
		if err := cw.closeAllAnthropicBlocks(); err != nil {
			return err
		}
		event = "error"
	}
	return cw.writeSSE(event, responsesFailurePayload(cw.clientProto))
}

// WriteStreamErrorFrame emits a protocol-compliant SSE error frame after an unexpected stream break.
// For Anthropic clients, any unclosed content blocks are closed with content_block_stop first.
func WriteStreamErrorFrame(w io.Writer, flusher http.Flusher, clientProto domain.ProtocolType, openAnthropicBlocks []int, code, message string) error {
	cw := &crossStreamWriter{w: w, flusher: flusher, clientProto: clientProto}
	if clientProto == domain.ProtocolAnthropic && len(openAnthropicBlocks) > 0 {
		sorted := slices.Clone(openAnthropicBlocks)
		slices.Sort(sorted)
		for _, idx := range slices.Compact(sorted) {
			if err := cw.writeSSE("content_block_stop", map[string]any{"type": "content_block_stop", "index": idx}); err != nil {
				return err
			}
		}
	}
	return cw.writeSSE("error", streamErrorPayload(clientProto, code, message))
}
