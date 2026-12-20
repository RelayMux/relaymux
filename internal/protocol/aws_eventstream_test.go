package protocol

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type byteReader struct{ r io.Reader }

func (r byteReader) Read(p []byte) (int, error) {
	if len(p) > 1 {
		p = p[:1]
	}
	return r.r.Read(p)
}

func TestBedrockEventStreamGolden(t *testing.T) {
	raw, err := os.ReadFile("../../tests/golden/cloud/bedrock_converse_stream.b64")
	if err != nil {
		t.Fatal(err)
	}
	frames, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, pos := range []int{3, 10, 24} {
		bad := bytes.Clone(frames)
		bad[pos] ^= 1
		if _, err := ReadAWSEventFrame(byteReader{bytes.NewReader(bad)}); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Fatal("corrupt frame accepted", pos, err)
		}
	}
	good := byteReader{bytes.NewReader(frames)}
	f, err := ReadAWSEventFrame(good)
	if err != nil || f.Headers[":message-type"] != "event" || f.Headers[":event-type"] != "messageStart" {
		t.Fatal("typed EventStream headers not recognized", err)
	}
	p := domain.Provider{OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAWS}}
	if _, err := InferenceStream(p, bytes.NewReader(frames), "text/event-stream"); err == nil {
		t.Fatal("Bedrock native stream accepted an invalid media type")
	}
	wire, err := InferenceStream(p, byteReader{bytes.NewReader(frames)}, "application/vnd.amazon.eventstream")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	metrics, err := RelayStream(t.Context(), &out, nil, wire, domain.ProtocolOpenAIChat, ReplyProtocol(p), "public", time.Now())
	if err != nil || !strings.Contains(out.String(), "hello from Bedrock") || !strings.Contains(out.String(), "[DONE]") ||
		metrics.Usage.InputTokens != 12 || metrics.Usage.OutputTokens != 6 ||
		metrics.Usage.CachedInputTokens != 4 || metrics.Usage.CacheWrite5m != 2 || metrics.Usage.ReasoningTokens != 3 {
		t.Fatalf("incorrect Bedrock relay or normalized counters: %+v %v %s", metrics.Usage, err, out.String())
	}
	wire, _ = InferenceStream(p, bytes.NewReader(frames[:len(frames)-3]), "application/vnd.amazon.eventstream")
	if _, err := io.ReadAll(wire); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("truncated AWS stream silently accepted", err)
	}
}

func TestAzureVertexAndMantleConfiguredPaths(t *testing.T) {
	for _, tc := range []struct {
		profile               domain.OutboundProfile
		proto                 domain.ProtocolType
		op                    domain.OutboundOperation
		base, model, expected string
	}{
		{domain.OutboundProfile{CloudProvider: domain.CloudAzure, AuthMode: domain.AuthAPIKey, Azure: &domain.AzureOutbound{API: "v1"}},
			domain.ProtocolOpenAIResponses, domain.OpResponses, "https://azure.example/openai/v1", "dep", "https://azure.example/openai/v1/responses"},
		{domain.OutboundProfile{CloudProvider: domain.CloudAzure, AuthMode: domain.AuthEntra, Azure: &domain.AzureOutbound{API: "deployment", APIVersion: "2025-04-01-preview"}},
			domain.ProtocolOpenAIChat, domain.OpChat, "https://azure.example", "dep", "https://azure.example/openai/deployments/dep/chat/completions?api-version=2025-04-01-preview"},
		{domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthAPIKey, Vertex: &domain.VertexOutbound{}},
			domain.ProtocolGemini, domain.OpStreamGenerate, "https://aiplatform.googleapis.com", "gemini", "https://aiplatform.googleapis.com/v1/publishers/google/models/gemini:streamGenerateContent?alt=sse"},
		{domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthServiceAccount, Vertex: &domain.VertexOutbound{Project: "proj", Location: "global"}},
			domain.ProtocolAnthropic, domain.OpGenerate, "https://aiplatform.googleapis.com", "claude@20251001", "https://aiplatform.googleapis.com/v1/projects/proj/locations/global/publishers/anthropic/models/claude@20251001:rawPredict"},
		{domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthAPIKey, AWS: &domain.AWSOutbound{API: "mantle"}},
			domain.ProtocolAnthropic, domain.OpMessages, "https://mantle.example/anthropic/v1", "anthropic.claude", "https://mantle.example/anthropic/v1/messages"},
	} {
		got, err := tc.profile.Endpoint(tc.base, tc.proto, tc.op, tc.model)
		if err != nil || got != tc.expected {
			t.Errorf("path %s, want %s, error %v", got, tc.expected, err)
		}
	}
}
