package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

const responsesToolModel = "responses-tool-fixture"

func TestResponsesToolHTTPRoundTrip(t *testing.T) {
	responses := domain.ProtocolOpenAIResponses
	chat := domain.ProtocolOpenAIChat
	for _, tc := range []struct {
		client, upstream domain.ProtocolType
		failover         bool
	}{
		{responses, chat, false},
		{chat, responses, false},
		{responses, domain.ProtocolAnthropic, false},
		{domain.ProtocolAnthropic, responses, false},
		{responses, domain.ProtocolGemini, false},
		{domain.ProtocolGemini, responses, false},
		{responses, chat, true},
		{responses, responses, false},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/stream=%t/failover=%t", tc.client, tc.upstream, stream, tc.failover), func(t *testing.T) {
				srv, st := openM1TestServer(t)
				_, key := p0aUser(t, srv)
				if _, err := st.UpsertModel(t.Context(), domain.Model{
					ID: responsesToolModel, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
					RoutingStrategy: domain.RoutingFailover, BillingMode: domain.BillingPerToken, Enabled: true,
				}); err != nil {
					t.Fatal(err)
				}

				var primaryHits atomic.Int32
				if tc.failover {
					primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						primaryHits.Add(1)
						if r.URL.Path != "/v1/responses" {
							t.Errorf("unexpected primary path: %s", r.URL.Path)
						}
						w.Header().Set("Retry-After", "60")
						w.WriteHeader(http.StatusTooManyRequests)
					}))
					defer primary.Close()
					p0aProvider(t, st, domain.Provider{Name: "primary", ProtocolType: responses, BaseURL: primary.URL}, responsesToolModel, "private-primary", 10)
				}

				var upstreamHits atomic.Int32
				type requestBody struct {
					path string
					data []byte
				}
				requests := make(chan requestBody, 2)
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if request := upstreamHits.Add(1); request <= 2 {
						requests <- requestBody{r.URL.Path, body}
						writeResponsesToolFixture(w, tc.upstream, stream, request == 2)
					} else {
						t.Errorf("unexpected upstream request %d", request)
						w.WriteHeader(http.StatusBadRequest)
					}
				}))
				defer upstream.Close()
				p0aProvider(t, st, domain.Provider{Name: "tool fixture", ProtocolType: tc.upstream, BaseURL: upstream.URL}, responsesToolModel, "private-tool-model", 20)
				gateway := httptest.NewServer(srv)
				defer gateway.Close()

				var calls []protocol.CanonicalPart
				for round := range 2 {
					body := responsesToolClientInput(t, tc.client, stream, calls)
					path := responsesToolPath(tc.client, responsesToolModel, stream)
					req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gateway.URL+path, bytes.NewReader(body))
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+key)
					req.Header.Set("Content-Type", "application/json")
					result, err := gateway.Client().Do(req)
					if err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(result.Body)
					result.Body.Close()
					if err != nil || result.StatusCode != http.StatusOK {
						t.Fatalf("round %d status %d: %s (%v)", round, result.StatusCode, data, err)
					}
					select {
					case actual := <-requests:
						if want := responsesToolPath(tc.upstream, "private-tool-model", stream); actual.path != want {
							t.Errorf("upstream path %s, want %s", actual.path, want)
						}
						assertResponsesToolRequest(t, tc.upstream, actual.data, stream, calls, tc.client == responses && tc.upstream != responses)
					default:
						t.Fatal("missing upstream request")
					}
					if tc.client == responses && tc.upstream == responses && !bytes.Contains(data, []byte(`"fixture_extension":"passthrough"`)) {
						t.Fatalf("same-protocol extension stripped: %s", data)
					}
					if bytes.Contains(data, []byte("private-tool-model")) || !bytes.Contains(data, []byte(responsesToolModel)) {
						t.Fatalf("response model was not restored: %s", data)
					}
					decoded := readResponsesToolReply(t, tc.client, stream, data)
					if round == 0 {
						calls = decoded.Parts
						if len(calls) != 2 || calls[0].ToolCallID == "" || calls[1].ToolCallID == "" || calls[0].ToolCallID == calls[1].ToolCallID ||
							calls[0].ToolName != "lookup" || calls[1].ToolName != "lookup" ||
							calls[0].Arguments != `{"slot":1}` || calls[1].Arguments != `{"slot":2}` {
							t.Fatalf("invalid first reply: %+v\n%s", decoded, data)
						}
					} else if len(decoded.Parts) != 1 || decoded.Parts[0].Text != "done" {
						t.Fatalf("invalid second reply: %+v\n%s", decoded, data)
					}
				}
				if upstreamHits.Load() != 2 || (tc.failover && primaryHits.Load() != 1) {
					t.Fatalf("wrong route attempts: primary=%d upstream=%d", primaryHits.Load(), upstreamHits.Load())
				}
			})
		}
	}
}

func responsesToolPath(proto domain.ProtocolType, model string, stream bool) string {
	switch proto {
	case domain.ProtocolOpenAIResponses:
		return "/v1/responses"
	case domain.ProtocolAnthropic:
		return "/v1/messages"
	case domain.ProtocolGemini:
		if stream {
			return "/v1beta/models/" + model + ":streamGenerateContent"
		}
		return "/v1beta/models/" + model + ":generateContent"
	default:
		return "/v1/chat/completions"
	}
}

func responsesToolClientInput(t *testing.T, proto domain.ProtocolType, stream bool, calls []protocol.CanonicalPart) []byte {
	t.Helper()
	schema := map[string]any{"type": "object", "properties": map[string]any{"slot": map[string]any{"type": "integer"}}}
	fn := map[string]any{"name": "lookup", "description": "test lookup", "parameters": schema}
	request := map[string]any{"model": responsesToolModel, "stream": stream}
	messages := []any{map[string]any{"role": "user", "content": "look up both slots"}}
	switch proto {
	case domain.ProtocolOpenAIResponses:
		fn["type"] = "function"
		request["tools"] = []any{fn}
		input := []any{map[string]any{"role": "developer", "content": "fixture rules"}, messages[0]}
		for i, call := range calls {
			input = append(input, map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_history_%d", i),
				"call_id": call.ToolCallID, "name": call.ToolName, "arguments": call.Arguments})
		}
		if len(calls) > 0 {
			input = append(input, map[string]any{"type": "reasoning", "summary": []any{}})
		}
		for i, call := range calls {
			input = append(input, map[string]any{"type": "function_call_output", "call_id": call.ToolCallID, "output": fmt.Sprintf("value-%d", i+1)})
		}
		request["input"] = input
	case domain.ProtocolAnthropic:
		request["tools"] = []any{map[string]any{"name": "lookup", "input_schema": schema}}
		request["max_tokens"] = 256
		if len(calls) > 0 {
			var assistant, user []any
			for i, call := range calls {
				assistant = append(assistant, map[string]any{"type": "tool_use", "id": call.ToolCallID,
					"name": call.ToolName, "input": json.RawMessage(call.Arguments)})
				user = append(user, map[string]any{"type": "tool_result", "tool_use_id": call.ToolCallID, "content": fmt.Sprintf("value-%d", i+1)})
			}
			messages = append(messages, map[string]any{"role": "assistant", "content": assistant}, map[string]any{"role": "user", "content": user})
		}
		request["messages"] = messages
	case domain.ProtocolGemini:
		request = map[string]any{
			"tools": []any{map[string]any{"functionDeclarations": []any{fn}}},
		}
		contents := []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": "look up both slots"}}}}
		if len(calls) > 0 {
			var assistant, user []any
			for i, call := range calls {
				assistant = append(assistant, map[string]any{"functionCall": map[string]any{
					"id": call.ToolCallID, "name": call.ToolName, "args": json.RawMessage(call.Arguments),
				}})
				user = append(user, map[string]any{"functionResponse": map[string]any{
					"id": call.ToolCallID, "name": call.ToolName, "response": map[string]any{"result": fmt.Sprintf("value-%d", i+1)},
				}})
			}
			contents = append(contents, map[string]any{"role": "model", "parts": assistant}, map[string]any{"role": "user", "parts": user})
		}
		request["contents"] = contents
	default:
		request["tools"] = []any{map[string]any{"type": "function", "function": fn}}
		if len(calls) > 0 {
			var tools []any
			for _, call := range calls {
				tools = append(tools, map[string]any{"id": call.ToolCallID, "type": "function",
					"function": map[string]any{"name": call.ToolName, "arguments": call.Arguments}})
			}
			messages = append(messages, map[string]any{"role": "assistant", "tool_calls": tools})
			for i, call := range calls {
				messages = append(messages, map[string]any{"role": "tool", "tool_call_id": call.ToolCallID, "content": fmt.Sprintf("value-%d", i+1)})
			}
		}
		request["messages"] = messages
	}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertResponsesToolRequest(t *testing.T, target domain.ProtocolType, data []byte, stream bool, calls []protocol.CanonicalPart, rules bool) {
	t.Helper()
	req, err := protocol.DecodeRequest(target, data, "private-tool-model", stream && target == domain.ProtocolGemini)
	if err != nil || req.Stream != stream || req.Model != "private-tool-model" || len(req.Tools) != 1 ||
		req.Tools[0].Name != "lookup" || req.Tools[0].Parameters == nil || (rules && req.System != "fixture rules") {
		t.Fatalf("upstream request %s: %s (%v)", target, data, err)
	}
	var history, results []protocol.CanonicalPart
	for _, msg := range req.Messages {
		for _, part := range msg.Parts {
			switch part.Type {
			case "tool_call":
				history = append(history, part)
			case "tool_result":
				results = append(results, part)
			}
		}
	}
	if len(history) != len(calls) || len(results) != len(calls) {
		t.Fatalf("missing tool history in %s: %s", target, data)
	}
	for i, call := range calls {
		if history[i].ToolCallID != call.ToolCallID || history[i].Arguments != call.Arguments ||
			results[i].ToolCallID != call.ToolCallID || !strings.Contains(results[i].Text, fmt.Sprintf("value-%d", i+1)) {
			t.Fatalf("uncorrelated tool result %d in %s: %s", i, target, data)
		}
	}
	if len(calls) != 0 && target == domain.ProtocolOpenAIChat {
		m := req.Messages
		if len(m) != 4 || m[1].Role != "assistant" || m[2].Role != "tool" || m[3].Role != "tool" {
			t.Fatalf("Chat history contains a gap between assistant and tool roles: %s", data)
		}
	}
}

func readResponsesToolReply(t *testing.T, proto domain.ProtocolType, stream bool, data []byte) protocol.CanonicalResponse {
	t.Helper()
	if !stream {
		resp, err := protocol.DecodeResponse(proto, data)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	metrics, err := protocol.RelayStream(t.Context(), io.Discard, nil, bytes.NewReader(data), proto, proto, responsesToolModel, time.Now())
	if err != nil || !metrics.Finished || !metrics.Usage.Observed {
		t.Fatalf("unusable downstream stream: %v, %s", err, data)
	}
	resp := protocol.CanonicalResponse{Usage: metrics.Usage}
	for i := range len(metrics.ToolCalls) {
		call := metrics.ToolCalls[i]
		if call == nil {
			t.Fatalf("missing streamed tool index %d: %s", i, data)
		}
		resp.Parts = append(resp.Parts, protocol.CanonicalPart{Type: "tool_call", ToolCallID: call.ID, ToolName: call.Name, Arguments: call.Arguments})
	}
	if text := metrics.EmittedText.String(); text != "" {
		resp.Parts = append(resp.Parts, protocol.CanonicalPart{Type: "text", Text: text})
	}
	return resp
}

func writeResponsesToolFixture(w http.ResponseWriter, proto domain.ProtocolType, stream, final bool) {
	const model = "private-tool-model"
	chatUsage := map[string]any{"prompt_tokens": 10, "completion_tokens": 3}
	usage := map[string]any{"input_tokens": 10, "output_tokens": 3}
	geminiUsage := map[string]any{"promptTokenCount": 10, "candidatesTokenCount": 3}
	emit := func(event string, data map[string]any) {
		raw, _ := json.Marshal(data)
		if event != "" {
			fmt.Fprintf(w, "event: %s\n", event)
		}
		fmt.Fprintf(w, "data: %s\n\n", raw)
	}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	var chatTools, responseItems, anthropicBlocks, geminiParts []map[string]any
	for i := range 2 {
		id := fmt.Sprintf("call_%d", i+1)
		args := fmt.Sprintf("{\"slot\":%d}", i+1)
		chatTools = append(chatTools, map[string]any{"type": "function", "id": id,
			"function": map[string]any{"name": "lookup", "arguments": args}})
		responseItems = append(responseItems, map[string]any{"type": "function_call", "id": fmt.Sprintf("fc_%d", i+1),
			"call_id": id, "name": "lookup", "arguments": args, "status": "completed"})
		anthropicBlocks = append(anthropicBlocks, map[string]any{"type": "tool_use", "id": id,
			"name": "lookup", "input": json.RawMessage(args)})
		geminiParts = append(geminiParts, map[string]any{"functionCall": map[string]any{"name": "lookup", "args": json.RawMessage(args)}})
	}
	switch proto {
	case domain.ProtocolOpenAIResponses:
		output := responseItems
		if final {
			output = []map[string]any{{"type": "message", "id": "msg_2", "role": "assistant", "status": "completed",
				"content": []any{map[string]any{"type": "output_text", "text": "done"}}}}
		}
		response := map[string]any{"id": "resp_fixture", "object": "response", "status": "completed", "model": model,
			"output": output, "usage": usage, "fixture_extension": "passthrough"}
		if !stream {
			_ = json.NewEncoder(w).Encode(response)
			return
		}
		if final {
			emit("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "delta": "done"})
		} else {
			for i, item := range output {
				added := map[string]any{"id": item["id"], "type": "function_call", "name": item["name"],
					"call_id": item["call_id"], "arguments": item["arguments"], "status": "in_progress"}
				emit("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": i, "item": added})
			}
			for i, item := range output {
				emit("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": i, "item": item})
			}
		}
		emit("response.completed", map[string]any{"type": "response.completed", "response": response})
	case domain.ProtocolAnthropic:
		stop := "tool_use"
		if final {
			stop = "end_turn"
			anthropicBlocks = []map[string]any{{"type": "text", "text": "done"}}
		}
		if !stream {
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "message", "model": model,
				"content": anthropicBlocks, "stop_reason": stop, "usage": usage})
			return
		}
		emit("message_start", map[string]any{"type": "message_start", "message": map[string]any{"model": model}})
		if final {
			emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0,
				"delta": map[string]any{"type": "text_delta", "text": "done"}})
		} else {
			for i, part := range anthropicBlocks {
				emit("content_block_start", map[string]any{"type": "content_block_start", "index": i,
					"content_block": map[string]any{"type": "tool_use", "id": part["id"], "name": part["name"], "input": map[string]any{}}})
				emit("content_block_delta", map[string]any{"type": "content_block_delta", "index": i,
					"delta": map[string]any{"type": "input_json_delta", "partial_json": string(part["input"].(json.RawMessage))}})
			}
		}
		emit("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": usage})
		emit("message_stop", map[string]any{"type": "message_stop"})
	case domain.ProtocolGemini:
		if final {
			geminiParts = []map[string]any{{"text": "done"}}
		}
		candidate := func(parts []map[string]any, done bool) map[string]any {
			c := map[string]any{"index": 0, "content": map[string]any{"role": "model", "parts": parts}}
			response := map[string]any{"modelVersion": model, "candidates": []any{c}}
			if done {
				c["finishReason"] = "STOP"
				response["usageMetadata"] = geminiUsage
			}
			return response
		}
		if !stream {
			_ = json.NewEncoder(w).Encode(candidate(geminiParts, true))
			return
		}
		for i := range geminiParts {
			emit("", candidate(geminiParts[i:i+1], i == len(geminiParts)-1))
		}
	default:
		stop := "tool_calls"
		message := map[string]any{"role": "assistant", "tool_calls": chatTools}
		if final {
			stop = "stop"
			message = map[string]any{"role": "assistant", "content": "done"}
		}
		if !stream {
			_ = json.NewEncoder(w).Encode(map[string]any{"model": model, "usage": chatUsage,
				"choices": []any{map[string]any{"message": message, "finish_reason": stop}}})
			return
		}
		if !final {
			deltas := make([]map[string]any, 0, len(chatTools))
			for i, tool := range chatTools {
				fn := tool["function"].(map[string]any)
				initial := map[string]any{"index": i, "type": "function", "id": tool["id"],
					"function": map[string]any{"name": fn["name"], "arguments": ""}}
				deltas = append(deltas, map[string]any{"index": i, "function": map[string]any{"arguments": fn["arguments"]}})
				emit("", map[string]any{"model": model, "choices": []any{map[string]any{
					"delta": map[string]any{"tool_calls": []any{initial}},
				}}})
			}
			message = map[string]any{"tool_calls": deltas}
		}
		emit("", map[string]any{"model": model, "usage": chatUsage,
			"choices": []any{map[string]any{"delta": message, "finish_reason": stop}}})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
}
