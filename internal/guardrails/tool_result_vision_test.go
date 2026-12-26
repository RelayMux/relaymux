package guardrails

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

func TestToolResultVisionLatestUserOnlyModeration(t *testing.T) {
	bodies := make(chan json.RawMessage, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Input json.RawMessage }
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies <- body.Input
		_, _ = w.Write([]byte(`{"results":[{"flagged":false}]}`))
	}))
	defer upstream.Close()

	e := NewEngine(nil, m10LoopbackPool(), nil)
	e.index.Store(compileKeywords([]domain.GuardrailRule{
		{Kind: "keyword", Pattern: "forbidden-tool-phrase", Scope: "pre", Action: "enforce", Enabled: true},
	}))
	ev := NewEvaluator(e, nil)
	cfg := domain.DefaultGuardrailsSettings()
	cfg.Mode = domain.GuardrailsEnforce
	cfg.CheckLatestUserOnly = true
	cfg.ExternalURL = upstream.URL

	t.Run("anthropic_tool_result_image_and_text", func(t *testing.T) {
		req, err := protocol.DecodeRequest(domain.ProtocolAnthropic, []byte(
			`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"c1","content":[`+
				`{"type":"text","text":"safe output"},`+
				`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}`+
				`]}]}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := ev.CheckPre(t.Context(), cfg, req); err != nil {
			t.Fatal(err)
		}
		select {
		case raw := <-bodies:
			if !strings.Contains(string(raw), "data:image/png;base64,YWJj") || !strings.Contains(string(raw), "safe output") {
				t.Fatalf("anthropic tool_result missing from moderation payload: %s", raw)
			}
		case <-time.After(time.Second):
			t.Fatal("expected external moderation request for anthropic tool_result")
		}
	})

	t.Run("responses_tool_role_text_and_image_triggers_keyword_and_external", func(t *testing.T) {
		blockedReq, err := protocol.DecodeRequest(domain.ProtocolOpenAIResponses, []byte(
			`{"input":[{"role":"user","content":"normal prompt"},`+
				`{"type":"function_call","call_id":"c1","name":"read","arguments":"{}"},`+
				`{"type":"function_call_output","call_id":"c1","output":"contains forbidden-tool-phrase here"}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := ev.CheckPre(t.Context(), cfg, blockedReq); err == nil {
			t.Fatal("expected keyword block on Role=tool text with CheckLatestUserOnly=true")
		}

		imgReq, err := protocol.DecodeRequest(domain.ProtocolOpenAIResponses, []byte(
			`{"input":[{"role":"user","content":"normal prompt"},`+
				`{"type":"function_call","call_id":"c1","name":"read","arguments":"{}"},`+
				`{"type":"function_call_output","call_id":"c1","output":[`+
				`{"type":"input_text","text":"tool caption"},`+
				`{"type":"input_image","image_url":"https://images.example.test/tool.png"}`+
				`]}]}`),
			"public", false)
		if err != nil {
			t.Fatal(err)
		}
		if err := ev.CheckPre(t.Context(), cfg, imgReq); err != nil {
			t.Fatal(err)
		}
		select {
		case raw := <-bodies:
			s := string(raw)
			if !strings.Contains(s, "tool caption") || !strings.Contains(s, "https://images.example.test/tool.png") {
				t.Fatalf("responses tool output missing from moderation payload: %s", raw)
			}
		case <-time.After(time.Second):
			t.Fatal("expected external moderation request for responses tool output")
		}
	})

	t.Run("chat_tool_role_image_included_and_assistant_text_excluded", func(t *testing.T) {
		req := protocol.CanonicalRequest{Messages: []protocol.CanonicalMessage{
			{Role: "user", Parts: []protocol.CanonicalPart{{Type: "text", Text: "latest-user"}}},
			{Role: "assistant", Parts: []protocol.CanonicalPart{{Type: "text", Text: "assistant-only-text", Arguments: "arg-1"}}},
			{Role: "tool", Parts: []protocol.CanonicalPart{{
				Type:       "tool_result",
				ToolCallID: "c1",
				Text:       "tool-text",
				ToolImages: []protocol.CanonicalPart{{Type: "image", ImageFileID: "file-secret"}},
			}}},
		}}
		got := requestInput(req, true)
		if !strings.Contains(got.Text, "latest-user") || !strings.Contains(got.Text, "arg-1") || !strings.Contains(got.Text, "tool-text") {
			t.Fatalf("missing expected latest-only text: %+v", got)
		}
		if strings.Contains(got.Text, "assistant-only-text") {
			t.Fatalf("assistant text should remain excluded under CheckLatestUserOnly=true: %+v", got)
		}
		if len(got.Images) != 1 || got.Images[0] != "" {
			t.Fatalf("expected ImageFileID sentinel in moderation images, got %+v", got.Images)
		}
	})
}
