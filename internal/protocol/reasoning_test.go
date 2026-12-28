package protocol

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestReasoningCrossProtocolMapping(t *testing.T) {
	t.Run("anthropic_to_responses_chat_gemini_matrix", func(t *testing.T) {
		cases := []struct {
			name             string
			body             string
			wantResponsesEff string
			wantChatEff      string
			wantGeminiBudget int64
		}{
			{
				name:             "disabled",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "none",
				wantChatEff:      "none",
				wantGeminiBudget: 0,
			},
			{
				name:             "budget_low",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "low",
				wantChatEff:      "low",
				wantGeminiBudget: 2048,
			},
			{
				name:             "budget_medium",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"enabled","budget_tokens":8192},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "medium",
				wantChatEff:      "medium",
				wantGeminiBudget: 8192,
			},
			{
				name:             "budget_high",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"enabled","budget_tokens":16000},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "high",
				wantChatEff:      "high",
				wantGeminiBudget: 16000,
			},
			{
				name:             "adaptive_with_max_effort_normalized_to_high",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"adaptive"},"output_config":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "high",
				wantChatEff:      "high",
				wantGeminiBudget: 16384,
			},
			{
				name:             "adaptive_default_medium",
				body:             `{"model":"m","max_tokens":32000,"thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "medium",
				wantChatEff:      "medium",
				wantGeminiBudget: 8192,
			},
			{
				name:             "output_config_effort_only",
				body:             `{"model":"m","max_tokens":32000,"output_config":{"effort":"low"},"messages":[{"role":"user","content":"hi"}]}`,
				wantResponsesEff: "low",
				wantChatEff:      "low",
				wantGeminiBudget: 2048,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req, err := DecodeRequest(domain.ProtocolAnthropic, []byte(tc.body), "", false)
				if err != nil {
					t.Fatalf("DecodeRequest: %v", err)
				}
				if req.Reasoning == nil {
					t.Fatalf("expected Reasoning parsed from %s", tc.body)
				}

				respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(responses): %v", err)
				}
				var respObj map[string]any
				if err := json.Unmarshal(respWire, &respObj); err != nil {
					t.Fatal(err)
				}
				rField, _ := respObj["reasoning"].(map[string]any)
				if got := strField(rField["effort"]); got != tc.wantResponsesEff {
					t.Fatalf("responses reasoning.effort = %q, want %q (%s)", got, tc.wantResponsesEff, respWire)
				}

				chatWire, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(chat): %v", err)
				}
				var chatObj map[string]any
				if err := json.Unmarshal(chatWire, &chatObj); err != nil {
					t.Fatal(err)
				}
				if got := strField(chatObj["reasoning_effort"]); got != tc.wantChatEff {
					t.Fatalf("chat reasoning_effort = %q, want %q (%s)", got, tc.wantChatEff, chatWire)
				}

				gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(gemini): %v", err)
				}
				var gemObj map[string]any
				if err := json.Unmarshal(gemWire, &gemObj); err != nil {
					t.Fatal(err)
				}
				gc, _ := gemObj["generationConfig"].(map[string]any)
				tcObj, _ := gc["thinkingConfig"].(map[string]any)
				if tcObj == nil {
					t.Fatalf("missing Gemini thinkingConfig: %s", gemWire)
				}
				if got := int64Field(tcObj["thinkingBudget"]); got != tc.wantGeminiBudget {
					t.Fatalf("gemini thinkingBudget = %d, want %d (%s)", got, tc.wantGeminiBudget, gemWire)
				}
			})
		}
	})

	t.Run("reverse_decode_from_openai_and_gemini_to_anthropic", func(t *testing.T) {
		// OpenAI Responses reasoning.effort=none -> Anthropic thinking.type=disabled
		req, err := DecodeRequest(domain.ProtocolOpenAIResponses, []byte(`{"model":"m","input":"hi","reasoning":{"effort":"none"}}`), "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("decode responses none: %+v %v", req.Reasoning, err)
		}
		anthWire, err := EncodeRequest(domain.ProtocolAnthropic, req, "claude")
		if err != nil || !strings.Contains(string(anthWire), `"thinking":{"type":"disabled"}`) {
			t.Fatalf("encode anthropic disabled: %s %v", anthWire, err)
		}

		// OpenAI Chat reasoning_effort=high -> Anthropic adaptive + output_config.effort=high
		req, err = DecodeRequest(domain.ProtocolOpenAIChat, []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"high"}`), "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Effort != "high" {
			t.Fatalf("decode chat high: %+v %v", req.Reasoning, err)
		}
		anthWire, err = EncodeRequest(domain.ProtocolAnthropic, req, "claude")
		if err != nil || !strings.Contains(string(anthWire), `"thinking":{"type":"adaptive"}`) || !strings.Contains(string(anthWire), `"output_config":{"effort":"high"}`) {
			t.Fatalf("encode anthropic high: %s %v", anthWire, err)
		}

		// Gemini thinkingBudget=4096 -> Anthropic enabled + budget_tokens=4096
		req, err = DecodeRequest(domain.ProtocolGemini, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":16384,"thinkingConfig":{"thinkingBudget":4096}}}`), "gemini-2.5", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.BudgetTokens != 4096 {
			t.Fatalf("decode gemini budget: %+v %v", req.Reasoning, err)
		}
		anthWire, err = EncodeRequest(domain.ProtocolAnthropic, req, "claude")
		if err != nil || !strings.Contains(string(anthWire), `"budget_tokens":4096`) {
			t.Fatalf("encode anthropic from gemini budget: %s %v", anthWire, err)
		}

		// Gemini thinkingBudget=0 -> OpenAI Responses effort=none
		req, err = DecodeRequest(domain.ProtocolGemini, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`), "gemini-2.5", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("decode gemini budget 0: %+v %v", req.Reasoning, err)
		}
		respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "r-model")
		if err != nil || !strings.Contains(string(respWire), `"reasoning":{"effort":"none"}`) {
			t.Fatalf("encode responses from gemini 0: %s %v", respWire, err)
		}
	})

	t.Run("default_medium_convergence_guards_non_reasoning_models", func(t *testing.T) {
		raw := []byte(`{"model":"deepseek-v4.1-flash","max_tokens":32000,"messages":[{"role":"user","content":"solve"}]}`)
		req, err := DecodeRequest(domain.ProtocolAnthropic, raw, "", false)
		if err != nil {
			t.Fatal(err)
		}

		// Ordinary non-reasoning model: MUST NOT inject reasoning_effort or reasoning.
		chatNoCap, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "gpt-4o-mini")
		if err != nil || strings.Contains(string(chatNoCap), "reasoning") {
			t.Fatalf("non-reasoning chat model polluted with reasoning field: %s %v", chatNoCap, err)
		}
		respNoCap, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "gpt-4o-mini")
		if err != nil || strings.Contains(string(respNoCap), "reasoning") {
			t.Fatalf("non-reasoning responses model polluted with reasoning field: %s %v", respNoCap, err)
		}

		// Reasoning-capable model with MaxTokens >= 16384: converges to effort=medium.
		if !ModelSupportsReasoning(`{"reasoning":true}`) || ModelSupportsReasoning(`{}`) || ModelSupportsReasoning(`{"reasoning":false}`) {
			t.Fatal("ModelSupportsReasoning returned wrong value")
		}
		req.ModelSupportsReasoning = true
		respWithCap, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "deepseek-v4.1-flash")
		if err != nil || !strings.Contains(string(respWithCap), `"reasoning":{"effort":"medium"}`) {
			t.Fatalf("reasoning model failed default medium convergence: %s %v", respWithCap, err)
		}

		// Small MaxTokens (< 16384) does not inject unsolicited effort.
		small := req
		small.MaxTokens = 4096
		respSmall, err := EncodeRequest(domain.ProtocolOpenAIResponses, small, "deepseek-v4.1-flash")
		if err != nil || strings.Contains(string(respSmall), "reasoning") {
			t.Fatalf("small max_tokens should not trigger default convergence: %s %v", respSmall, err)
		}
	})

	t.Run("never_fabricates_historical_reasoning_items_in_responses_input", func(t *testing.T) {
		raw := []byte(`{"model":"m","max_tokens":32000,"thinking":{"type":"enabled","budget_tokens":4096},"messages":[{"role":"user","content":"q1"},{"role":"assistant","content":[{"type":"thinking","thinking":"old chain of thought","signature":"sig1"},{"type":"text","text":"a1"}]},{"role":"user","content":"q2"}]}`)
		req, err := DecodeRequest(domain.ProtocolAnthropic, raw, "", false)
		if err != nil {
			t.Fatal(err)
		}
		wire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "deepseek-v4.1-flash")
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Input []map[string]any `json:"input"`
		}
		if err := json.Unmarshal(wire, &payload); err != nil {
			t.Fatal(err)
		}
		for _, item := range payload.Input {
			if strField(item["type"]) == "reasoning" {
				t.Fatalf("fabricated historical reasoning item in Responses input: %s", wire)
			}
		}
		if strings.Contains(string(wire), "old chain of thought") {
			t.Fatalf("historical thinking text leaked into Responses input: %s", wire)
		}
	})
}

func TestResponsesReasoningDeltaNonStreamDecodeAndAnthropicUsage(t *testing.T) {
	t.Run("nonstream_responses_reasoning_item_and_anthropic_output_tokens", func(t *testing.T) {
		raw := []byte(`{
			"id":"resp_1",
			"object":"response",
			"status":"completed",
			"model":"up-r1",
			"output":[
				{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"brief summary"}],"content":[{"type":"reasoning_text","text":"detailed chain"}]},
				{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"final answer"}]}
			],
			"usage":{
				"input_tokens":1000,
				"output_tokens":32233,
				"input_tokens_details":{"cached_tokens":800},
				"output_tokens_details":{"reasoning_tokens":32000}
			}
		}`)
		canon, err := DecodeResponse(domain.ProtocolOpenAIResponses, raw)
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if canon.Usage.InputTokens != 200 || canon.Usage.CachedInputTokens != 800 || canon.Usage.OutputTokens != 233 || canon.Usage.ReasoningTokens != 32000 {
			t.Fatalf("unexpected usage: %+v", canon.Usage)
		}
		var thinkings, texts []string
		for _, p := range canon.Parts {
			switch p.Type {
			case "thinking":
				thinkings = append(thinkings, p.Text)
			case "text":
				texts = append(texts, p.Text)
			}
		}
		if strings.Join(thinkings, "|") != "brief summary|detailed chain" || strings.Join(texts, "") != "final answer" {
			t.Fatalf("unexpected parts: %+v", canon.Parts)
		}

		anthRaw, err := EncodeResponse(domain.ProtocolAnthropic, canon, "deepseek-v4.1-flash")
		if err != nil {
			t.Fatalf("EncodeResponse(anthropic): %v", err)
		}
		var anthObj struct {
			Content []map[string]any `json:"content"`
			Usage   map[string]any   `json:"usage"`
		}
		if err := json.Unmarshal(anthRaw, &anthObj); err != nil {
			t.Fatal(err)
		}
		if got := int64Field(anthObj.Usage["output_tokens"]); got != 32233 {
			t.Fatalf("anthropic non-stream output_tokens = %d, want 32233 (%s)", got, anthRaw)
		}
		if len(anthObj.Content) < 2 || strField(anthObj.Content[0]["type"]) != "thinking" {
			t.Fatalf("missing thinking block in Anthropic response: %s", anthRaw)
		}
	})

	t.Run("stream_reasoning_text_delta_and_anthropic_output_tokens", func(t *testing.T) {
		sse := strings.Join([]string{
			"event: response.reasoning_text.delta",
			`data: {"type":"response.reasoning_text.delta","delta":"step 1. "}`,
			"",
			"event: response.reasoning_summary_text.delta",
			`data: {"type":"response.reasoning_summary_text.delta","delta":"step 2."}`,
			"",
			"event: response.output_text.delta",
			`data: {"type":"response.output_text.delta","delta":"done"}`,
			"",
			"event: response.completed",
			`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":100,"output_tokens":550,"output_tokens_details":{"reasoning_tokens":500}}}}`,
			"",
			"",
		}, "\n")
		var out bytes.Buffer
		metrics, err := RelayStream(t.Context(), &out, nil, strings.NewReader(sse),
			domain.ProtocolAnthropic, domain.ProtocolOpenAIResponses, "deepseek-v4.1-flash", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		if metrics.EmittedThinking.String() != "step 1. step 2." || metrics.EmittedText.String() != "done" {
			t.Fatalf("emitted thinking=%q text=%q", metrics.EmittedThinking.String(), metrics.EmittedText.String())
		}
		if metrics.LastEvent != "response.completed" || metrics.BytesRead != int64(len(sse)) {
			t.Fatalf("stream diagnostics mismatch: last=%q bytes=%d want=%d", metrics.LastEvent, metrics.BytesRead, len(sse))
		}
		wire := out.String()
		if !strings.Contains(wire, `"thinking":"step 1. "`) || !strings.Contains(wire, `"thinking":"step 2."`) {
			t.Fatalf("missing thinking_delta frames: %s", wire)
		}
		if !strings.Contains(wire, `"output_tokens":550`) {
			t.Fatalf("anthropic message_delta output_tokens missing reasoning_tokens: %s", wire)
		}
	})

	t.Run("anthropic_stream_abort_closes_open_block_before_api_error", func(t *testing.T) {
		truncated := "event: response.reasoning_text.delta\ndata: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"thinking...\"}\n\n"
		var out bytes.Buffer
		metrics, err := RelayStream(t.Context(), &out, nil, strings.NewReader(truncated),
			domain.ProtocolAnthropic, domain.ProtocolOpenAIResponses, "deepseek-v4.1-flash", time.Now())
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if metrics.Finished || len(metrics.OpenAnthropicBlocks) != 1 || metrics.OpenAnthropicBlocks[0] != 0 {
			t.Fatalf("expected open block [0], got finished=%t open=%v", metrics.Finished, metrics.OpenAnthropicBlocks)
		}
		if metrics.LastEvent != "response.reasoning_text.delta" {
			t.Fatalf("last event = %q", metrics.LastEvent)
		}
		if err := WriteStreamErrorFrame(&out, nil, domain.ProtocolAnthropic, metrics.OpenAnthropicBlocks, "upstream_stream_error", "upstream stream ended unexpectedly"); err != nil {
			t.Fatalf("WriteStreamErrorFrame: %v", err)
		}
		wire := out.String()
		stopIdx := strings.Index(wire, "event: content_block_stop\ndata: {\"index\":0,\"type\":\"content_block_stop\"}")
		errIdx := strings.Index(wire, "event: error\ndata: ")
		if stopIdx < 0 || errIdx < 0 || stopIdx >= errIdx {
			t.Fatalf("expected content_block_stop before error event:\n%s", wire)
		}
		if !strings.Contains(wire, `"type":"api_error"`) || !strings.Contains(wire, `"type":"error"`) {
			t.Fatalf("invalid Anthropic error payload:\n%s", wire)
		}
	})
}

func TestOpenAIChatThinkingAndEnableThinkingCompatibility(t *testing.T) {
	t.Run("cross_protocol_translation_matrix", func(t *testing.T) {
		cases := []struct {
			name             string
			body             string
			wantResponsesEff string
			wantAnthType     string
			wantAnthBudget   int64
			wantGeminiBudget int64
		}{
			{
				name:             "thinking_disabled",
				body:             `{"model":"deepseek-v4.1-flash","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "none",
				wantAnthType:     "disabled",
				wantGeminiBudget: 0,
			},
			{
				name:             "thinking_enabled_with_budget",
				body:             `{"model":"deepseek-v4.1-flash","max_tokens":16384,"thinking":{"type":"enabled","budget_tokens":4096},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "medium",
				wantAnthType:     "enabled",
				wantAnthBudget:   4096,
				wantGeminiBudget: 4096,
			},
			{
				name:             "thinking_enabled_zero_budget_disables",
				body:             `{"model":"deepseek-v4.1-flash","thinking":{"type":"enabled","budget_tokens":0},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "none",
				wantAnthType:     "disabled",
				wantGeminiBudget: 0,
			},
			{
				name:             "thinking_adaptive",
				body:             `{"model":"deepseek-v4.1-flash","thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "medium",
				wantAnthType:     "adaptive",
				wantGeminiBudget: 8192,
			},
			{
				name:             "thinking_budget_only",
				body:             `{"model":"deepseek-v4.1-flash","max_tokens":16384,"thinking":{"budget_tokens":2048},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "low",
				wantAnthType:     "enabled",
				wantAnthBudget:   2048,
				wantGeminiBudget: 2048,
			},
			{
				name:             "enable_thinking_false",
				body:             `{"model":"deepseek-v4.1-flash","enable_thinking":false,"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "none",
				wantAnthType:     "disabled",
				wantGeminiBudget: 0,
			},
			{
				name:             "enable_thinking_true_with_budget",
				body:             `{"model":"deepseek-v4.1-flash","max_tokens":16384,"enable_thinking":true,"thinking_budget":12000,"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "high",
				wantAnthType:     "enabled",
				wantAnthBudget:   12000,
				wantGeminiBudget: 12000,
			},
			{
				name:             "chat_template_kwargs_enable_thinking_false",
				body:             `{"model":"deepseek-v4.1-flash","chat_template_kwargs":{"enable_thinking":false},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "none",
				wantAnthType:     "disabled",
				wantGeminiBudget: 0,
			},
			{
				name:             "chat_template_kwargs_enable_thinking_true_with_budget",
				body:             `{"model":"deepseek-v4.1-flash","max_tokens":16384,"thinking_budget":3000,"chat_template_kwargs":{"enable_thinking":true},"messages":[{"role":"user","content":"Hello"}]}`,
				wantResponsesEff: "medium",
				wantAnthType:     "enabled",
				wantAnthBudget:   3000,
				wantGeminiBudget: 3000,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req, err := DecodeRequest(domain.ProtocolOpenAIChat, []byte(tc.body), "", false)
				if err != nil {
					t.Fatalf("DecodeRequest: %v", err)
				}
				if req.Reasoning == nil {
					t.Fatalf("expected Reasoning parsed from %s", tc.body)
				}

				respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(responses): %v", err)
				}
				var respObj map[string]any
				if err := json.Unmarshal(respWire, &respObj); err != nil {
					t.Fatal(err)
				}
				rField, _ := respObj["reasoning"].(map[string]any)
				if got := strField(rField["effort"]); got != tc.wantResponsesEff {
					t.Fatalf("responses reasoning.effort = %q, want %q (%s)", got, tc.wantResponsesEff, respWire)
				}

				anthWire, err := EncodeRequest(domain.ProtocolAnthropic, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(anthropic): %v", err)
				}
				var anthObj map[string]any
				if err := json.Unmarshal(anthWire, &anthObj); err != nil {
					t.Fatal(err)
				}
				tField, _ := anthObj["thinking"].(map[string]any)
				if got := strField(tField["type"]); got != tc.wantAnthType {
					t.Fatalf("anthropic thinking.type = %q, want %q (%s)", got, tc.wantAnthType, anthWire)
				}
				if tc.wantAnthBudget > 0 {
					if got := int64Field(tField["budget_tokens"]); got != tc.wantAnthBudget {
						t.Fatalf("anthropic budget_tokens = %d, want %d (%s)", got, tc.wantAnthBudget, anthWire)
					}
				}

				gemWire, err := EncodeRequest(domain.ProtocolGemini, req, "up-model")
				if err != nil {
					t.Fatalf("EncodeRequest(gemini): %v", err)
				}
				var gemObj map[string]any
				if err := json.Unmarshal(gemWire, &gemObj); err != nil {
					t.Fatal(err)
				}
				gc, _ := gemObj["generationConfig"].(map[string]any)
				tcObj, _ := gc["thinkingConfig"].(map[string]any)
				if tcObj == nil {
					t.Fatalf("missing Gemini thinkingConfig: %s", gemWire)
				}
				if got := int64Field(tcObj["thinkingBudget"]); got != tc.wantGeminiBudget {
					t.Fatalf("gemini thinkingBudget = %d, want %d (%s)", got, tc.wantGeminiBudget, gemWire)
				}
			})
		}
	})

	t.Run("priority_order_and_non_bool_guards", func(t *testing.T) {
		// Priority 1 (reasoning_effort) beats thinking, enable_thinking, chat_template_kwargs.
		req, err := DecodeRequest(domain.ProtocolOpenAIChat, []byte(`{
			"model":"m","messages":[{"role":"user","content":"hi"}],
			"reasoning_effort":"low",
			"thinking":{"type":"disabled"},
			"enable_thinking":false,
			"chat_template_kwargs":{"enable_thinking":false}
		}`), "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "enabled" || req.Reasoning.Effort != "low" {
			t.Fatalf("priority 1 failed: %+v err=%v", req.Reasoning, err)
		}

		// Priority 2 (thinking) beats enable_thinking and chat_template_kwargs.
		req, err = DecodeRequest(domain.ProtocolOpenAIChat, []byte(`{
			"model":"m","messages":[{"role":"user","content":"hi"}],
			"thinking":{"type":"disabled"},
			"enable_thinking":true,
			"chat_template_kwargs":{"enable_thinking":true}
		}`), "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("priority 2 failed: %+v err=%v", req.Reasoning, err)
		}

		// Priority 3 (enable_thinking) beats chat_template_kwargs.
		req, err = DecodeRequest(domain.ProtocolOpenAIChat, []byte(`{
			"model":"m","messages":[{"role":"user","content":"hi"}],
			"enable_thinking":true,
			"thinking_budget":4096,
			"chat_template_kwargs":{"enable_thinking":false}
		}`), "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "enabled" || req.Reasoning.BudgetTokens != 4096 {
			t.Fatalf("priority 3 failed: %+v err=%v", req.Reasoning, err)
		}

		// Missing or non-bool enable_thinking must NOT falsely disable thinking.
		req, err = DecodeRequest(domain.ProtocolOpenAIChat, []byte(`{
			"model":"m","messages":[{"role":"user","content":"hi"}],
			"enable_thinking":"false",
			"chat_template_kwargs":{"enable_thinking":0}
		}`), "", false)
		if err != nil || req.Reasoning != nil {
			t.Fatalf("non-bool enable_thinking should be ignored, got %+v err=%v", req.Reasoning, err)
		}
	})

	t.Run("same_protocol_openai_chat_passthrough_preserved", func(t *testing.T) {
		raw := []byte(`{"model":"deepseek-v4.1-flash","thinking":{"type":"disabled"},"enable_thinking":false,"messages":[{"role":"user","content":"Hello"}]}`)
		req, err := DecodeRequest(domain.ProtocolOpenAIChat, raw, "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("DecodeRequest: %+v %v", req.Reasoning, err)
		}
		prov := domain.Provider{
			ProtocolType: domain.ProtocolOpenAIChat,
			BaseURL:      "https://upstream.example.test",
		}
		body, _, _, err := PrepareInferenceUpstream(prov, req, raw, "up-deepseek", OutboundSession{})
		if err != nil {
			t.Fatalf("PrepareInferenceUpstream: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if out["model"] != "up-deepseek" {
			t.Fatalf("model not rewritten: %s", body)
		}
		if _, hasEffort := out["reasoning_effort"]; hasEffort {
			t.Fatalf("same-protocol passthrough must not inject reasoning_effort: %s", body)
		}
		thinking, _ := out["thinking"].(map[string]any)
		if strField(thinking["type"]) != "disabled" || out["enable_thinking"] != false {
			t.Fatalf("same-protocol passthrough did not preserve original fields: %s", body)
		}
	})
}
