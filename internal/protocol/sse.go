package protocol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// SSEFrame represents a single parsed Server-Sent Event frame.
type SSEFrame struct {
	Event string
	Data  string
}

// ReadSSEFrames incrementally reads SSE frames handling CRLF/LF, split multi-byte UTF-8 chunks,
// keep-alive comments (": ..."), multi-line data blocks, and EOF without trailing blank line.
func ReadSSEFrames(r io.Reader, onFrame func(SSEFrame) error) error {
	br := bufio.NewReaderSize(r, 32*1024)
	var (
		eventName string
		dataLines []string
	)
	flush := func() error {
		if len(dataLines) == 0 && eventName == "" {
			return nil
		}
		frame := SSEFrame{Event: eventName, Data: strings.Join(dataLines, "\n")}
		eventName = ""
		dataLines = dataLines[:0]
		if frame.Data == "" {
			return nil
		}
		return onFrame(frame)
	}

	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			clean := strings.TrimRight(line, "\r\n")
			switch {
			case clean == "":
				if ferr := flush(); ferr != nil {
					return ferr
				}
			case strings.HasPrefix(clean, ":"):
				// SSE comment / keep-alive ping: ignore cleanly.
			case strings.HasPrefix(clean, "event:"):
				eventName = strings.TrimSpace(strings.TrimPrefix(clean, "event:"))
			case strings.HasPrefix(clean, "data:"):
				val := strings.TrimPrefix(clean, "data:")
				if strings.HasPrefix(val, " ") {
					val = val[1:]
				}
				dataLines = append(dataLines, val)
			}
		}
		if err != nil {
			if err == io.EOF {
				return flush()
			}
			return err
		}
	}
}

// StreamMetrics captures exact accounting and diagnostics accumulated during an SSE stream.
type StreamMetrics struct {
	Usage            Usage
	TTFTMs           int
	GenerationMS     int
	Finished         bool
	ToolCalls        map[int]*ToolCallState
	EmittedText      strings.Builder
	EmittedThinking  strings.Builder
	EmittedToolArgs  strings.Builder
	ClientAborted    bool
	GuardrailBlocked bool
	DoneSeen         bool
}

// RelayStream streams upstream SSE to w, handling both same-protocol pass-through (with canonical
// model restoration) and cross-protocol Canonical IR translation, while tracking usage & tool calls.
func RelayStream(
	ctx context.Context,
	w io.Writer,
	flusher http.Flusher,
	upstreamBody io.Reader,
	clientProto, upstreamProto domain.ProtocolType,
	canonicalModel string,
	startedAt time.Time,
) (StreamMetrics, error) {
	return RelayStreamWithGuard(ctx, w, flusher, upstreamBody, clientProto, upstreamProto, canonicalModel, startedAt, nil)
}

// RelayStreamWithGuard adds optional rolling-window Post content moderation per text delta,
// emitting a clean SSE error frame and aborting the stream on enforced violation.
func RelayStreamWithGuard(
	ctx context.Context,
	w io.Writer,
	flusher http.Flusher,
	upstreamBody io.Reader,
	clientProto, upstreamProto domain.ProtocolType,
	canonicalModel string,
	startedAt time.Time,
	onDelta func(deltaText string) error,
	responseGuard ...func(string) bool,
) (StreamMetrics, error) {
	return RelaySessionStream(ctx, w, flusher, upstreamBody, clientProto, upstreamProto, canonicalModel, startedAt, onDelta, OutboundSession{}, responseGuard...)
}

func RelaySessionStream(
	ctx context.Context,
	w io.Writer,
	flusher http.Flusher,
	upstreamBody io.Reader,
	clientProto, upstreamProto domain.ProtocolType,
	canonicalModel string,
	startedAt time.Time,
	onDelta func(deltaText string) error,
	session OutboundSession, responseGuard ...func(string) bool,
) (StreamMetrics, error) {
	metrics := StreamMetrics{ToolCalls: make(map[int]*ToolCallState)}
	sameProto := clientProto == upstreamProto
	var frameBuffer bytes.Buffer
	var writer *crossStreamWriter
	if !sameProto {
		writer = newCrossStreamWriter(w, flusher, clientProto, canonicalModel)
	}

	var firstDelta time.Time
	markTTFT := func() {
		now := time.Now()
		if firstDelta.IsZero() {
			firstDelta = now
		} else {
			metrics.GenerationMS = int(now.Sub(firstDelta).Milliseconds())
		}
		if metrics.TTFTMs == 0 {
			ms := int(time.Since(startedAt).Milliseconds())
			if ms <= 0 {
				ms = 1
			}
			metrics.TTFTMs = ms
		}
	}

	err := ReadSSEFrames(upstreamBody, func(frame SSEFrame) error {
		if ctx.Err() != nil {
			metrics.ClientAborted = true
			return context.Canceled
		}
		if len(responseGuard) > 0 && responseGuard[0] != nil && !responseGuard[0](frame.Data) {
			return io.ErrUnexpectedEOF
		}
		if strings.TrimSpace(frame.Data) == "[DONE]" {
			metrics.DoneSeen = true
			if sameProto {
				if _, werr := io.WriteString(w, "data: [DONE]\n\n"); werr != nil {
					metrics.ClientAborted = true
					return werr
				}
				if flusher != nil {
					flusher.Flush()
				}
			} else {
				if werr := writer.finish(metrics.Usage); werr != nil {
					metrics.ClientAborted = true
					return werr
				}
			}
			return nil
		}

		var obj map[string]any
		var events []CanonicalEvent
		if json.Unmarshal([]byte(frame.Data), &obj) == nil {
			events = parseUpstreamSSEObject(upstreamProto, frame.Event, obj)
		} else {
			obj = nil
		}
		var deltaText strings.Builder
		for _, ev := range events {
			switch ev.Kind {
			case EventTextDelta:
				markTTFT()
				metrics.EmittedText.WriteString(ev.Text)
				if onDelta != nil {
					deltaText.WriteString(ev.Text)
				}
			case EventThinkingDelta:
				markTTFT()
				metrics.EmittedThinking.WriteString(ev.Text)
			case EventToolCallDelta:
				markTTFT()
				tc := metrics.ToolCalls[ev.ToolIndex]
				if tc == nil {
					tc = &ToolCallState{Index: ev.ToolIndex}
					metrics.ToolCalls[ev.ToolIndex] = tc
				}
				if ev.ToolID != "" {
					tc.ID = ev.ToolID
				}
				if ev.ToolName != "" {
					tc.Name = ev.ToolName
				}
				if ev.ToolArgs != "" {
					tc.Arguments += ev.ToolArgs
					metrics.EmittedToolArgs.WriteString(ev.ToolArgs)
					if onDelta != nil {
						deltaText.WriteString(ev.ToolArgs)
					}
				}
			case EventFinish:
				metrics.Finished = true
			case EventUsage:
				metrics.Usage.Merge(ev.Usage)
			}
		}

		if onDelta != nil && deltaText.Len() > 0 {
			if gErr := onDelta(deltaText.String()); gErr != nil {
				metrics.GuardrailBlocked = true
				_, _ = io.WriteString(w, "event: error\ndata: {\"error\":{\"type\":\"content_blocked\",\"code\":\"content_blocked\",\"message\":\"stream aborted by content guardrails\"}}\n\n")
				if flusher != nil {
					flusher.Flush()
				}
				return gErr
			}
		}

		if sameProto {
			outData := restoreModelInSSEObject(frame.Data, obj, canonicalModel, session)
			writeSSEFrame(&frameBuffer, frame.Event, outData)
			if _, werr := w.Write(frameBuffer.Bytes()); werr != nil {
				metrics.ClientAborted = true
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		}

		for _, ev := range events {
			if werr := writer.emit(ev); werr != nil {
				metrics.ClientAborted = true
				return werr
			}
		}
		return nil
	})

	if err != nil && ctx.Err() != nil {
		metrics.ClientAborted = true
	}
	if err == nil && !sameProto && !metrics.ClientAborted && !metrics.GuardrailBlocked && writer != nil && !writer.finished {
		_ = writer.finish(metrics.Usage)
	}
	return metrics, err
}

func writeSSEFrame(buf *bytes.Buffer, event, data string) {
	buf.Reset()
	if event != "" {
		buf.WriteString("event: ")
		buf.WriteString(event)
		buf.WriteByte('\n')
	}
	for line := range strings.SplitSeq(data, "\n") {
		buf.WriteString("data: ")
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
}

func restoreModelInSSEObject(data string, obj map[string]any, canonicalModel string, sessions ...OutboundSession) string {
	if canonicalModel == "" {
		return data
	}
	changed := len(sessions) > 0 && sessions[0].restoreEcho(obj)
	if value, ok := obj["model"]; ok && value != canonicalModel {
		obj["model"] = canonicalModel
		changed = true
	}
	if value, ok := obj["modelVersion"]; ok && value != canonicalModel {
		obj["modelVersion"] = canonicalModel
		changed = true
	}
	if msg, ok := obj["message"].(map[string]any); ok {
		if value, has := msg["model"]; has && value != canonicalModel {
			msg["model"] = canonicalModel
			changed = true
		}
	}
	if respObj, ok := obj["response"].(map[string]any); ok {
		if value, has := respObj["model"]; has && value != canonicalModel {
			respObj["model"] = canonicalModel
			changed = true
		}
	}
	if !changed {
		return data
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return data
	}
	return string(b)
}

func parseUpstreamSSEObject(proto domain.ProtocolType, event string, obj map[string]any) []CanonicalEvent {
	var events []CanonicalEvent

	if u := ExtractUsageFromMap(proto, obj); u.Observed {
		events = append(events, CanonicalEvent{Kind: EventUsage, Usage: u})
	}

	switch proto {
	case protocolBedrockConverse:
		return bedrockStreamEvents(event, obj, events)
	case domain.ProtocolOpenAIChat:
		if choices, ok := obj["choices"].([]any); ok && len(choices) > 0 {
			if c0, ok := choices[0].(map[string]any); ok {
				if delta, ok := c0["delta"].(map[string]any); ok {
					if rc := strField(delta["reasoning_content"]); rc != "" {
						events = append(events, CanonicalEvent{Kind: EventThinkingDelta, Text: rc})
					}
					if txt := strField(delta["content"]); txt != "" {
						events = append(events, CanonicalEvent{Kind: EventTextDelta, Text: txt})
					}
					if tcs, ok := delta["tool_calls"].([]any); ok {
						for _, tcRaw := range tcs {
							tc, ok := tcRaw.(map[string]any)
							if !ok {
								continue
							}
							fn, _ := tc["function"].(map[string]any)
							events = append(events, CanonicalEvent{
								Kind:      EventToolCallDelta,
								ToolIndex: int(int64Field(tc["index"])),
								ToolID:    strField(tc["id"]),
								ToolName:  strField(fn["name"]),
								ToolArgs:  strField(fn["arguments"]),
							})
						}
					}
				}
				if fr := strField(c0["finish_reason"]); fr != "" {
					events = append(events, CanonicalEvent{Kind: EventFinish, StopReason: normalizeStopReason(fr)})
				}
			}
		}

	case domain.ProtocolOpenAIResponses:
		evType := strField(obj["type"])
		if evType == "" {
			evType = event
		}
		switch evType {
		case "response.output_text.delta":
			if d := strField(obj["delta"]); d != "" {
				events = append(events, CanonicalEvent{Kind: EventTextDelta, Text: d})
			}
		case "response.reasoning_summary_text.delta":
			if d := strField(obj["delta"]); d != "" {
				events = append(events, CanonicalEvent{Kind: EventThinkingDelta, Text: d})
			}
		case "response.output_item.added":
			if item, ok := obj["item"].(map[string]any); ok && strField(item["type"]) == "function_call" {
				events = append(events, CanonicalEvent{
					Kind:      EventToolCallDelta,
					ToolIndex: int(int64Field(obj["output_index"])),
					ToolID:    strField(item["call_id"]),
					ToolName:  strField(item["name"]),
				})
			}
		case "response.function_call_arguments.delta":
			events = append(events, CanonicalEvent{
				Kind:      EventToolCallDelta,
				ToolIndex: int(int64Field(obj["output_index"])),
				ToolArgs:  strField(obj["delta"]),
			})
		case "response.completed":
			events = append(events, CanonicalEvent{Kind: EventFinish, StopReason: "stop"})
		}

	case domain.ProtocolAnthropic:
		evType := strField(obj["type"])
		if evType == "" {
			evType = event
		}
		switch evType {
		case "content_block_start":
			if cb, ok := obj["content_block"].(map[string]any); ok && strField(cb["type"]) == "tool_use" {
				events = append(events, CanonicalEvent{
					Kind:      EventToolCallDelta,
					ToolIndex: int(int64Field(obj["index"])),
					ToolID:    strField(cb["id"]),
					ToolName:  strField(cb["name"]),
				})
			}
		case "content_block_delta":
			if delta, ok := obj["delta"].(map[string]any); ok {
				switch strField(delta["type"]) {
				case "text_delta":
					if t := strField(delta["text"]); t != "" {
						events = append(events, CanonicalEvent{Kind: EventTextDelta, Text: t})
					}
				case "thinking_delta":
					if t := strField(delta["thinking"]); t != "" {
						events = append(events, CanonicalEvent{Kind: EventThinkingDelta, Text: t})
					}
				case "signature_delta":
					if sig := strField(delta["signature"]); sig != "" {
						events = append(events, CanonicalEvent{Kind: EventThinkingSignature, Signature: sig})
					}
				case "input_json_delta":
					if pj := strField(delta["partial_json"]); pj != "" {
						events = append(events, CanonicalEvent{
							Kind:      EventToolCallDelta,
							ToolIndex: int(int64Field(obj["index"])),
							ToolArgs:  pj,
						})
					}
				}
			}
		case "message_delta":
			if delta, ok := obj["delta"].(map[string]any); ok {
				if sr := strField(delta["stop_reason"]); sr != "" {
					events = append(events, CanonicalEvent{Kind: EventFinish, StopReason: normalizeStopReason(sr)})
				}
			}
		}

	case domain.ProtocolGemini:
		if cands, ok := obj["candidates"].([]any); ok && len(cands) > 0 {
			if c0, ok := cands[0].(map[string]any); ok {
				if content, ok := c0["content"].(map[string]any); ok {
					if parts, ok := content["parts"].([]any); ok {
						for idx, pRaw := range parts {
							pm, ok := pRaw.(map[string]any)
							if !ok {
								continue
							}
							if txt := strField(pm["text"]); txt != "" {
								if boolField(pm["thought"]) {
									events = append(events, CanonicalEvent{Kind: EventThinkingDelta, Text: txt})
								} else {
									events = append(events, CanonicalEvent{Kind: EventTextDelta, Text: txt})
								}
							}
							if fc, ok := pm["functionCall"].(map[string]any); ok {
								argsB, _ := json.Marshal(fc["args"])
								events = append(events, CanonicalEvent{
									Kind:      EventToolCallDelta,
									ToolIndex: idx,
									ToolID:    "call_" + strField(fc["name"]),
									ToolName:  strField(fc["name"]),
									ToolArgs:  string(argsB),
								})
							}
						}
					}
				}
				if fr := strField(c0["finishReason"]); fr != "" {
					events = append(events, CanonicalEvent{Kind: EventFinish, StopReason: normalizeStopReason(fr)})
				}
			}
		}
	}
	return events
}
