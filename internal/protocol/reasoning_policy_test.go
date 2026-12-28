package protocol

import (
	"encoding/json"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestParseNoThinkingSuffix(t *testing.T) {
	cases := []struct {
		in       string
		wantBase string
		wantOK   bool
	}{
		{"deepseek-v4.1-flash-nothinking", "deepseek-v4.1-flash", true},
		{"DeepSeek-V4.1-Flash-NoThinking", "DeepSeek-V4.1-Flash", true},
		{"claude-sonnet-4-6-no-thinking", "claude-sonnet-4-6", true},
		{"-nothinking", "", false},
		{"   -no-thinking", "", false},
		{"deepseek-v4.1-flash-low", "", false},
		{"deepseek-v4.1-flash-high", "", false},
		{"qwen2.5-72b", "", false},
		{"gpt-4o-2024-11-20", "", false},
	}
	for _, tc := range cases {
		base, ok := ParseNoThinkingSuffix(tc.in)
		if ok != tc.wantOK || base != tc.wantBase {
			t.Fatalf("ParseNoThinkingSuffix(%q) = (%q, %v), want (%q, %v)", tc.in, base, ok, tc.wantBase, tc.wantOK)
		}
	}
}

func TestOpenRouterReasoningObjectDecode(t *testing.T) {
	t.Run("chat_reasoning_enabled_false", func(t *testing.T) {
		raw := []byte(`{"model":"m","reasoning":{"enabled":false},"messages":[{"role":"user","content":"hi"}]}`)
		req, err := DecodeRequest(domain.ProtocolOpenAIChat, raw, "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("expected disabled, got %+v err=%v", req.Reasoning, err)
		}
	})
	t.Run("chat_reasoning_effort_none_and_max_tokens", func(t *testing.T) {
		raw := []byte(`{"model":"m","reasoning":{"effort":"none"},"messages":[{"role":"user","content":"hi"}]}`)
		req, err := DecodeRequest(domain.ProtocolOpenAIChat, raw, "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("expected disabled, got %+v err=%v", req.Reasoning, err)
		}
		raw2 := []byte(`{"model":"m","reasoning":{"max_tokens":4096},"messages":[{"role":"user","content":"hi"}]}`)
		req2, err := DecodeRequest(domain.ProtocolOpenAIChat, raw2, "", false)
		if err != nil || req2.Reasoning == nil || req2.Reasoning.Mode != "enabled" || req2.Reasoning.BudgetTokens != 4096 {
			t.Fatalf("expected enabled 4096, got %+v err=%v", req2.Reasoning, err)
		}
	})
	t.Run("responses_reasoning_enabled_false", func(t *testing.T) {
		raw := []byte(`{"model":"m","reasoning":{"enabled":false},"input":"hi"}`)
		req, err := DecodeRequest(domain.ProtocolOpenAIResponses, raw, "", false)
		if err != nil || req.Reasoning == nil || req.Reasoning.Mode != "disabled" {
			t.Fatalf("expected disabled, got %+v err=%v", req.Reasoning, err)
		}
	})
}

func TestForceDisableReasoningSameAndCrossProtocolDialects(t *testing.T) {
	// Client tries to force thinking ON with every known conflicting field AND high max_tokens.
	chatHostile := []byte(`{
		"model":"deepseek-chat",
		"max_tokens":32000,
		"reasoning_effort":"xhigh",
		"reasoning":{"effort":"high","enabled":true},
		"thinking":{"type":"enabled","budget_tokens":32000},
		"enable_thinking":true,
		"thinking_budget":16384,
		"chat_template_kwargs":{"enable_thinking":true,"thinking_budget":8192,"add_generation_prompt":true},
		"messages":[{"role":"user","content":"Translate Hello"}]
	}`)

	t.Run("same_protocol_chat_all_5_dialects", func(t *testing.T) {
		cases := []struct {
			name    string
			dialect domain.ReasoningDialect
			check   func(t *testing.T, out map[string]any)
		}{
			{
				name:    "auto_standard",
				dialect: domain.ReasoningDialectAuto,
				check: func(t *testing.T, out map[string]any) {
					if out["reasoning_effort"] != "none" {
						t.Fatalf("expected reasoning_effort=none, got %v", out)
					}
					for _, k := range []string{"reasoning", "thinking", "enable_thinking", "thinking_budget"} {
						if _, exists := out[k]; exists {
							t.Fatalf("conflicting key %s leaked: %v", k, out)
						}
					}
					kw, _ := out["chat_template_kwargs"].(map[string]any)
					if kw["add_generation_prompt"] != true {
						t.Fatalf("expected unrelated chat_template_kwargs key preserved: %v", kw)
					}
					if _, exists := kw["enable_thinking"]; exists {
						t.Fatalf("chat_template_kwargs.enable_thinking leaked: %v", kw)
					}
				},
			},
			{
				name:    "thinking_object",
				dialect: domain.ReasoningDialectThinkingObject,
				check: func(t *testing.T, out map[string]any) {
					th, _ := out["thinking"].(map[string]any)
					if strField(th["type"]) != "disabled" {
						t.Fatalf("expected thinking.type=disabled, got %v", out)
					}
					if _, exists := out["reasoning_effort"]; exists {
						t.Fatalf("reasoning_effort leaked: %v", out)
					}
					if _, exists := out["enable_thinking"]; exists {
						t.Fatalf("enable_thinking leaked: %v", out)
					}
				},
			},
			{
				name:    "enable_thinking",
				dialect: domain.ReasoningDialectEnableThinking,
				check: func(t *testing.T, out map[string]any) {
					if v, ok := out["enable_thinking"].(bool); !ok || v {
						t.Fatalf("expected enable_thinking=false, got %v", out)
					}
					for _, k := range []string{"reasoning_effort", "thinking", "thinking_budget"} {
						if _, exists := out[k]; exists {
							t.Fatalf("conflicting key %s leaked: %v", k, out)
						}
					}
				},
			},
			{
				name:    "chat_template",
				dialect: domain.ReasoningDialectChatTemplate,
				check: func(t *testing.T, out map[string]any) {
					kw, _ := out["chat_template_kwargs"].(map[string]any)
					if v, ok := kw["enable_thinking"].(bool); !ok || v {
						t.Fatalf("expected chat_template_kwargs.enable_thinking=false, got %v", kw)
					}
					if kw["add_generation_prompt"] != true {
						t.Fatalf("expected add_generation_prompt preserved: %v", kw)
					}
					if _, exists := out["reasoning_effort"]; exists {
						t.Fatalf("reasoning_effort leaked: %v", out)
					}
				},
			},
			{
				name:    "omit",
				dialect: domain.ReasoningDialectOmit,
				check: func(t *testing.T, out map[string]any) {
					for _, k := range []string{"reasoning_effort", "reasoning", "thinking", "enable_thinking", "thinking_budget"} {
						if _, exists := out[k]; exists {
							t.Fatalf("omit dialect leaked %s: %v", k, out)
						}
					}
					kw, _ := out["chat_template_kwargs"].(map[string]any)
					if _, exists := kw["enable_thinking"]; exists {
						t.Fatalf("omit dialect leaked chat_template_kwargs.enable_thinking: %v", kw)
					}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req, err := DecodeRequest(domain.ProtocolOpenAIChat, chatHostile, "", false)
				if err != nil {
					t.Fatal(err)
				}
				ApplyModelReasoningPolicy(&req, `{"reasoning":true,"reasoning_policy":{"mode":"disabled"}}`, false)
				prov := domain.Provider{
					ProtocolType:    domain.ProtocolOpenAIChat,
					BaseURL:         "https://up.example.test",
					OutboundProfile: domain.OutboundProfile{ReasoningDialect: tc.dialect},
				}
				body, _, _, err := PrepareInferenceUpstream(prov, req, chatHostile, "up-model", OutboundSession{})
				if err != nil {
					t.Fatalf("PrepareInferenceUpstream: %v", err)
				}
				var out map[string]any
				if err := json.Unmarshal(body, &out); err != nil {
					t.Fatal(err)
				}
				tc.check(t, out)
			})
		}
	})

	t.Run("no_param_chat_disabled_across_all_4_protocols", func(t *testing.T) {
		minimalRaw := []byte(`{"model":"deepseek-chat","messages":[{"role":"user","content":"Hello"}],"max_tokens":32000}`)
		req, err := DecodeRequest(domain.ProtocolOpenAIChat, minimalRaw, "", false)
		if err != nil {
			t.Fatal(err)
		}
		ApplyModelReasoningPolicy(&req, `{"reasoning":true,"reasoning_policy":{"mode":"disabled"}}`, false)
		if req.ModelSupportsReasoning {
			t.Fatal("disabled policy must set ModelSupportsReasoning=false to prevent auto-convergence")
		}

		// 1. OpenAI Responses
		respBody, _, _, err := PrepareInferenceUpstream(domain.Provider{ProtocolType: domain.ProtocolOpenAIResponses, BaseURL: "https://up.example.test"}, req, minimalRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var respObj map[string]any
		_ = json.Unmarshal(respBody, &respObj)
		if rObj, _ := respObj["reasoning"].(map[string]any); strField(rObj["effort"]) != "none" {
			t.Fatalf("responses expected reasoning.effort=none, got %s", respBody)
		}

		// 2. Anthropic
		anthBody, _, _, err := PrepareInferenceUpstream(domain.Provider{ProtocolType: domain.ProtocolAnthropic, BaseURL: "https://up.example.test"}, req, minimalRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var anthObj map[string]any
		_ = json.Unmarshal(anthBody, &anthObj)
		if th, _ := anthObj["thinking"].(map[string]any); strField(th["type"]) != "disabled" {
			t.Fatalf("anthropic expected thinking.type=disabled, got %s", anthBody)
		}
		if _, hasOC := anthObj["output_config"]; hasOC {
			t.Fatalf("anthropic disabled should not emit output_config: %s", anthBody)
		}

		// 3. Gemini
		gemBody, _, _, err := PrepareInferenceUpstream(domain.Provider{ProtocolType: domain.ProtocolGemini, BaseURL: "https://up.example.test"}, req, minimalRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var gemObj map[string]any
		_ = json.Unmarshal(gemBody, &gemObj)
		gc, _ := gemObj["generationConfig"].(map[string]any)
		tc, _ := gc["thinkingConfig"].(map[string]any)
		if tc == nil || int64Field(tc["thinkingBudget"]) != 0 {
			t.Fatalf("gemini expected thinkingBudget=0, got %s", gemBody)
		}

		// 4. Gemini with omit dialect
		gemOmitBody, _, _, err := PrepareInferenceUpstream(domain.Provider{
			ProtocolType:    domain.ProtocolGemini,
			BaseURL:         "https://up.example.test",
			OutboundProfile: domain.OutboundProfile{ReasoningDialect: domain.ReasoningDialectOmit},
		}, req, minimalRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var gemOmitObj map[string]any
		_ = json.Unmarshal(gemOmitBody, &gemOmitObj)
		gcOmit, _ := gemOmitObj["generationConfig"].(map[string]any)
		if _, exists := gcOmit["thinkingConfig"]; exists {
			t.Fatalf("gemini omit should not emit thinkingConfig: %s", gemOmitBody)
		}
	})

	t.Run("same_protocol_anthropic_and_gemini_strip_on_force_disable", func(t *testing.T) {
		anthRaw := []byte(`{"model":"claude","max_tokens":4096,"thinking":{"type":"adaptive"},"output_config":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`)
		req, err := DecodeRequest(domain.ProtocolAnthropic, anthRaw, "", false)
		if err != nil {
			t.Fatal(err)
		}
		ApplyModelReasoningPolicy(&req, `{"reasoning":true}`, true)
		body, _, _, err := PrepareInferenceUpstream(domain.Provider{ProtocolType: domain.ProtocolAnthropic, BaseURL: "https://up.example.test"}, req, anthRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.Unmarshal(body, &out)
		if th, _ := out["thinking"].(map[string]any); strField(th["type"]) != "disabled" {
			t.Fatalf("same-protocol anthropic disable failed: %s", body)
		}
		if _, hasOC := out["output_config"]; hasOC {
			t.Fatalf("same-protocol anthropic disable leaked output_config: %s", body)
		}

		// Passthrough mode on same-protocol Anthropic must preserve output_config.effort=max verbatim!
		reqPass, _ := DecodeRequest(domain.ProtocolAnthropic, anthRaw, "", false)
		ApplyModelReasoningPolicy(&reqPass, `{"reasoning":true}`, false)
		passBody, _, _, err := PrepareInferenceUpstream(domain.Provider{ProtocolType: domain.ProtocolAnthropic, BaseURL: "https://up.example.test"}, reqPass, anthRaw, "up", OutboundSession{})
		if err != nil {
			t.Fatal(err)
		}
		var passOut map[string]any
		_ = json.Unmarshal(passBody, &passOut)
		if oc, _ := passOut["output_config"].(map[string]any); strField(oc["effort"]) != "max" {
			t.Fatalf("same-protocol passthrough must preserve effort=max verbatim: %s", passBody)
		}
	})
}
