package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestVisionAcrossFourProtocols(t *testing.T) {
	cases := []struct {
		proto domain.ProtocolType
		body  string
	}{
		{domain.ProtocolOpenAIChat, `{"messages":[{"role":"user","content":[{"type":"text","text":"before"},{"type":"image_url","image_url":{"url":"data:image/png;base64,YWJj"}},{"type":"image_url","image_url":{"url":"https://images.example.test/photo.png?sig=fixture"}},{"type":"text","text":"after"}]}]}`},
		{domain.ProtocolOpenAIResponses, `{"input":[{"role":"user","content":[{"type":"input_text","text":"before"},{"type":"input_image","image_url":"data:image/png;base64,YWJj","detail":"auto"},{"type":"input_image","image_url":"https://images.example.test/photo.png?sig=fixture","detail":"auto"},{"type":"input_text","text":"after"}]}]}`},
		{domain.ProtocolAnthropic, `{"messages":[{"role":"user","content":[{"type":"text","text":"before"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}},{"type":"image","source":{"type":"url","url":"https://images.example.test/photo.png?sig=fixture"}},{"type":"text","text":"after"}]}]}`},
		{domain.ProtocolGemini, `{"contents":[{"role":"user","parts":[{"text":"before"},{"inline_data":{"mime_type":"image/png","data":"YWJj"}},{"fileData":{"mimeType":"image/png","fileUri":"https://images.example.test/photo.png?sig=fixture"}},{"text":"after"}]}]}`},
	}
	assertParts := func(t *testing.T, req CanonicalRequest) {
		t.Helper()
		if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
			t.Fatal("wrong vision message", req.Messages)
		}
		p := req.Messages[0].Parts
		if len(p) != 4 || p[0].Text != "before" || p[1].Type != "image" || p[1].ImageBase64 != "YWJj" || p[1].MediaType != "image/png" ||
			p[2].Type != "image" || p[2].ImageURL != "https://images.example.test/photo.png?sig=fixture" || p[3].Text != "after" {
			t.Fatal("image bytes, address, or ordering changed", p)
		}
	}
	for _, src := range cases {
		for _, dst := range cases {
			t.Run(string(src.proto)+"/"+string(dst.proto), func(t *testing.T) {
				req, err := DecodeRequest(src.proto, []byte(src.body), "public", false)
				if err != nil {
					t.Fatal(err)
				}
				assertParts(t, req)
				wire, err := EncodeRequest(dst.proto, req, "upstream")
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := DecodeRequest(dst.proto, wire, "upstream", false)
				if err != nil {
					t.Fatal(err)
				}
				assertParts(t, decoded)
			})
		}
	}
}

func TestVisionRejectsUnsafeAndUnrepresentableReferences(t *testing.T) {
	for _, uri := range []string{
		"file:///etc/hosts", "javascript:alert(1)", "http://user:pass@images.example.test/a.png",
		"http://[::ffff:127.0.0.1]/a.png", "http://169.254.169.254/a.png", "http://local.internal/a.png",
		"http://0x7f000001/a.png", "http://0177.0.0.1/a.png", "https://a.b../a.png", "data:text/html;base64,YQ==",
		"data:image/png;base64,!not-base64", "data:image/png;base64,YQ===",
	} {
		t.Run(uri, func(t *testing.T) {
			body := fmt.Sprintf(`{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":%q}}]}]}`, uri)
			_, err := DecodeRequest(domain.ProtocolOpenAIChat, []byte(body), "", false)
			if !errors.Is(err, domain.ErrInvalidConfig) || strings.Contains(err.Error(), uri) {
				t.Fatalf("unsafe image was accepted or echoed: %v", err)
			}
		})
	}
	for _, body := range []string{
		`{"input":[{"role":"user","content":[{"type":"input_image","file_id":"file-opaque"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://images.example.test/a.png","detail":"high"}]}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_image","image_url":"https://images.example.test/no-mime"}]}]}`,
	} {
		req, err := DecodeRequest(domain.ProtocolOpenAIResponses, []byte(body), "public", false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := EncodeRequest(domain.ProtocolGemini, req, "upstream"); !errors.Is(err, domain.ErrUnsupportedProtocol) {
			t.Fatalf("expected unsupported image form, got %v", err)
		}
	}
}

func TestOutboundProfileAndStreamOverride(t *testing.T) {
	p := domain.Provider{BaseURL: "https://example.test/tenant/api/v3", ProtocolType: domain.ProtocolOpenAIChat}
	url, _, err := ResolveUpstreamEndpoint(p, "internal", false)
	if err != nil || url != "https://example.test/tenant/api/v3/chat/completions" {
		t.Fatal(url, err)
	}
	p.OutboundProfile = domain.OutboundProfile{
		PathMode: domain.PathPrefix, VersionPrefix: "/v2",
		OperationPaths: map[domain.OutboundOperation]string{domain.OpChat: "/inference/{model}"},
	}
	url, _, err = ResolveUpstreamEndpoint(p, "org/model-1", false)
	if err != nil || url != "https://example.test/tenant/v2/inference/org%2Fmodel-1" {
		t.Fatal(url, err)
	}
	p.OutboundProfile.OperationPaths[domain.OpChat] = "//elsewhere.invalid"
	if _, _, err := ResolveUpstreamEndpoint(p, "internal", false); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatal(err)
	}
	p.OutboundProfile = domain.OutboundProfile{PathMode: domain.PathLegacy}
	url, _, err = ResolveUpstreamEndpoint(p, "internal", false)
	if err != nil || url != "https://example.test/tenant/api/v3/v1/chat/completions" {
		t.Fatal(url, err)
	}
	const stream = `{"model":"public","stream":true,"stream_options":{"include_usage":false,"custom":true}}`
	for _, tc := range []struct {
		policy domain.StreamUsagePolicy
		value  string
	}{
		{domain.StreamUsageAuto, `"include_usage":false`},
		{domain.StreamUsageAlways, `"include_usage":true`},
		{domain.StreamUsageOmit, ""},
	} {
		out, err := PrepareSameProtocolBody(domain.ProtocolOpenAIChat, []byte(stream), "internal", true, tc.policy)
		if err != nil || (tc.value != "" && !strings.Contains(string(out), tc.value)) ||
			(tc.value == "" && strings.Contains(string(out), "stream_options")) {
			t.Fatal(string(out), err)
		}
		cross, err := EncodeRequest(domain.ProtocolOpenAIChat, CanonicalRequest{Stream: true}, "internal", tc.policy)
		if err != nil || (tc.value == "") != !strings.Contains(string(cross), "stream_options") {
			t.Fatal(string(cross), err)
		}
	}
}

func TestEmbeddingInputAndUsageValidation(t *testing.T) {
	for _, input := range []string{`"term"`, `["term","other"]`, `[0,875]`, `[[3,7],[991]]`} {
		req, err := DecodeEmbeddingRequest([]byte(`{"model":"public","input":`+input+`}`), "", domain.OpEmbeddings)
		if err != nil || req.Embedding.EstimateInputTokens() <= 0 {
			t.Fatal(input, err)
		}
		wire, _, _, _, err := EncodeEmbeddingUpstream(domain.Provider{ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test"}, req, "upstream")
		var body struct {
			Input json.RawMessage `json:"input"`
		}
		if err != nil || json.Unmarshal(wire, &body) != nil || string(body.Input) != input {
			t.Fatal(input, string(wire), err)
		}
	}
	for _, input := range []string{`""`, `[]`, `[null]`, `[1,"x"]`, `[-1]`, `[1.5]`, `[[]]`, `["", "x"]`} {
		if _, err := DecodeEmbeddingRequest([]byte(`{"model":"public","input":`+input+`}`), "", domain.OpEmbeddings); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal("invalid embedding input accepted", input, err)
		}
	}
	req, err := DecodeEmbeddingRequest([]byte(`{"model":"public","input":"text","dimensions":2}`), "", domain.OpEmbeddings)
	if err != nil {
		t.Fatal(err)
	}
	for _, upstream := range []string{
		`{"data":[{"index":0,"embedding":[0.1]}],"usage":{"prompt_tokens":2}}`,
		`{"data":[{"index":0,"embedding":[0.1,null]}],"usage":{"prompt_tokens":2}}`,
		`{"data":[{"index":0,"embedding":[0.1,0.2]}]}`,
		`{"data":[{"index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":2,"total_tokens":3}}`,
		`{"data":[{"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":2}}`,
	} {
		if _, _, err := RewriteEmbeddingResponse(req, domain.OpEmbeddings, []byte(upstream), false); err == nil {
			t.Fatal("bad embedding result accepted", upstream)
		}
	}
}

func TestGeminiMissingUsageRequiresFlatNativePricing(t *testing.T) {
	req, err := DecodeEmbeddingRequest([]byte(`{"requests":[{"content":{"parts":[{"text":"term"}]}}]}`), "public", domain.OpBatchEmbed)
	if err != nil {
		t.Fatal(err)
	}
	up := []byte(`{"embeddings":[{"values":[0.5,0.25]}]}`)
	if _, _, err := RewriteEmbeddingResponse(req, domain.OpBatchEmbed, up, false); err == nil {
		t.Fatal("missing token usage was accepted for token pricing")
	}
	body, usage, err := RewriteEmbeddingResponse(req, domain.OpBatchEmbed, up, true)
	if err != nil || usage.Observed || !usage.EstimatedInput || string(body) != string(up) {
		t.Fatalf("native flat-call projection: %s %+v %v", body, usage, err)
	}
}

func TestGeminiBatchMixedDimensions(t *testing.T) {
	req, err := DecodeEmbeddingRequest([]byte(
		`{"requests":[{"content":{"parts":[{"text":"one"}]},"outputDimensionality":1},{"content":{"parts":[{"text":"two"}]}}]}`),
		"public", domain.OpBatchEmbed)
	if err != nil {
		t.Fatal(err)
	}
	up := []byte(`{"embeddings":[{"values":[0.5]},{"values":[0.5,0.25]}],"usageMetadata":{"promptTokenCount":7}}`)
	if _, usage, err := RewriteEmbeddingResponse(req, domain.OpBatchEmbed, up, false); err != nil || usage.InputTokens != 7 {
		t.Fatal(usage, err)
	}
}

func TestDeepSeekCacheCountsAcrossFrames(t *testing.T) {
	var usage Usage
	usage.Merge(ExtractUsageFromMap(domain.ProtocolOpenAIChat, map[string]any{"usage": map[string]any{"prompt_tokens": 29}}))
	usage.Merge(ExtractUsageFromMap(domain.ProtocolOpenAIChat, map[string]any{"usage": map[string]any{"prompt_cache_miss_tokens": 9}}))
	usage = FinalizeUsage(usage, 300, "", "", "")
	if usage.InputTokens != 9 || usage.CachedInputTokens != 20 || usage.EstimatedInput {
		t.Fatal(usage)
	}
}

func TestVisionWithAnthropicToolResult(t *testing.T) {
	req, err := DecodeRequest(domain.ProtocolAnthropic, []byte(
		`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"tool output"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}]}]}`),
		"public", false)
	if err != nil {
		t.Fatal(err)
	}
	chat, err := EncodeRequest(domain.ProtocolOpenAIChat, req, "model")
	if err != nil || !strings.Contains(string(chat), "data:image/png;base64,YWJj") || !strings.Contains(string(chat), `"tool_call_id":"t"`) {
		t.Fatalf("image or tool result lost: %s %v", chat, err)
	}
	respWire, err := EncodeRequest(domain.ProtocolOpenAIResponses, req, "model")
	if err != nil {
		t.Fatalf("expected openai_responses encoding to succeed, got %v", err)
	}
	var respPayload struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(respWire, &respPayload); err != nil {
		t.Fatalf("unmarshal responses payload: %v", err)
	}
	if len(respPayload.Input) != 2 {
		t.Fatalf("expected 2 responses items (function_call_output + user), got %s", respWire)
	}
	if respPayload.Input[0]["type"] != "function_call_output" || respPayload.Input[0]["call_id"] != "t" || respPayload.Input[0]["output"] != "tool output" {
		t.Fatalf("unexpected function_call_output item: %s", respWire)
	}
	if respPayload.Input[1]["role"] != "user" || !strings.Contains(string(respWire), "data:image/png;base64,YWJj") {
		t.Fatalf("expected hoisted user image after tool output: %s", respWire)
	}
}
