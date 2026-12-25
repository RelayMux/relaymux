package protocol

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type responsesTerminalReader struct {
	*strings.Reader
}

func (r responsesTerminalReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestResponsesTerminalEndsWithoutEOF(t *testing.T) {
	for _, kind := range []string{"response.completed", "response.done", "response.incomplete", "response.failed", "response.cancelled", "response.canceled", "error"} {
		t.Run(kind, func(t *testing.T) {
			event := fmt.Sprintf("event: %s\ndata: {\"type\":%q,\"response\":{\"model\":\"private\",\"usage\":{\"input_tokens\":9007199254740993,\"output_tokens\":7,\"input_tokens_details\":{\"cached_tokens\":3},\"output_tokens_details\":{\"reasoning_tokens\":2}},\"incomplete_details\":{\"reason\":\"max_output_tokens\"}}}\n\n", kind, kind)
			var out bytes.Buffer
			metrics, err := RelayStream(t.Context(), &out, nil, responsesTerminalReader{strings.NewReader(event)},
				domain.ProtocolOpenAIResponses, domain.ProtocolOpenAIResponses, "public", time.Now())
			if err != nil || !metrics.Finished || metrics.Usage.InputTokens != 9007199254740990 ||
				metrics.Usage.CachedInputTokens != 3 || metrics.Usage.OutputTokens != 5 || metrics.Usage.ReasoningTokens != 2 {
				t.Fatalf("terminal %s: finished=%t usage=%+v err=%v", kind, metrics.Finished, metrics.Usage, err)
			}
			if !strings.Contains(out.String(), "event: "+kind) || !strings.Contains(out.String(), `"model":"public"`) ||
				strings.Contains(out.String(), "upstream_stream_error") || !strings.Contains(out.String(), "9007199254740993") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestResponsesTerminalTruncationMapping(t *testing.T) {
	for _, tc := range []struct {
		reason, canonical, chat, anthropic, gemini string
	}{
		{"max_output_tokens", "length", `"finish_reason":"length"`, `"stop_reason":"max_tokens"`, `"finishReason":"MAX_TOKENS"`},
		{"content_filter", "content_filter", `"finish_reason":"content_filter"`, `"stop_reason":"refusal"`, `"finishReason":"SAFETY"`},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			body := fmt.Sprintf(`{"status":"incomplete","incomplete_details":{"reason":%q},"usage":{"input_tokens":20,"output_tokens":6,"input_tokens_details":{"cached_tokens":8},"output_tokens_details":{"reasoning_tokens":4}}}`, tc.reason)
			response, err := DecodeResponse(domain.ProtocolOpenAIResponses, []byte(body))
			if err != nil || response.StopReason != tc.canonical || response.Usage.InputTokens != 12 || response.Usage.OutputTokens != 2 {
				t.Fatalf("incomplete response: %+v %v", response, err)
			}
			for target, want := range map[domain.ProtocolType]string{
				domain.ProtocolOpenAIChat: tc.chat, domain.ProtocolAnthropic: tc.anthropic,
				domain.ProtocolGemini: tc.gemini, domain.ProtocolOpenAIResponses: `"reason":` + fmt.Sprintf("%q", tc.reason),
			} {
				encoded, err := EncodeResponse(target, response, "public")
				if err != nil || !strings.Contains(string(encoded), want) {
					t.Fatalf("%s nonstream missing %s: %s (%v)", target, want, encoded, err)
				}
				var out bytes.Buffer
				if target == domain.ProtocolOpenAIResponses {
					input := `data: {"choices":[{"finish_reason":"` + tc.canonical + `"}],"usage":{"prompt_tokens":20,"completion_tokens":6}}` + "\n\ndata: [DONE]\n\n"
					_, err = RelayStream(t.Context(), &out, nil, strings.NewReader(input), target, domain.ProtocolOpenAIChat, "public", time.Now())
					if !strings.Contains(out.String(), "event: response.incomplete") {
						t.Fatalf("missing response.incomplete: %s", &out)
					}
				} else {
					input := "event: response.incomplete\ndata: {\"response\":" + body + "}\n\n"
					_, err = RelayStream(t.Context(), &out, nil, responsesTerminalReader{strings.NewReader(input)}, target, domain.ProtocolOpenAIResponses, "public", time.Now())
				}
				if err != nil || !strings.Contains(out.String(), want) {
					t.Fatalf("%s stream missing %s: %s (%v)", target, want, &out, err)
				}
			}
		})
	}
}
