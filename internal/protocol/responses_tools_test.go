package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestResponsesToolHistory(t *testing.T) {
	raw := []byte(`{"model":"public","instructions":"base","top_p":0.8,"tools":[{"type":"function","name":"find","description":"Lookup","parameters":{"type":"object"}}],"input":[{"role":"developer","content":"rules"},{"role":"user","content":"look up"},{"type":"function_call","id":"fc_a","call_id":"call_a","name":"find","arguments":"{}"},{"type":"reasoning","summary":[]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Checking both"}]},{"type":"function_call","id":"fc_b","name":"find","arguments":"{}"},{"type":"function_call_output","call_id":"call_a","output":"first"},{"type":"reasoning"},{"type":"function_call_output","call_id":"fc_b","output":[{"type":"input_text","text":"second"},{"type":"input_text","text":"part"}]}]}`)
	req, err := DecodeRequest(domain.ProtocolOpenAIResponses, raw, "", false)
	if err != nil {
		t.Fatal(err)
	}
	body, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream")
	if err != nil {
		t.Fatal(err)
	}
	var chat struct {
		Messages []struct {
			Role       string
			Content    string
			ToolCallID string                `json:"tool_call_id"`
			ToolCalls  []struct{ ID string } `json:"tool_calls"`
		}
	}
	if err := json.Unmarshal(body, &chat); err != nil {
		t.Fatal(err)
	}
	m := chat.Messages
	if len(m) != 5 || m[0].Role != "system" || m[0].Content != "base\nrules" || m[1].Role != "user" ||
		m[2].Role != "assistant" || m[2].Content != "Checking both" || len(m[2].ToolCalls) != 2 || m[2].ToolCalls[0].ID != "call_a" || m[2].ToolCalls[1].ID != "fc_b" ||
		m[3].Role != "tool" || m[3].ToolCallID != "call_a" || m[3].Content != "first" ||
		m[4].Role != "tool" || m[4].ToolCallID != "fc_b" || m[4].Content != "second\npart" {
		t.Fatalf("invalid Chat history: %s", body)
	}
	encoded, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "upstream")
	if err != nil {
		t.Fatal(err)
	}
	var responses struct {
		Input []map[string]any
		Tools []map[string]any
		TopP  float64 `json:"top_p"`
	}
	if err := json.Unmarshal(encoded, &responses); err != nil {
		t.Fatal(err)
	}
	x := responses.Input
	if len(x) != 6 || x[0]["role"] != "user" || x[1]["type"] != "function_call" || x[1]["arguments"] != "{}" ||
		x[2]["content"] != "Checking both" || x[3]["call_id"] != "fc_b" ||
		x[4]["type"] != "function_call_output" || x[4]["call_id"] != "call_a" ||
		x[5]["output"] != "second\npart" || responses.TopP != 0.8 || len(responses.Tools) != 1 ||
		responses.Tools[0]["name"] != "find" || responses.Tools[0]["description"] != "Lookup" ||
		responses.Tools[0]["parameters"] == nil || responses.Tools[0]["type"] != "function" {
		t.Fatalf("invalid Responses history: %s", encoded)
	}
}

func TestResponsesGeminiHistoryAndMixedChatResult(t *testing.T) {
	raw := []byte(`{"tools":[{"functionDeclarations":[{"name":"find","parameters":{"type":"object"}}]}],"contents":[{"role":"model","parts":[{"functionCall":{"name":"find","args":{"n":1}}},{"functionCall":{"name":"find","args":{"n":2}}}]},{"role":"user","parts":[{"functionResponse":{"name":"find","response":{"value":1}}},{"functionResponse":{"name":"find","response":{"value":2}}},{"text":"compare them"}]}]}`)
	req, err := DecodeRequest(domain.ProtocolGemini, raw, "public", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Tools) != 1 || len(req.Messages) != 2 || len(req.Messages[0].Parts) != 2 || len(req.Messages[1].Parts) != 3 {
		t.Fatalf("lost Gemini declarations or parts: %+v", req)
	}
	calls, results := req.Messages[0].Parts, req.Messages[1].Parts
	if calls[0].ToolCallID == "" || calls[0].ToolCallID == calls[1].ToolCallID ||
		results[0].ToolCallID != calls[0].ToolCallID || results[1].ToolCallID != calls[1].ToolCallID {
		t.Fatalf("incorrect Gemini call correlation: %+v / %+v", calls, results)
	}
	chat, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream")
	if err != nil || !strings.Contains(string(chat), `"content":"compare them","role":"user"`) {
		t.Fatalf("missing text after tool results: %s (%v)", chat, err)
	}
}

func TestResponsesToolStreamLifecycle(t *testing.T) {
	const chat = `{"choices":[{"delta":{"content":"Looking up","tool_calls":[{"index":7,"id":"call_a","function":{"name":"find","arguments":""}},{"index":2,"id":"call_b","function":{"name":"find","arguments":"{"}}]}}]}
{"choices":[{"delta":{"tool_calls":[{"index":7,"function":{"arguments":"{}"}},{"index":2,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":8,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":2},"completion_tokens_details":{"reasoning_tokens":1}}}`
	const anthropic = `{"type":"content_block_start","index":7,"content_block":{"type":"tool_use","id":"call_a","name":"find","input":{}}}
{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"call_b","name":"find","input":{}}}
{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}
{"type":"content_block_delta","index":7,"delta":{"type":"input_json_delta","partial_json":"{}"}}
{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":6,"cache_read_input_tokens":2,"output_tokens":3}}`
	const gemini = `{"candidates":[{"content":{"parts":[{"functionCall":{"id":"call_a","name":"find"}}]}}]}
{"candidates":[{"content":{"parts":[{"functionCall":{"name":"find","args":{}}},{"functionCall":{"id":"call_a","name":"find","args":{}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":8,"cachedContentTokenCount":2,"candidatesTokenCount":3}}`
	const bedrock = `contentBlockStart|{"contentBlockIndex":7,"start":{"toolUse":{"toolUseId":"call_a","name":"find"}}}
contentBlockStart|{"contentBlockIndex":2,"start":{"toolUse":{"toolUseId":"call_b","name":"find"}}}
contentBlockDelta|{"contentBlockIndex":2,"delta":{"toolUse":{"input":"{}"}}}
contentBlockDelta|{"contentBlockIndex":7,"delta":{"toolUse":{"input":"{}"}}}
messageStop|{"stopReason":"tool_use"}
metadata|{"usage":{"inputTokens":6,"cacheReadInputTokens":2,"outputTokens":3}}`
	for _, tc := range []struct {
		proto domain.ProtocolType
		input string
		first int
	}{
		{domain.ProtocolOpenAIChat, chat, 1},
		{domain.ProtocolAnthropic, anthropic, 0},
		{domain.ProtocolGemini, gemini, 0},
		{protocolBedrockConverse, bedrock, 0},
	} {
		t.Run(string(tc.proto), func(t *testing.T) {
			var input, output bytes.Buffer
			for _, line := range strings.Split(tc.input, "\n") {
				if event, data, ok := strings.Cut(line, "|"); ok {
					fmt.Fprintf(&input, "event: %s\n", event)
					line = data
				}
				fmt.Fprintf(&input, "data: %s\n\n", line)
			}
			_, err := RelayStream(t.Context(), &output, nil, &input, domain.ProtocolOpenAIResponses, tc.proto, "public", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			type item struct {
				ID, Type, Name, Arguments, Status string
				CallID                            string `json:"call_id"`
				Content                           []struct{ Text string }
			}
			type frame struct {
				Type             string
				Item             item
				ItemID           string `json:"item_id"`
				Index            int    `json:"output_index"`
				Delta, Arguments string
				Response         struct {
					Model  string
					Output []item
					Usage  map[string]json.RawMessage
				}
			}
			var frames []frame
			if err := ReadSSEFrames(&output, func(f SSEFrame) error {
				var parsed frame
				if err := json.Unmarshal([]byte(f.Data), &parsed); err != nil {
					return err
				}
				frames = append(frames, parsed)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			last := frames[len(frames)-1]
			if last.Type != "response.completed" || last.Response.Model != "public" || len(last.Response.Output) != tc.first+2 ||
				string(last.Response.Usage["total_tokens"]) != "11" || last.Response.Usage["input_tokens_details"] == nil ||
				last.Response.Usage["output_tokens_details"] == nil {
				t.Fatalf("incomplete terminal payload: %+v", last)
			}
			if tc.first == 1 {
				msg := last.Response.Output[0]
				if msg.Type != "message" || msg.ID == "" || msg.Status != "completed" || len(msg.Content) != 1 || msg.Content[0].Text != "Looking up" {
					t.Fatalf("invalid message item: %+v", msg)
				}
			}
			var closed []int
			for _, f := range frames {
				if f.Type == "response.output_item.done" && f.Item.Type == "function_call" {
					closed = append(closed, f.Index)
				}
			}
			if !reflect.DeepEqual(closed, []int{tc.first, tc.first + 1}) {
				t.Fatalf("function calls closed out of order: %v", closed)
			}
			for idx, completed := range last.Response.Output[tc.first:] {
				index := idx + tc.first
				if completed.ID == "" || completed.CallID == "" || completed.Name != "find" || completed.Arguments != "{}" ||
					completed.Status != "completed" || (idx == 1 && completed.CallID == last.Response.Output[tc.first].CallID) {
					t.Fatalf("invalid function output %d: %+v", index, completed)
				}
				var lifecycle []string
				var deltas string
				for _, f := range frames {
					if f.Index != index {
						continue
					}
					switch f.Type {
					case "response.output_item.added":
						if f.Item.ID != completed.ID || f.Item.CallID != completed.CallID || f.Item.Name != "find" || f.Item.Arguments != "" || f.Item.Status != "in_progress" {
							t.Fatalf("invalid added item: %+v", f.Item)
						}
					case "response.function_call_arguments.delta":
						if f.ItemID != completed.ID {
							t.Fatalf("delta item_id = %q, want %q", f.ItemID, completed.ID)
						}
						deltas += f.Delta
						continue
					case "response.function_call_arguments.done":
						if f.ItemID != completed.ID || f.Arguments != "{}" || deltas != "{}" {
							t.Fatalf("invalid argument completion: %+v, deltas %q", f, deltas)
						}
					case "response.output_item.done":
						if !reflect.DeepEqual(f.Item, completed) {
							t.Fatalf("done item differs from terminal: %+v", f.Item)
						}
					default:
						continue
					}
					lifecycle = append(lifecycle, f.Type)
					if f.Type == "response.output_item.added" && deltas != "" {
						t.Fatal("argument delta emitted before item creation")
					}
				}
				want := []string{"response.output_item.added", "response.function_call_arguments.done", "response.output_item.done"}
				if !reflect.DeepEqual(lifecycle, want) {
					t.Fatalf("incomplete lifecycle: %v", lifecycle)
				}
			}
		})
	}
}

func TestResponsesSourceInitialArgumentsAndItemIDFallback(t *testing.T) {
	const input = `data: {"type":"response.output_text.delta","delta":"Looking up"}

data: {"type":"response.output_item.added","output_index":1,"item":{"id":"fc_fallback","type":"function_call","name":"find","arguments":"{\"n\":"}}

data: {"type":"response.output_item.added","output_index":2,"item":{"id":"fc_explicit","call_id":"call_other","type":"function_call","name":"find","arguments":"{}"}}

data: {"type":"response.output_item.done","output_index":1,"item":{"id":"fc_fallback","type":"function_call","name":"find","arguments":"{\"n\":1}"}}

data: {"type":"response.completed","response":{"usage":{"input_tokens":8,"output_tokens":3}}}

`
	var output bytes.Buffer
	_, err := RelayStream(t.Context(), &output, nil, strings.NewReader(input), domain.ProtocolOpenAIChat,
		domain.ProtocolOpenAIResponses, "public", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"finish_reason":"tool_calls"`) {
		t.Fatalf("lost Chat tool finish reason: %s", &output)
	}
	metrics, err := RelayStream(t.Context(), &bytes.Buffer{}, nil, &output, domain.ProtocolOpenAIChat,
		domain.ProtocolOpenAIChat, "public", time.Now())
	if err != nil || len(metrics.ToolCalls) != 2 {
		t.Fatalf("invalid Chat stream: %+v (%v)", metrics.ToolCalls, err)
	}
	a, b := metrics.ToolCalls[0], metrics.ToolCalls[1]
	if a == nil || b == nil || a.ID != "fc_fallback" || a.Arguments != `{"n":1}` || b.ID != "call_other" || b.Arguments != "{}" {
		t.Fatalf("wrong Chat tool slots: %+v %+v", a, b)
	}
}
