package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type crossStreamWriter struct {
	w             io.Writer
	flusher       http.Flusher
	clientProto   domain.ProtocolType
	model         string
	id            string
	started       bool
	finished      bool
	openBlockType string
	blockIndex    int
	stopReason    string
}

func newCrossStreamWriter(w io.Writer, flusher http.Flusher, clientProto domain.ProtocolType, model string) *crossStreamWriter {
	return &crossStreamWriter{
		w:           w,
		flusher:     flusher,
		clientProto: clientProto,
		model:       model,
		id:          fmt.Sprintf("rmx_%d", time.Now().UnixNano()),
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
		return cw.writeSSE("response.created", map[string]any{
			"type":     "response.created",
			"response": map[string]any{"id": cw.id, "model": cw.model, "status": "in_progress"},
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
			delta["tool_calls"] = []map[string]any{{
				"index": ev.ToolIndex,
				"id":    ev.ToolID,
				"type":  "function",
				"function": map[string]any{
					"name":      ev.ToolName,
					"arguments": ev.ToolArgs,
				},
			}}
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
		switch ev.Kind {
		case EventTextDelta:
			return cw.writeSSE("response.output_text.delta", map[string]any{
				"type":  "response.output_text.delta",
				"delta": ev.Text,
			})
		case EventThinkingDelta:
			return cw.writeSSE("response.reasoning_summary_text.delta", map[string]any{
				"type":  "response.reasoning_summary_text.delta",
				"delta": ev.Text,
			})
		case EventToolCallDelta:
			if ev.ToolArgs != "" {
				return cw.writeSSE("response.function_call_arguments.delta", map[string]any{
					"type":         "response.function_call_arguments.delta",
					"output_index": ev.ToolIndex,
					"delta":        ev.ToolArgs,
				})
			}
		}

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
		if ev.ToolName != "" {
			if err := cw.closeAnthropicBlock(); err != nil {
				return err
			}
			cw.openBlockType = "tool_use"
			if err := cw.writeSSE("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": cw.blockIndex,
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
				"index": cw.blockIndex,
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
		return cw.writeSSE("response.completed", map[string]any{
			"type": "response.completed",
			"response": map[string]any{
				"id":     cw.id,
				"model":  cw.model,
				"status": "completed",
				"usage": map[string]any{
					"input_tokens":  u.InputTokens + u.CachedInputTokens,
					"output_tokens": u.OutputTokens + u.ReasoningTokens,
				},
			},
		})

	case domain.ProtocolAnthropic:
		if err := cw.closeAnthropicBlock(); err != nil {
			return err
		}
		sr := "end_turn"
		if cw.stopReason == "tool_calls" {
			sr = "tool_use"
		}
		if err := cw.writeSSE("message_delta", map[string]any{
			"type":  "message_delta",
			"delta": map[string]any{"stop_reason": sr},
			"usage": map[string]any{
				"input_tokens":                u.InputTokens,
				"output_tokens":               u.OutputTokens,
				"cache_read_input_tokens":     u.CachedInputTokens,
				"cache_creation_input_tokens": u.CacheWriteTokens,
			},
		}); err != nil {
			return err
		}
		return cw.writeSSE("message_stop", map[string]any{"type": "message_stop"})

	case domain.ProtocolGemini:
		return cw.writeSSE("", map[string]any{
			"modelVersion": cw.model,
			"candidates":   []map[string]any{{"index": 0, "finishReason": "STOP"}},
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
