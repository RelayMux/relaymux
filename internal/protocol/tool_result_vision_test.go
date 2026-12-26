package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func encodeTarget(t *testing.T, target domain.ProtocolType, req CanonicalRequest) ([]byte, error) {
	t.Helper()
	if target == protocolBedrockConverse {
		return encodeBedrockConverse(req)
	}
	return EncodeRequest(target, req, "upstream")
}

func TestToolResultImageMatrixAllFiveTargets(t *testing.T) {
	sources := []struct {
		name  string
		proto domain.ProtocolType
		raw   string
	}{
		{
			name:  "anthropic",
			proto: domain.ProtocolAnthropic,
			raw: `{"model":"public","messages":[` +
				`{"role":"user","content":"read screenshot"},` +
				`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"shot","input":{"path":"a.png"}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[` +
				`{"type":"text","text":"ok"},` +
				`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}` +
				`]}]}` +
				`]}`,
		},
		{
			name:  "openai_responses",
			proto: domain.ProtocolOpenAIResponses,
			raw: `{"model":"public","input":[` +
				`{"role":"user","content":"read screenshot"},` +
				`{"type":"function_call","call_id":"call_1","name":"shot","arguments":"{\"path\":\"a.png\"}"},` +
				`{"type":"function_call_output","call_id":"call_1","output":[` +
				`{"type":"input_text","text":"ok"},` +
				`{"type":"input_image","image_url":"data:image/png;base64,YWJj","detail":"auto"}` +
				`]}` +
				`]}`,
		},
		{
			name:  "openai_chat",
			proto: domain.ProtocolOpenAIChat,
			raw: `{"model":"public","messages":[` +
				`{"role":"user","content":"read screenshot"},` +
				`{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"shot","arguments":"{\"path\":\"a.png\"}"}}]},` +
				`{"role":"tool","tool_call_id":"call_1","content":[` +
				`{"type":"text","text":"ok"},` +
				`{"type":"image_url","image_url":{"url":"data:image/png;base64,YWJj"}}` +
				`]}` +
				`]}`,
		},
	}

	targets := []domain.ProtocolType{
		domain.ProtocolOpenAIResponses,
		domain.ProtocolOpenAIChat,
		domain.ProtocolAnthropic,
		domain.ProtocolGemini,
		protocolBedrockConverse,
	}

	for _, src := range sources {
		for _, dst := range targets {
			t.Run(src.name+"_to_"+string(dst), func(t *testing.T) {
				req, err := DecodeRequest(src.proto, []byte(src.raw), "public", false)
				if err != nil {
					t.Fatalf("DecodeRequest: %v", err)
				}
				tr := req.Messages[2].Parts[0]
				if tr.Type != "tool_result" || tr.ToolCallID != "call_1" || tr.Text != "ok" ||
					len(tr.ToolImages) != 1 || tr.ToolImages[0].Type != "image" || tr.ToolImages[0].ImageBase64 != "YWJj" {
					t.Fatalf("unexpected decoded tool_result: %+v", tr)
				}
				if hasImage(req.Messages[2].Parts) {
					t.Fatalf("image must not be flattened into top-level message parts: %+v", req.Messages[2].Parts)
				}

				wire, err := encodeTarget(t, dst, req)
				if err != nil {
					t.Fatalf("encode %s: %v", dst, err)
				}
				switch dst {
				case domain.ProtocolOpenAIResponses:
					var p struct {
						Input []map[string]any `json:"input"`
					}
					if err := json.Unmarshal(wire, &p); err != nil {
						t.Fatal(err)
					}
					if len(p.Input) != 4 {
						t.Fatalf("expected 4 items, got %s", wire)
					}
					if p.Input[1]["type"] != "function_call" || p.Input[2]["type"] != "function_call_output" {
						t.Fatalf("function_call and function_call_output not adjacent: %s", wire)
					}
					if out, ok := p.Input[2]["output"].(string); !ok || out != "ok" {
						t.Fatalf("function_call_output.output must be string \"ok\": %s", wire)
					}
					if p.Input[3]["role"] != "user" || !strings.Contains(string(wire), "call_1") || !strings.Contains(string(wire), "data:image/png;base64,YWJj") {
						t.Fatalf("missing hoisted user attribution/image: %s", wire)
					}
				case domain.ProtocolOpenAIChat:
					var p struct {
						Messages []map[string]any `json:"messages"`
					}
					if err := json.Unmarshal(wire, &p); err != nil {
						t.Fatal(err)
					}
					if len(p.Messages) != 4 || p.Messages[1]["role"] != "assistant" || p.Messages[2]["role"] != "tool" || p.Messages[3]["role"] != "user" {
						t.Fatalf("unexpected chat layout: %s", wire)
					}
					if content, ok := p.Messages[2]["content"].(string); !ok || content != "ok" {
						t.Fatalf("chat tool content must be string \"ok\": %s", wire)
					}
					if !strings.Contains(string(wire), "data:image/png;base64,YWJj") || !strings.Contains(string(wire), "Tool output image (call_id: call_1):") {
						t.Fatalf("missing hoisted image/label: %s", wire)
					}
				case domain.ProtocolAnthropic:
					var p struct {
						Messages []struct {
							Content []map[string]any `json:"content"`
						} `json:"messages"`
					}
					if err := json.Unmarshal(wire, &p); err != nil {
						t.Fatal(err)
					}
					blocks, ok := p.Messages[2].Content[0]["content"].([]any)
					if !ok || len(blocks) != 2 {
						t.Fatalf("expected multimodal tool_result array with 2 blocks: %s", wire)
					}
					if blocks[0].(map[string]any)["type"] != "text" || blocks[1].(map[string]any)["type"] != "image" {
						t.Fatalf("unexpected anthropic tool_result blocks: %s", wire)
					}
				case domain.ProtocolGemini:
					var p struct {
						Contents []struct {
							Role  string           `json:"role"`
							Parts []map[string]any `json:"parts"`
						} `json:"contents"`
					}
					if err := json.Unmarshal(wire, &p); err != nil {
						t.Fatal(err)
					}
					if len(p.Contents) != 3 || p.Contents[2].Role != "user" || len(p.Contents[2].Parts) != 2 {
						t.Fatalf("unexpected gemini contents: %s", wire)
					}
					if p.Contents[2].Parts[0]["functionResponse"] == nil || p.Contents[2].Parts[1]["inlineData"] == nil {
						t.Fatalf("functionResponse must precede inlineData: %s", wire)
					}
				case protocolBedrockConverse:
					var p struct {
						Messages []struct {
							Role    string           `json:"role"`
							Content []map[string]any `json:"content"`
						} `json:"messages"`
					}
					if err := json.Unmarshal(wire, &p); err != nil {
						t.Fatal(err)
					}
					trMap := p.Messages[2].Content[0]["toolResult"].(map[string]any)
					blocks := trMap["content"].([]any)
					if len(blocks) != 2 || blocks[0].(map[string]any)["text"] != "ok" || blocks[1].(map[string]any)["image"] == nil {
						t.Fatalf("unexpected bedrock toolResult content: %s", wire)
					}
				}
			})
		}
	}
}

func TestToolResultPureImageOmitsEmptyTextBlock(t *testing.T) {
	raw := `{"model":"public","messages":[` +
		`{"role":"user","content":"shot"},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"call_img","name":"shot","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_img","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}` +
		`]}]}` +
		`]}`
	req, err := DecodeRequest(domain.ProtocolAnthropic, []byte(raw), "public", false)
	if err != nil {
		t.Fatal(err)
	}

	// Anthropic: single image block, NO empty text block.
	anthWire, err := EncodeRequest(domain.ProtocolAnthropic, req, "upstream")
	if err != nil {
		t.Fatal(err)
	}
	var anth struct {
		Messages []struct {
			Content []struct {
				Content []map[string]any `json:"content"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(anthWire, &anth); err != nil {
		t.Fatal(err)
	}
	if blocks := anth.Messages[2].Content[0].Content; len(blocks) != 1 || blocks[0]["type"] != "image" {
		t.Fatalf("anthropic pure-image tool_result emitted unexpected blocks: %s", anthWire)
	}

	// Bedrock: single image block, NO empty text block.
	brWire, err := encodeBedrockConverse(req)
	if err != nil {
		t.Fatal(err)
	}
	var br struct {
		Messages []struct {
			Content []struct {
				ToolResult struct {
					Content []map[string]any `json:"content"`
				} `json:"toolResult"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(brWire, &br); err != nil {
		t.Fatal(err)
	}
	if blocks := br.Messages[2].Content[0].ToolResult.Content; len(blocks) != 1 || blocks[0]["image"] == nil {
		t.Fatalf("bedrock pure-image tool_result emitted unexpected blocks: %s", brWire)
	}

	// Responses & Chat: string "[image]" fallback + hoisted user image.
	respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "upstream")
	if err != nil || !strings.Contains(string(respWire), `"output":"[image]"`) {
		t.Fatalf("responses pure-image missing [image] fallback: %s (%v)", respWire, err)
	}
	chatWire, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream")
	if err != nil || !strings.Contains(string(chatWire), `"content":"[image]"`) {
		t.Fatalf("chat pure-image missing [image] fallback: %s (%v)", chatWire, err)
	}

	// Gemini: functionResponse.response.result == "[image]" before inlineData.
	gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "upstream")
	if err != nil || !strings.Contains(string(gemWire), `"result":"[image]"`) {
		t.Fatalf("gemini pure-image missing [image] fallback: %s (%v)", gemWire, err)
	}
}

func TestToolResultMixedOrderingAndConsecutiveMerge(t *testing.T) {
	t.Run("image_before_tool_result", func(t *testing.T) {
		raw := `{"model":"public","messages":[` +
			`{"role":"user","content":"go"},` +
			`{"role":"assistant","content":[{"type":"tool_use","id":"c1","name":"fn","input":{}}]},` +
			`{"role":"user","content":[` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}},` +
			`{"type":"tool_result","tool_use_id":"c1","content":"done"}` +
			`]}` +
			`]}`
		req, err := DecodeRequest(domain.ProtocolAnthropic, []byte(raw), "public", false)
		if err != nil {
			t.Fatal(err)
		}
		// Responses
		respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var resp struct{ Input []map[string]any }
		if err := json.Unmarshal(respWire, &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Input) != 4 || resp.Input[1]["type"] != "function_call" ||
			resp.Input[2]["type"] != "function_call_output" || resp.Input[3]["role"] != "user" {
			t.Fatalf("responses inserted user before function_call_output: %s", respWire)
		}
		// Chat
		chatWire, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var chat struct{ Messages []map[string]any }
		if err := json.Unmarshal(chatWire, &chat); err != nil {
			t.Fatal(err)
		}
		if len(chat.Messages) != 4 || chat.Messages[1]["role"] != "assistant" ||
			chat.Messages[2]["role"] != "tool" || chat.Messages[3]["role"] != "user" {
			t.Fatalf("chat inserted user before tool: %s", chatWire)
		}
		// Gemini
		gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var gem struct {
			Contents []struct {
				Parts []map[string]any `json:"parts"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(gemWire, &gem); err != nil {
			t.Fatal(err)
		}
		parts := gem.Contents[2].Parts
		if len(parts) != 2 || parts[0]["functionResponse"] == nil || parts[1]["inlineData"] == nil {
			t.Fatalf("gemini did not place functionResponse before image: %s", gemWire)
		}
	})

	t.Run("parallel_tool_results_with_interleaved_text", func(t *testing.T) {
		raw := `{"model":"public","messages":[` +
			`{"role":"user","content":"go"},` +
			`{"role":"assistant","content":[` +
			`{"type":"tool_use","id":"c1","name":"a","input":{}},` +
			`{"type":"tool_use","id":"c2","name":"b","input":{}}` +
			`]},` +
			`{"role":"user","content":[` +
			`{"type":"tool_result","tool_use_id":"c1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}]},` +
			`{"type":"text","text":"compare both"},` +
			`{"type":"tool_result","tool_use_id":"c2","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"ZGVm"}}]}` +
			`]}` +
			`]}`
		req, err := DecodeRequest(domain.ProtocolAnthropic, []byte(raw), "public", false)
		if err != nil {
			t.Fatal(err)
		}
		respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var resp struct{ Input []map[string]any }
		if err := json.Unmarshal(respWire, &resp); err != nil {
			t.Fatal(err)
		}
		// [0]user, [1]fc(c1), [2]fc(c2), [3]fco(c1), [4]fco(c2), [5]user([label c1, img1, "compare both", label c2, img2])
		if len(resp.Input) != 6 || resp.Input[3]["type"] != "function_call_output" || resp.Input[3]["call_id"] != "c1" ||
			resp.Input[4]["type"] != "function_call_output" || resp.Input[4]["call_id"] != "c2" ||
			resp.Input[5]["role"] != "user" {
			t.Fatalf("parallel function_call_output interrupted: %s", respWire)
		}
		blocks := resp.Input[5]["content"].([]any)
		if len(blocks) != 5 || blocks[2].(map[string]any)["text"] != "compare both" {
			t.Fatalf("unexpected hoisted user block order: %s", respWire)
		}

		gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var gem struct {
			Contents []struct {
				Parts []map[string]any `json:"parts"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(gemWire, &gem); err != nil {
			t.Fatal(err)
		}
		parts := gem.Contents[2].Parts
		if len(parts) != 5 || parts[0]["functionResponse"] == nil || parts[1]["functionResponse"] == nil ||
			parts[2]["inlineData"] == nil || parts[3]["text"] != "compare both" || parts[4]["inlineData"] == nil {
			t.Fatalf("gemini parallel ordering wrong: %s", gemWire)
		}
	})

	t.Run("consecutive_tool_messages_merge_into_next_user_or_flush_before_assistant", func(t *testing.T) {
		req := CanonicalRequest{Messages: []CanonicalMessage{
			{Role: "user", Parts: []CanonicalPart{{Type: "text", Text: "start"}}},
			{Role: "assistant", Parts: []CanonicalPart{
				{Type: "text", Text: "running both"},
				{Type: "tool_call", ToolCallID: "c1", ToolName: "f", Arguments: "{}"},
				{Type: "tool_call", ToolCallID: "c2", ToolName: "f", Arguments: "{}"},
			}},
			{Role: "tool", Parts: []CanonicalPart{{Type: "tool_result", ToolCallID: "c1", ToolImages: []CanonicalPart{{Type: "image", MediaType: "image/png", ImageBase64: "YWJj"}}}}},
			{Role: "tool", Parts: []CanonicalPart{{Type: "tool_result", ToolCallID: "c2", ToolImages: []CanonicalPart{{Type: "image", MediaType: "image/png", ImageBase64: "ZGVm"}}}}},
			{Role: "user", Parts: []CanonicalPart{{Type: "text", Text: "what colors?"}}},
		}}
		// Responses: single user message merged at end + PR #25 assistant output_text before function_calls
		respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var resp struct{ Input []map[string]any }
		if err := json.Unmarshal(respWire, &resp); err != nil {
			t.Fatal(err)
		}
		// [0]user("start"), [1]assistant(output_text:"running both"), [2]fc(c1), [3]fc(c2), [4]fco(c1), [5]fco(c2), [6]user(merged)
		if len(resp.Input) != 7 || !isResponsesAssistantOutputText(resp.Input[1], "running both") ||
			resp.Input[4]["type"] != "function_call_output" || resp.Input[5]["type"] != "function_call_output" ||
			resp.Input[6]["role"] != "user" {
			t.Fatalf("unexpected responses layout: %s", respWire)
		}
		if merged := resp.Input[6]["content"].([]any); len(merged) != 5 || merged[4].(map[string]any)["text"] != "what colors?" {
			t.Fatalf("expected single merged user message: %s", respWire)
		}
		// Chat: single merged user message
		chatWire, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var chat struct{ Messages []map[string]any }
		if err := json.Unmarshal(chatWire, &chat); err != nil {
			t.Fatal(err)
		}
		if len(chat.Messages) != 5 || chat.Messages[2]["role"] != "tool" || chat.Messages[3]["role"] != "tool" || chat.Messages[4]["role"] != "user" {
			t.Fatalf("unexpected chat merged layout: %s", chatWire)
		}
		// Gemini: merged single user turn with both functionResponse strictly first
		gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "upstream")
		if err != nil {
			t.Fatal(err)
		}
		var gem struct {
			Contents []struct {
				Role  string           `json:"role"`
				Parts []map[string]any `json:"parts"`
			} `json:"contents"`
		}
		if err := json.Unmarshal(gemWire, &gem); err != nil {
			t.Fatal(err)
		}
		if len(gem.Contents) != 3 || gem.Contents[2].Role != "user" || len(gem.Contents[2].Parts) != 5 ||
			gem.Contents[2].Parts[0]["functionResponse"] == nil || gem.Contents[2].Parts[1]["functionResponse"] == nil ||
			gem.Contents[2].Parts[4]["text"] != "what colors?" {
			t.Fatalf("unexpected gemini merged turn: %s", gemWire)
		}
	})
}

func TestToolResultMIMEInputFileAndSecurityBoundaries(t *testing.T) {
	// image/jpg with uppercase/whitespace normalizes to image/jpeg across all protocols including Bedrock.
	t.Run("image_jpg_normalization", func(t *testing.T) {
		cases := []struct {
			proto domain.ProtocolType
			raw   string
		}{
			{domain.ProtocolAnthropic, `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":[{"type":"image","source":{"type":"base64","media_type":" IMAGE/JPG ","data":"YWJj"}}]}]}]}`},
			{domain.ProtocolOpenAIResponses, `{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data: IMAGE/JPG ;base64,YWJj"}]}]}`},
			{domain.ProtocolOpenAIChat, `{"messages":[{"role":"tool","tool_call_id":"c","content":[{"type":"image_url","image_url":{"url":"data:image/jpg;base64,YWJj"}}]}]}`},
			{domain.ProtocolGemini, `{"contents":[{"role":"user","parts":[{"inline_data":{"mime_type":" IMAGE/JPG ","data":"YWJj"}}]}]}`},
		}
		for _, tc := range cases {
			req, err := DecodeRequest(tc.proto, []byte(tc.raw), "public", false)
			if err != nil {
				t.Fatalf("%s decode failed: %v", tc.proto, err)
			}
			var gotMedia string
			if p := req.Messages[0].Parts[0]; p.Type == "tool_result" {
				gotMedia = p.ToolImages[0].MediaType
			} else {
				gotMedia = p.MediaType
			}
			if gotMedia != "image/jpeg" {
				t.Fatalf("%s media=%q, want image/jpeg", tc.proto, gotMedia)
			}
			if _, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "upstream"); err != nil {
				t.Fatalf("%s -> chat failed: %v", tc.proto, err)
			}
			if _, err := EncodeRequest(domain.ProtocolAnthropic, req, "upstream"); err != nil {
				t.Fatalf("%s -> anthropic failed: %v", tc.proto, err)
			}
			if _, err := encodeBedrockConverse(req); err != nil {
				t.Fatalf("%s -> bedrock failed: %v", tc.proto, err)
			}
		}
	})

	// input_file / file in tool output decodes without error and fails cross-protocol encoding.
	t.Run("input_file_passthrough_only", func(t *testing.T) {
		for _, tc := range []struct {
			proto domain.ProtocolType
			raw   string
		}{
			{domain.ProtocolOpenAIResponses, `{"input":[{"type":"function_call_output","call_id":"c","output":["raw text",{"type":"input_file","file_id":"file-123"}]}]}`},
			{domain.ProtocolOpenAIChat, `{"messages":[{"role":"tool","tool_call_id":"c","content":[{"type":"output_text","text":"ok"},{"type":"file","file":{"file_id":"file-123"}}]}]}`},
		} {
			req, err := DecodeRequest(tc.proto, []byte(tc.raw), "public", false)
			if err != nil {
				t.Fatalf("%s decode failed: %v", tc.proto, err)
			}
			if req.Messages[0].Parts[0].Text == "" {
				t.Fatalf("%s lost text in tool output: %+v", tc.proto, req.Messages[0].Parts[0])
			}
			for _, dst := range []domain.ProtocolType{
				domain.ProtocolOpenAIResponses,
				domain.ProtocolOpenAIChat,
				domain.ProtocolAnthropic,
				domain.ProtocolGemini,
				protocolBedrockConverse,
			} {
				if _, err := encodeTarget(t, dst, req); !errors.Is(err, domain.ErrUnsupportedProtocol) {
					t.Fatalf("%s -> %s accepted native_media: %v", tc.proto, dst, err)
				}
			}
		}
	})

	// Security boundaries: SSRF, strict base64, ImageFileID, detail, Bedrock inline bytes, non-user Chat roles.
	t.Run("security_boundaries_preserved", func(t *testing.T) {
		for _, raw := range []string{
			`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"http://127.0.0.1/a.png"}]}]}`,
			`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,YQ==="}]}]}`,
			`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"https://images.example.test/a.png","detail":"bogus"}]}]}`,
		} {
			if _, err := DecodeRequest(domain.ProtocolOpenAIResponses, []byte(raw), "public", false); !errors.Is(err, domain.ErrInvalidConfig) {
				t.Fatalf("expected invalid config for %s, got %v", raw, err)
			}
		}
		for _, role := range []string{"assistant", "system", "developer"} {
			raw := `{"messages":[{"role":"` + role + `","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,YWJj"}}]}]}`
			if _, err := DecodeRequest(domain.ProtocolOpenAIChat, []byte(raw), "public", false); !errors.Is(err, domain.ErrUnsupportedProtocol) {
				t.Fatalf("chat role %s with image should be rejected, got %v", role, err)
			}
		}
		fileIDReq, err := DecodeRequest(domain.ProtocolOpenAIResponses,
			[]byte(`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","file_id":"file-abc"}]}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, dst := range []domain.ProtocolType{domain.ProtocolOpenAIChat, domain.ProtocolAnthropic, domain.ProtocolGemini, protocolBedrockConverse} {
			if _, err := encodeTarget(t, dst, fileIDReq); !errors.Is(err, domain.ErrUnsupportedProtocol) {
				t.Fatalf("file_id accepted for %s: %v", dst, err)
			}
		}
		highDetailReq, err := DecodeRequest(domain.ProtocolOpenAIResponses,
			[]byte(`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"data:image/png;base64,YWJj","detail":"high"}]}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		for _, dst := range []domain.ProtocolType{domain.ProtocolAnthropic, domain.ProtocolGemini, protocolBedrockConverse} {
			if _, err := encodeTarget(t, dst, highDetailReq); !errors.Is(err, domain.ErrUnsupportedProtocol) {
				t.Fatalf("detail=high accepted for %s: %v", dst, err)
			}
		}
		urlReq, err := DecodeRequest(domain.ProtocolOpenAIResponses,
			[]byte(`{"input":[{"type":"function_call_output","call_id":"c","output":[{"type":"input_image","image_url":"https://images.example.test/a.png"}]}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := encodeBedrockConverse(urlReq); !errors.Is(err, domain.ErrUnsupportedProtocol) {
			t.Fatalf("bedrock accepted URL inside tool_result: %v", err)
		}
	})

	// Empty text parts skipped when encoding multimodal arrays.
	t.Run("encode_openai_vision_skips_empty_text", func(t *testing.T) {
		msg := CanonicalMessage{
			Role: "user",
			Parts: []CanonicalPart{
				{Type: "text", Text: ""},
				{Type: "image", MediaType: "image/png", ImageBase64: "YWJj"},
			},
		}
		got, err := encodeOpenAIVisionContent(domain.ProtocolOpenAIChat, msg, "")
		if err != nil {
			t.Fatal(err)
		}
		blocks, ok := got.([]map[string]any)
		if !ok || len(blocks) != 1 || blocks[0]["type"] != "image_url" {
			t.Fatalf("expected single image_url block, got %#v", got)
		}
	})
}
