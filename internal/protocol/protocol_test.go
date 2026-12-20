package protocol

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func goldenPath(t *testing.T, name string) []byte {
	t.Helper()
	p := filepath.Join("..", "..", "tests", "golden", "sse", name)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read golden fixture %s: %v", name, err)
	}
	return raw
}

// tinyChunkReader splits bytes into 5-byte TCP chunks to exercise multi-byte UTF-8 and line boundary reassembly.
type tinyChunkReader struct {
	data []byte
	pos  int
}

func (r *tinyChunkReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := 5
	if len(p) < n {
		n = len(p)
	}
	if r.pos+n > len(r.data) {
		n = len(r.data) - r.pos
	}
	copy(p[:n], r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

func TestGoldenSSEFixtures(t *testing.T) {
	t.Run("openai_chat_missing_usage_fallback_and_model_restore", func(t *testing.T) {
		raw := goldenPath(t, "openai_chat_missing_usage.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "gpt-5.2", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		if !m.DoneSeen || m.Usage.Observed {
			t.Fatalf("expected DoneSeen=true and Observed=false, got %+v", m)
		}
		if strings.Contains(out.String(), "upstream-gpt-5.2-raw") || !strings.Contains(out.String(), `"model":"gpt-5.2"`) {
			t.Fatalf("canonical model restoration failed: %s", out.String())
		}
		final := FinalizeUsage(m.Usage, 42, m.EmittedText.String(), m.EmittedThinking.String(), m.EmittedToolArgs.String())
		if final.InputTokens != 42 || final.OutputTokens <= 0 {
			t.Fatalf("missing-usage fallback failed: %+v", final)
		}
	})

	t.Run("openai_chat_tool_calls_interleaved", func(t *testing.T) {
		raw := goldenPath(t, "openai_chat_tool_calls_interleaved.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "gpt-5.2", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		if len(m.ToolCalls) != 2 {
			t.Fatalf("expected 2 assembled tool calls, got %d", len(m.ToolCalls))
		}
		if m.ToolCalls[0].ID != "call_a" || m.ToolCalls[0].Name != "get_weather" || m.ToolCalls[0].Arguments != `{"city":"Tokyo"}` {
			t.Fatalf("tool 0 mismatch: %+v", m.ToolCalls[0])
		}
		if m.ToolCalls[1].ID != "call_b" || m.ToolCalls[1].Name != "get_time" || m.ToolCalls[1].Arguments != `{"tz":"UTC"}` {
			t.Fatalf("tool 1 mismatch: %+v", m.ToolCalls[1])
		}
		if m.Usage.InputTokens != 120 || m.Usage.OutputTokens != 34 {
			t.Fatalf("usage mismatch: %+v", m.Usage)
		}
	})

	t.Run("openai_chat_reasoning_and_cache_no_double_billing", func(t *testing.T) {
		raw := goldenPath(t, "openai_chat_reasoning_and_cache.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "deepseek-r1", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		// prompt_tokens=1000 includes 800 cached -> uncached InputTokens=200; completion=250 includes 150 reasoning -> OutputTokens=100
		if m.Usage.InputTokens != 200 || m.Usage.CachedInputTokens != 800 || m.Usage.OutputTokens != 100 || m.Usage.ReasoningTokens != 150 {
			t.Fatalf("cache/reasoning usage normalization wrong: %+v", m.Usage)
		}
		if m.EmittedThinking.String() == "" || m.EmittedText.String() == "" {
			t.Fatalf("expected thinking and text captured")
		}
	})

	t.Run("openai_responses_stream", func(t *testing.T) {
		raw := goldenPath(t, "openai_responses_stream.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolOpenAIResponses, domain.ProtocolOpenAIResponses, "gpt-5.2", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		if m.EmittedText.String() != "Responses API works cleanly." {
			t.Fatalf("emitted text = %q", m.EmittedText.String())
		}
		if m.Usage.InputTokens != 200 || m.Usage.CachedInputTokens != 300 || m.Usage.OutputTokens != 70 || m.Usage.ReasoningTokens != 20 {
			t.Fatalf("responses usage mismatch: %+v", m.Usage)
		}
		if m.ToolCalls[1] == nil || m.ToolCalls[1].Arguments != `{"k":"v"}` {
			t.Fatalf("responses tool call mismatch: %+v", m.ToolCalls[1])
		}
	})

	t.Run("anthropic_messages_thinking_cache_merged_frames", func(t *testing.T) {
		raw := goldenPath(t, "anthropic_messages_thinking_cache.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolAnthropic, domain.ProtocolAnthropic, "claude-sonnet-4-6", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		// Anthropic input_tokens=120 MUST NOT have cache_read (800) subtracted; output_tokens=85 merged from message_delta.
		if m.Usage.InputTokens != 120 || m.Usage.CachedInputTokens != 800 || m.Usage.CacheWriteTokens != 200 || m.Usage.OutputTokens != 85 {
			t.Fatalf("anthropic merged usage mismatch: %+v", m.Usage)
		}
		if m.EmittedThinking.String() != "Step 1: check cache." || m.EmittedText.String() != "All checks passed." {
			t.Fatalf("anthropic thinking/text mismatch: think=%q text=%q", m.EmittedThinking.String(), m.EmittedText.String())
		}
		if m.ToolCalls[2] == nil || m.ToolCalls[2].Arguments != `{"ok":true}` {
			t.Fatalf("anthropic tool_use mismatch: %+v", m.ToolCalls[2])
		}
	})

	t.Run("gemini_stream_thoughts_tools", func(t *testing.T) {
		raw := goldenPath(t, "gemini_stream_thoughts_tools.sse")
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, bytes.NewReader(raw), domain.ProtocolGemini, domain.ProtocolGemini, "gemini-2.5-pro", time.Now())
		if err != nil {
			t.Fatalf("RelayStream: %v", err)
		}
		// Gemini promptTokenCount=400 includes 150 cached -> InputTokens=250; candidates=60, thoughts=40.
		if m.Usage.InputTokens != 250 || m.Usage.CachedInputTokens != 150 || m.Usage.OutputTokens != 60 || m.Usage.ReasoningTokens != 40 {
			t.Fatalf("gemini usage mismatch: %+v", m.Usage)
		}
		if m.EmittedThinking.String() != "Thinking silently..." || m.EmittedText.String() != "Final Gemini answer." {
			t.Fatalf("gemini parts mismatch: think=%q text=%q", m.EmittedThinking.String(), m.EmittedText.String())
		}
	})

	t.Run("wire_edge_cases_crlf_utf8_chunk_split_no_trailing_newline", func(t *testing.T) {
		raw := goldenPath(t, "wire_edge_cases.sse")
		crlf := bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n"))
		var out bytes.Buffer
		m, err := RelayStream(context.Background(), &out, nil, &tinyChunkReader{data: crlf}, domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "gpt-5.2", time.Now())
		if err != nil {
			t.Fatalf("RelayStream chunked CRLF: %v", err)
		}
		if m.EmittedText.String() != "模型路由测试完成" || !m.DoneSeen {
			t.Fatalf("wire edge cases failed: text=%q done=%v", m.EmittedText.String(), m.DoneSeen)
		}
	})

	t.Run("cross_protocol_streaming_anthropic_to_openai_and_reverse", func(t *testing.T) {
		rawAnthro := goldenPath(t, "anthropic_messages_thinking_cache.sse")
		var outOpenAI bytes.Buffer
		m, err := RelayStream(context.Background(), &outOpenAI, nil, bytes.NewReader(rawAnthro), domain.ProtocolOpenAIChat, domain.ProtocolAnthropic, "claude-sonnet-4-6", time.Now())
		if err != nil {
			t.Fatalf("Anthropic->OpenAI stream: %v", err)
		}
		s := outOpenAI.String()
		if !strings.Contains(s, `"reasoning_content":"Step 1: check cache."`) || !strings.Contains(s, `"content":"All checks passed."`) || !strings.Contains(s, "data: [DONE]") {
			t.Fatalf("cross-protocol OpenAI output invalid: %s", s)
		}
		if m.Usage.OutputTokens != 85 {
			t.Fatalf("usage lost during cross-protocol stream: %+v", m.Usage)
		}

		rawOpenAI := goldenPath(t, "openai_chat_reasoning_and_cache.sse")
		var outAnthro bytes.Buffer
		if _, err := RelayStream(context.Background(), &outAnthro, nil, bytes.NewReader(rawOpenAI), domain.ProtocolAnthropic, domain.ProtocolOpenAIChat, "deepseek-r1", time.Now()); err != nil {
			t.Fatalf("OpenAI->Anthropic stream: %v", err)
		}
		as := outAnthro.String()
		if !strings.Contains(as, "event: message_start") || !strings.Contains(as, `"type":"thinking_delta"`) || !strings.Contains(as, `"type":"text_delta"`) || !strings.Contains(as, "event: message_stop") {
			t.Fatalf("cross-protocol Anthropic output invalid: %s", as)
		}
	})

	t.Run("client_disconnect_midstream_settles_emitted_tokens", func(t *testing.T) {
		pr, pw := io.Pipe()
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			_, _ = io.WriteString(pw, "data: {\"id\":\"1\",\"model\":\"raw\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Delivered partial tokens before disconnect!\"}}]}\n\n")
			time.Sleep(20 * time.Millisecond)
			cancel()
			_, _ = io.WriteString(pw, "data: {\"id\":\"1\",\"model\":\"raw\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Should not be read\"}}]}\n\n")
			_ = pw.Close()
		}()

		var out bytes.Buffer
		m, _ := RelayStream(ctx, &out, nil, pr, domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "gpt-5.2", time.Now())
		if !m.ClientAborted {
			t.Fatal("expected ClientAborted=true")
		}
		final := FinalizeUsage(m.Usage, 50, m.EmittedText.String(), m.EmittedThinking.String(), m.EmittedToolArgs.String())
		if final.InputTokens != 50 || final.OutputTokens <= 0 {
			t.Fatalf("disconnect fallback settlement invalid: %+v", final)
		}
	})
}

func TestM10SameProtocolPreservesMatchingFrame(t *testing.T) {
	const wire = "event: chunk\ndata: { \"model\" : \"public\",\ndata:   \"choices\":[{\"delta\":{\"content\":\"分片\"}}]}\n\ndata: [DONE]\n\n"
	var out bytes.Buffer
	metrics, err := RelayStream(t.Context(), &out, nil, strings.NewReader(wire),
		domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "public", time.Now())
	if err != nil || out.String() != wire || metrics.EmittedText.String() != "分片" || !metrics.DoneSeen {
		t.Fatalf("same-protocol pass-through changed frame: %q, %v", out.String(), err)
	}
}
