package api

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func cloudTestRoute(t *testing.T, st *store.Store, provider domain.Provider, model, upstream, plugin string, modality domain.Modality) {
	t.Helper()
	provider.Name, provider.Enabled = model, true
	p, err := st.CreateProvider(t.Context(), provider)
	if err != nil {
		t.Fatal(err)
	}
	m := domain.Model{ID: model, Modality: modality, Enabled: true, InputMicroPer1M: 3_000_000, OutputMicroPer1M: 2_000_000, CacheReadMicroPer1M: 1_000_000}
	if modality == domain.ModalityImage || modality == domain.ModalityAudio {
		m.BillingMode, m.FixedMicro = domain.BillingPerCall, 25
	}
	if _, err := st.UpsertModel(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(t.Context(), domain.ModelRoute{ModelID: model, ProviderID: p.ID, UpstreamModel: upstream, PluginID: plugin, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func TestVertexGeminiEmbeddingAndClaudeLoopback(t *testing.T) {
	const apiKey = "vertex-fixture-api-key"
	const access = "vertex-fixture-access-token"
	mux := http.NewServeMux()
	var mu sync.Mutex
	exchanges := 0
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		exchanges++
		mu.Unlock()
		if err := r.ParseForm(); err != nil || r.Form.Get("assertion") == "" {
			t.Error("Vertex JWT grant missing")
			w.WriteHeader(400)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"`+access+`","expires_in":3600,"token_type":"Bearer"}`)
	})
	const gemini = "/v1/publishers/google/models/vertex-gemini"
	const predict = "/v1/projects/fixture-project/locations/us-central1/publishers/google/models/vertex-embed:predict"
	const claude = "/v1/projects/fixture-project/locations/global/publishers/anthropic/models/claude@20251001"
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
		}
		switch r.URL.Path {
		case "/v1/publishers/google/models":
			if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+access ||
				r.Header.Get("x-goog-user-project") != "fixture-project" {
				t.Error("incorrect Vertex catalog probe request")
			}
			_, _ = io.WriteString(w, `{"publisherModels":[]}`)
		case gemini + ":generateContent":
			if r.Header.Get("x-goog-api-key") != apiKey || r.Header.Get("Authorization") != "" || body["contents"] == nil {
				t.Error("incorrect Vertex Express request")
			}
			_, _ = io.WriteString(w, `{"modelVersion":"upstream","candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":3}}`)
		case gemini + ":streamGenerateContent":
			if r.Header.Get("x-goog-api-key") != apiKey || r.URL.Query().Get("alt") != "sse" {
				t.Error("incorrect Vertex streaming request")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"modelVersion\":\"upstream\",\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"streamed\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":11,\"candidatesTokenCount\":3}}\n\n")
		case predict:
			instances, _ := body["instances"].([]any)
			if r.Header.Get("Authorization") != "Bearer "+access || len(instances) != 1 || body["parameters"].(map[string]any)["outputDimensionality"] != float64(2) {
				t.Error("incorrect Vertex predict request")
			}
			_, _ = io.WriteString(w, `{"predictions":[{"embeddings":{"values":[0.25,0.5],"statistics":{"token_count":13.0,"truncated":false}}}]}`)
		case claude + ":rawPredict", claude + ":streamRawPredict":
			if r.Header.Get("Authorization") != "Bearer "+access || body["model"] != nil || body["anthropic_version"] != "vertex-2023-10-16" {
				t.Error("incorrect Vertex Claude request")
			}
			if strings.HasSuffix(r.URL.Path, ":streamRawPredict") {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":15,\"output_tokens\":4},\"delta\":{\"stop_reason\":\"end_turn\"}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
				return
			}
			_, _ = io.WriteString(w, `{"model":"vertex-claude-internal","content":[{"type":"text","text":"claude text"}],"usage":{"input_tokens":15,"output_tokens":4}}`)
		default:
			w.WriteHeader(404)
		}
	})
	up := httptest.NewServer(mux)
	defer up.Close()
	s, st := openM1TestServer(t)
	_, key := p0aUser(t, s)
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	auth, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "fixture@example.invalid", "token_uri": up.URL + "/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	express := domain.Provider{BaseURL: up.URL, ProtocolType: domain.ProtocolGemini, AuthConfigJSON: `{"api_key":"` + apiKey + `"}`,
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthAPIKey, Vertex: &domain.VertexOutbound{}}}
	hosted := domain.Provider{BaseURL: up.URL, ProtocolType: domain.ProtocolGemini, AuthConfigJSON: string(auth),
		OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudVertex, AuthMode: domain.AuthServiceAccount,
			Vertex: &domain.VertexOutbound{Project: "fixture-project", Location: "us-central1", Publisher: "google"}}}
	partner := hosted
	partner.ProtocolType = domain.ProtocolAnthropic
	partner.OutboundProfile.Vertex = &domain.VertexOutbound{Project: "fixture-project", Location: "global", Publisher: "anthropic"}
	cloudTestRoute(t, st, express, "gemini", "vertex-gemini", "", domain.ModalityLLM)
	cloudTestRoute(t, st, hosted, "embed", "vertex-embed", "", domain.ModalityEmbedding)
	cloudTestRoute(t, st, partner, "claude", "claude@20251001", "", domain.ModalityLLM)
	for _, tc := range []struct{ path, json, want string }{
		{"/v1beta/models/gemini:generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`, `"modelVersion":"gemini"`},
		{"/v1beta/models/gemini:streamGenerateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`, "streamed"},
		{"/v1/embeddings", `{"model":"embed","input":"hello","dimensions":2}`, `"prompt_tokens":13`},
		{"/v1/embeddings", `{"model":"embed","input":["one","two"],"dimensions":2}`, `"prompt_tokens":26`},
		{"/v1beta/models/embed:embedContent", `{"content":{"parts":[{"text":"hi"}]},"outputDimensionality":2}`, `"promptTokenCount":13`},
		{"/v1/messages", `{"model":"claude","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`, "claude text"},
		{"/v1/messages", `{"model":"claude","max_tokens":20,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, "message_stop"},
	} {
		res := p0aCall(t, s, key, tc.path, tc.json, 200).Body.String()
		if !strings.Contains(res, tc.want) || strings.Contains(res, access) || strings.Contains(res, apiKey) || strings.Contains(res, "vertex-claude-internal") {
			t.Fatal("incorrect Vertex client response projection", tc.path)
		}
	}
	providers, err := st.ListProviders(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range providers {
		if p.Name == "embed" {
			if probe, err := s.catalog.ProbeProvider(t.Context(), p.ID); err != nil || !probe.OK {
				t.Fatal("Vertex catalog probe failed", err)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if exchanges != 2 {
		t.Fatal("same Vertex scope did not cache or locations were not isolated", exchanges)
	}
}

func TestAzureInferenceAndHostedMedia(t *testing.T) {
	const azKey = "azure-fixture-api-key"
	const azEntra = "azure-fixture-entra-token"
	const dated = "2025-04-01-preview"
	var mu sync.Mutex
	var requests []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		legacy := strings.HasPrefix(path, "/openai/deployments/") || path == "/openai/responses" || path == "/openai/models"
		if legacy {
			if r.Header.Get("Authorization") != "Bearer "+azEntra || r.Header.Get("api-key") != "" || r.URL.Query().Get("api-version") != dated {
				t.Errorf("incorrect dated Azure auth or version at %s", path)
			}
		} else if r.Header.Get("api-key") != azKey || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Errorf("incorrect v1 Azure auth or version at %s", path)
		}
		if r.Method == http.MethodGet && (path == "/openai/v1/models" || path == "/openai/models") {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		mu.Lock()
		requests = append(requests, path)
		mu.Unlock()
		if strings.HasSuffix(path, "/images/edits") {
			if err := r.ParseMultipartForm(1 << 20); err != nil || len(r.MultipartForm.File["image"]) != 1 || len(r.MultipartForm.File["mask"]) != 1 {
				t.Error("missing Azure edit image or mask", err)
				w.WriteHeader(400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if (r.FormValue("model") == "") != legacy {
				t.Error("model not projected in edit multipart")
			}
			_, _ = io.WriteString(w, `{"created":1772000000,"data":[{"b64_json":"aW1hZ2UtZWRpdA=="}]}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error("invalid Azure body", err)
			w.WriteHeader(400)
			return
		}
		if (body["model"] == nil) != (legacy && path != "/openai/responses") {
			t.Error("deployment placement incorrect", path)
		}
		switch {
		case strings.HasSuffix(path, "/chat/completions"):
			_, _ = io.WriteString(w, `{"model":"azure-internal","choices":[{"message":{"role":"assistant","content":"chat"}}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
		case strings.HasSuffix(path, "/responses"):
			_, _ = io.WriteString(w, `{"model":"azure-internal","output":[],"usage":{"input_tokens":11,"output_tokens":3}}`)
		case strings.HasSuffix(path, "/embeddings"):
			_, _ = io.WriteString(w, `{"model":"azure-internal","data":[{"index":0,"embedding":[0.25,0.5]}],"usage":{"prompt_tokens":13,"total_tokens":13}}`)
		case strings.HasSuffix(path, "/images/generations"):
			_, _ = io.WriteString(w, `{"created":1772000000,"data":[{"b64_json":"aW1hZ2U="}]}`)
		case strings.HasSuffix(path, "/audio/speech"):
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "audio-bytes")
		default:
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	srv, st := openM1TestServer(t)
	_, key := p0aUser(t, srv)
	storage := cloudTestStorage(t, st)
	defer storage.Close()
	bundle, err := st.GetPlugin(t.Context(), "openai-images")
	if err != nil {
		t.Fatal(err)
	}
	bundle.Version = "cloud-isolation-fixture"
	bundle.SourceJS += "\n" + `
		var originalSubmit = module.exports.submit;
		module.exports.submit = function(ctx) {
			if (ctx.provider.base_url !== "https://azure-adapter.invalid/v1" || ctx.provider.api_key ||
				(ctx.provider.extra_headers && Object.keys(ctx.provider.extra_headers).length)) {
				throw new Error("cloud credential or origin entered JS");
			}
			return originalSubmit(ctx);
		};
	`
	if _, err := st.UpsertPlugin(t.Context(), domain.Actor{UserID: "test"}, bundle); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, endpoint, payload, plugin, want string
		proto                                 domain.ProtocolType
		modality                              domain.Modality
	}{
		{"chat", "/v1/chat/completions", `"messages":[{"role":"user","content":"hello"}]`, "", "chat", domain.ProtocolOpenAIChat, domain.ModalityLLM},
		{"responses", "/v1/responses", `"input":"hello"`, "", "output", domain.ProtocolOpenAIResponses, domain.ModalityLLM},
		{"embeddings", "/v1/embeddings", `"input":"hello","dimensions":2`, "", "0.25", domain.ProtocolOpenAIChat, domain.ModalityEmbedding},
		{"images", "/v1/images/generations", `"prompt":"fixture"`, "openai-images", "/v1/media/", domain.ProtocolOpenAIChat, domain.ModalityImage},
		{"edits", "/v1/images/edits", `"prompt":"fixture","image":"data:image/png;base64,iVBORw0KGgo=","mask":"data:image/png;base64,iVBORw0KGgo="`, "openai-images", "/v1/media/", domain.ProtocolOpenAIChat, domain.ModalityImage},
		{"speech", "/v1/audio/speech", `"input":"hello","voice":"alloy"`, "openai-audio", "audio-bytes", domain.ProtocolOpenAIChat, domain.ModalityAudio},
	} {
		for _, mode := range []string{"v1", "deployment"} {
			m := tc.name + "-" + mode
			p := domain.Provider{BaseURL: up.URL, ProtocolType: tc.proto, AuthConfigJSON: `{"api_key":"` + azKey + `"}`,
				APIKey: "old-fixture-key", ExtraHeaders: map[string]string{"X-Old-Header": "old-fixture-header"},
				OutboundProfile: domain.OutboundProfile{CloudProvider: domain.CloudAzure, AuthMode: domain.AuthAPIKey, Azure: &domain.AzureOutbound{API: mode}}}
			if mode == "deployment" {
				p.OutboundProfile.Azure.APIVersion = dated
				p.OutboundProfile.AuthMode = domain.AuthEntra
				p.AuthConfigJSON = `{"access_token":"` + azEntra + `"}`
			}
			cloudTestRoute(t, st, p, m, "dep-"+tc.name, tc.plugin, tc.modality)
			w := p0aCall(t, srv, key, tc.endpoint, `{"model":"`+m+`",`+tc.payload+`}`, 200)
			raw := w.Body.String()
			if !strings.Contains(raw, tc.want) || strings.Contains(raw, azKey) || strings.Contains(raw, azEntra) || strings.Contains(raw, "azure-internal") {
				t.Fatal("unexpected Azure projection", m)
			}
		}
	}
	providers, err := st.ListProviders(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range providers {
		if strings.HasPrefix(p.Name, "chat-") {
			if probe, err := srv.catalog.ProbeProvider(t.Context(), p.ID); err != nil || !probe.OK {
				t.Fatal("Azure catalog probe failed", err)
			}
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"/openai/v1/chat/completions", "/openai/deployments/dep-chat/chat/completions",
		"/openai/v1/responses", "/openai/responses", "/openai/v1/embeddings", "/openai/deployments/dep-embeddings/embeddings",
		"/openai/v1/images/generations", "/openai/deployments/dep-images/images/generations",
		"/openai/v1/images/edits", "/openai/deployments/dep-edits/images/edits",
		"/openai/v1/audio/speech", "/openai/deployments/dep-speech/audio/speech"}
	if strings.Join(requests, ",") != strings.Join(want, ",") {
		t.Fatal("Azure route matrix differed", requests)
	}
}

func cloudTestStorage(t *testing.T, st *store.Store) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	objects := map[string][]byte{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == "PUT" {
			objects[r.URL.Path], _ = io.ReadAll(r.Body)
			return
		}
		obj, ok := objects[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write(obj)
	}))
	_, err := st.SaveMediaS3Settings(t.Context(), domain.Actor{UserID: "cloud-fixture"}, domain.S3Config{
		Enabled: true, Endpoint: s.URL, Region: "auto", Bucket: "cloud-bucket", AccessKeyID: "cloud-store-key", SecretAccessKey: "cloud-store-secret", ForcePathStyle: true,
	}, false)
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	return s
}

func TestBedrockNativeAndMantleLoopback(t *testing.T) {
	raw, err := os.ReadFile("../../tests/golden/cloud/bedrock_converse_stream.b64")
	if err != nil {
		t.Fatal(err)
	}
	converse, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	chunk := func(event string) []byte {
		wrapped, _ := json.Marshal(map[string][]byte{"bytes": []byte(event)})
		var headers bytes.Buffer
		for _, field := range [][2]string{{":message-type", "event"}, {":event-type", "chunk"}} {
			headers.WriteByte(byte(len(field[0])))
			headers.WriteString(field[0])
			headers.WriteByte(7)
			_ = binary.Write(&headers, binary.BigEndian, uint16(len(field[1])))
			headers.WriteString(field[1])
		}
		var frame bytes.Buffer
		_ = binary.Write(&frame, binary.BigEndian, uint32(16+headers.Len()+len(wrapped)))
		_ = binary.Write(&frame, binary.BigEndian, uint32(headers.Len()))
		_ = binary.Write(&frame, binary.BigEndian, crc32.ChecksumIEEE(frame.Bytes()))
		frame.Write(headers.Bytes())
		frame.Write(wrapped)
		_ = binary.Write(&frame, binary.BigEndian, crc32.ChecksumIEEE(frame.Bytes()))
		return frame.Bytes()
	}
	invoke := append(chunk(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"invoke text"}}`),
		chunk(`{"type":"message_stop","amazon-bedrock-invocationMetrics":{"inputTokenCount":17,"outputTokenCount":6}}`)...)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		path := r.URL.EscapedPath()
		var stream []byte
		switch {
		case strings.HasSuffix(path, "/converse-stream"):
			if !strings.Contains(path, "inference-profile%2Fus.anthropic.claude") || !strings.Contains(r.Header.Get("Authorization"), "/us-west-2/bedrock/aws4_request") ||
				r.Header.Get("X-Amz-Security-Token") != "offline-session-value" || body["model"] != nil || body["messages"] == nil {
				t.Error("unexpected ConverseStream request")
			}
			stream = converse
		case strings.HasSuffix(path, "/converse"):
			_, _ = io.WriteString(w, `{"output":{"message":{"role":"assistant","content":[{"text":"converse text"}]}},"stopReason":"end_turn","usage":{"inputTokens":12,"outputTokens":9,"reasoningTokens":3,"cacheReadInputTokens":4,"cacheWriteInputTokens":2,"cacheDetails":[{"ttl":"5m","inputTokens":2}]}}`)
		case strings.HasSuffix(path, "/invoke-with-response-stream"):
			if r.Header.Get("Authorization") != "Bearer bedrock-fixture-api" || body["anthropic_version"] != "bedrock-2023-05-31" || body["model"] != nil || body["stream"] != nil {
				t.Error("unexpected Claude InvokeModel request")
			}
			stream = invoke
		case strings.HasSuffix(path, "/invoke"):
			_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"invoke text"}],"stop_reason":"end_turn","usage":{"input_tokens":17,"output_tokens":6}}`)
		case path == "/v1/chat/completions":
			if body["model"] != "internal-mantle" || r.Header.Get("Authorization") != "Bearer bedrock-fixture-api" {
				t.Error("unexpected Mantle request")
			}
			_, _ = io.WriteString(w, `{"model":"internal-mantle","choices":[{"message":{"role":"assistant","content":"mantle text"}}],"usage":{"prompt_tokens":9,"completion_tokens":4}}`)
		default:
			w.WriteHeader(404)
			return
		}
		if stream != nil {
			w.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
			for i := 0; i < len(stream); i += 7 {
				_, _ = w.Write(stream[i:min(i+7, len(stream))])
				w.(http.Flusher).Flush()
			}
		}
	}))
	defer up.Close()
	s, st := openM1TestServer(t)
	user, key := p0aUser(t, s)
	for _, tc := range []struct {
		model    string
		upstream string
		proto    domain.ProtocolType
		cfg      domain.OutboundProfile
		cred     string
	}{
		{"converse", "arn:aws:bedrock:us-west-2:123456789012:inference-profile/us.anthropic.claude", domain.ProtocolOpenAIChat,
			domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthSigV4, AWS: &domain.AWSOutbound{API: "converse", Region: "us-west-2"}},
			`{"access_key_id":"fixture-access-id","secret_access_key":"offline-signing-secret","session_token":"offline-session-value"}`},
		{"invoke", "anthropic.claude-v1:0", domain.ProtocolAnthropic,
			domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthAPIKey, AWS: &domain.AWSOutbound{API: "invoke"}},
			`{"api_key":"bedrock-fixture-api"}`},
		{"mantle", "internal-mantle", domain.ProtocolOpenAIChat,
			domain.OutboundProfile{CloudProvider: domain.CloudAWS, AuthMode: domain.AuthAPIKey, AWS: &domain.AWSOutbound{API: "mantle"}},
			`{"api_key":"bedrock-fixture-api"}`},
	} {
		cloudTestRoute(t, st, domain.Provider{BaseURL: up.URL, ProtocolType: tc.proto, OutboundProfile: tc.cfg, AuthConfigJSON: tc.cred},
			tc.model, tc.upstream, "", domain.ModalityLLM)
		if tc.model == "converse" {
			model, err := st.GetModel(t.Context(), tc.model)
			if err != nil {
				t.Fatal(err)
			}
			model.BillingMode = domain.BillingItems
			model.RetailSpecJSON = `{"v":1,"items":[{"meter":"input_tokens","basis":1,"tiers":[{"price_micro":3}]},{"meter":"output_tokens","basis":1,"tiers":[{"price_micro":2}]},{"meter":"cache_read_tokens","basis":1,"tiers":[{"price_micro":1}]},{"meter":"cache_write_5m_tokens","basis":1,"tiers":[{"price_micro":4}]},{"meter":"cache_write_1h_tokens","basis":1,"tiers":[{"price_micro":4}]},{"meter":"reasoning_tokens","basis":1,"tiers":[{"price_micro":5}]}]}`
			_, err = st.UpsertModel(t.Context(), model)
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, stream := range []bool{false, true} {
			if stream && tc.model == "mantle" {
				continue
			}
			w := p0aCall(t, s, key, "/v1/chat/completions", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hello"}],"stream":%t}`, tc.model, stream), 200)
			for _, denied := range []string{"offline-signing-secret", "offline-session-value", "bedrock-fixture-api", "internal-mantle"} {
				if strings.Contains(w.Body.String(), denied) {
					t.Fatal("cloud credential or model escaped")
				}
			}
			if !strings.Contains(w.Body.String(), "text") && !strings.Contains(w.Body.String(), "hello from Bedrock") {
				t.Fatal("inference response missing text")
			}
			if tc.model == "converse" {
				rows, err := st.ListUsageRecords(t.Context(), user.ID, 1)
				if err != nil || len(rows) != 1 || rows[0].InputTokens != 12 || rows[0].OutputTokens != 6 ||
					rows[0].CachedInputTokens != 4 || rows[0].CacheWriteTokens != 2 || rows[0].ReasoningTokens != 3 || rows[0].ChargeMicro != 75 {
					t.Fatal("incorrect Converse settlement counts", err)
				}
			}
		}
	}
}
