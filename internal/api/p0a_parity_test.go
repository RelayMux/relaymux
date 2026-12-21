package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func p0aGolden(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../tests/golden/p0a/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func p0aUser(t *testing.T, srv *Server) (domain.User, string) {
	t.Helper()
	user, err := srv.AuthService().CreateUser(t.Context(), "p0a@example.test", "ParityFixture123!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := srv.AuthService().CreateAPIKey(t.Context(), user.ID, "p0a", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return user, key
}

func p0aProvider(t *testing.T, st *store.Store, p domain.Provider, model, upstream string, priority int) domain.Provider {
	t.Helper()
	p.Enabled = true
	p, err := st.CreateProvider(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateRoute(t.Context(), domain.ModelRoute{
		ModelID: model, ProviderID: p.ID, UpstreamModel: upstream, Enabled: true, Priority: priority,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func p0aCall(t *testing.T, srv *Server, key, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s returned %d, want %d: %s", path, w.Code, want, w.Body.String())
	}
	return w
}

func TestP0AProviderGoldenMatrix(t *testing.T) {
	var cases []struct {
		Preset, Base, Path, Probe, Auth, Client string
		IncludeUsage                            *bool `json:"include_usage"`
		Cached                                  int64
	}
	if err := json.Unmarshal(p0aGolden(t, "providers.json"), &cases); err != nil {
		t.Fatal(err)
	}
	srv, st := openM1TestServer(t)
	user, key := p0aUser(t, srv)
	for i, tc := range cases {
		t.Run(fmt.Sprintf("%s-%d", tc.Preset, i), func(t *testing.T) {
			preset, ok := catalog.LookupOutboundPreset(tc.Preset)
			if !ok {
				t.Fatal("missing preset")
			}
			proto := preset.Protocol
			if tc.Client == "/v1/responses" {
				proto = domain.ProtocolOpenAIResponses
			}
			model := fmt.Sprintf("p0a-model-%d", i)
			if _, err := st.UpsertModel(t.Context(), domain.Model{
				ID: model, Enabled: true, InputMicroPer1M: 3_000_000, OutputMicroPer1M: 2_000_000, CacheReadMicroPer1M: 1_000_000,
			}); err != nil {
				t.Fatal(err)
			}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				auth := "fixture-up-key"
				if tc.Auth == "Authorization" {
					auth = "Bearer " + auth
				}
				if r.Header.Get(tc.Auth) != auth {
					t.Error("upstream auth header mismatch")
				}
				if r.Method == http.MethodGet {
					if r.URL.Path != tc.Probe {
						t.Errorf("probe path %s, want %s", r.URL.Path, tc.Probe)
					}
					_, _ = io.WriteString(w, "{}")
					return
				}
				if r.URL.Path != tc.Path {
					t.Errorf("dispatch path %s, want %s", r.URL.Path, tc.Path)
				}
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				if proto != domain.ProtocolGemini && payload["model"] != "raw-model" {
					t.Error("incorrect upstream model")
				}
				w.Header().Set("Content-Type", "application/json")
				switch proto {
				case domain.ProtocolAnthropic:
					if r.Header.Get("anthropic-version") == "" {
						t.Error("Anthropic version missing")
					}
					_, _ = io.WriteString(w, `{"id":"msg","model":"raw-model","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":2}}`)
				case domain.ProtocolGemini:
					_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":2}}`)
				case domain.ProtocolOpenAIResponses:
					_, _ = io.WriteString(w, `{"id":"res","model":"raw-model","output":[],"usage":{"input_tokens":10,"output_tokens":2}}`)
				default:
					if tc.IncludeUsage == nil {
						t.Error("stream policy fixture missing")
						w.WriteHeader(400)
						return
					}
					options, has := payload["stream_options"]
					if *tc.IncludeUsage {
						m, _ := options.(map[string]any)
						if m["include_usage"] != true {
							t.Error("stream usage was not requested")
						}
					} else if has {
						w.WriteHeader(400)
						return
					}
					usage := `{"prompt_tokens":10,"completion_tokens":2}`
					if tc.Cached != 0 {
						usage = `{"prompt_cache_hit_tokens":6,"prompt_cache_miss_tokens":4,"completion_tokens":2}`
					}
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprintf(w, "data: {\"id\":\"chat\",\"model\":\"raw-model\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}],\"usage\":%s}\n\ndata: [DONE]\n\n", usage)
				}
			}))
			defer up.Close()
			p := p0aProvider(t, st, domain.Provider{Name: model, ProtocolType: proto, BaseURL: up.URL + tc.Base,
				APIKey: "fixture-up-key", OutboundProfile: preset.Profile}, model, "raw-model", 0)
			probe, err := srv.catalog.ProbeProvider(t.Context(), p.ID)
			if err != nil || !probe.OK {
				t.Fatalf("probe failed: %+v %v", probe, err)
			}
			var endpoint, input string
			switch proto {
			case domain.ProtocolAnthropic:
				endpoint, input = "/v1/messages", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hello"}],"max_tokens":5}`, model)
			case domain.ProtocolGemini:
				endpoint, input = "/v1beta/models/"+model+":generateContent", `{"contents":[{"parts":[{"text":"hello"}]}]}`
			case domain.ProtocolOpenAIResponses:
				endpoint, input = "/v1/responses", fmt.Sprintf(`{"model":%q,"input":"hello"}`, model)
			default:
				endpoint, input = "/v1/chat/completions", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hello"}],"stream":true}`, model)
				if tc.Preset == "vllm" {
					input = strings.TrimSuffix(input, "}") + `,"stream_options":{"include_usage":true}}`
				}
			}
			w := p0aCall(t, srv, key, endpoint, input, 200)
			if strings.Contains(w.Body.String(), "raw-model") || (proto != domain.ProtocolGemini && !strings.Contains(w.Body.String(), model)) {
				t.Fatal("public model rewrite failed", w.Body.String())
			}
			rows, err := st.ListUsageRecords(t.Context(), user.ID, 1)
			want := int64(34) - 2*tc.Cached
			if err != nil || len(rows) != 1 || rows[0].ModelID != model || rows[0].ChargeMicro != want ||
				rows[0].InputTokens != 10-tc.Cached || rows[0].CachedInputTokens != tc.Cached {
				t.Fatalf("incorrect settlement: %+v %v", rows, err)
			}
		})
	}
}

func TestP0AEmbeddingsSettlementAndFailover(t *testing.T) {
	srv, st := openM1TestServer(t)
	user, key := p0aUser(t, srv)
	ctx := t.Context()
	for _, m := range []string{"embed-openai", "embed-gemini"} {
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: m, Enabled: true, Modality: domain.ModalityEmbedding, InputMicroPer1M: 3_000_000,
		}); err != nil {
			t.Fatal(err)
		}
	}
	oa := p0aGolden(t, "openai_embeddings.json")
	gem := p0aGolden(t, "gemini_embeddings.json")
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/embeddings" {
			t.Error("wrong primary path", r.URL.Path)
		}
		// Duplicate index invalidates the whole response and trips failover.
		_, _ = io.WriteString(w, strings.ReplaceAll(string(oa), `"index": 1`, `"index": 0`))
	}))
	defer primary.Close()
	bad := p0aProvider(t, st, domain.Provider{Name: "primary", BaseURL: primary.URL + "/v2", ProtocolType: domain.ProtocolOpenAIChat}, "embed-openai", "internal-primary", 0)
	openai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/embeddings" {
			t.Error("wrong fallback path", r.URL.Path)
		}
		var m struct {
			Model      string   `json:"model"`
			Input      []string `json:"input"`
			Dimensions int      `json:"dimensions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil || m.Model != "private-upstream-embedding" ||
			len(m.Input) != 2 || m.Input[0] != "alpha" || m.Input[1] != "beta" || m.Dimensions != 2 {
			t.Errorf("incorrect embedding upstream payload: %+v %v", m, err)
		}
		_, _ = w.Write(oa)
	}))
	defer openai.Close()
	preset, _ := catalog.LookupOutboundPreset("volcengine")
	p0aProvider(t, st, domain.Provider{Name: "ark", BaseURL: openai.URL, ProtocolType: preset.Protocol,
		OutboundProfile: preset.Profile}, "embed-openai", "private-upstream-embedding", 1)
	gemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model    string `json:"model"`
			Requests []struct {
				Model string `json:"model"`
			} `json:"requests"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/v1beta/models/private-embed:embedContent":
			if payload.Model != "models/private-embed" {
				t.Error("wrong Gemini body model", payload.Model)
			}
			_, _ = w.Write(gem)
		case "/v1beta/models/private-embed:batchEmbedContents":
			if len(payload.Requests) != 2 || payload.Requests[1].Model != "models/private-embed" {
				t.Error("wrong Gemini batch payload", payload)
			}
			_, _ = io.WriteString(w, `{"embeddings":[{"values":[0.125,0.25]},{"values":[0.5,0.75]}],"usageMetadata":{"promptTokenCount":17}}`)
		default:
			t.Error("wrong Gemini embedding path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer gemini.Close()
	p0aProvider(t, st, domain.Provider{Name: "gemini", BaseURL: gemini.URL, ProtocolType: domain.ProtocolGemini}, "embed-gemini", "models/private-embed", 0)

	denied, err := srv.AuthService().CreateUser(ctx, "p0a-denied@example.test", "ParityDenied123!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, restricted, err := srv.AuthService().CreateAPIKey(ctx, denied.ID, "restricted", []string{"some-other-model"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p0aCall(t, srv, restricted, "/v1/embeddings", `{"model":"embed-openai","input":"alpha"}`, 403)

	for _, tc := range []struct {
		path, request, expected string
		tokens                  int64
	}{
		{"/v1/embeddings", `{"model":"embed-openai","input":["alpha","beta"],"dimensions":2}`,
			`{"data":[{"embedding":[0.125,0.25],"index":0,"object":"embedding"},{"embedding":[0.5,0.75],"index":1,"object":"embedding"}],"model":"embed-openai","object":"list","usage":{"prompt_tokens":13,"total_tokens":13}}`, 13},
		{"/v1beta/models/embed-gemini:embedContent", `{"model":"models/embed-gemini","content":{"parts":[{"text":"alpha"}]},"outputDimensionality":2}`,
			`{"embedding":{"values":[0.125,0.25]},"usageMetadata":{"promptTokenCount":11}}`, 11},
		{"/v1beta/models/embed-gemini:batchEmbedContents", `{"requests":[{"model":"models/embed-gemini","content":{"parts":[{"text":"alpha"}]}},{"model":"models/embed-gemini","content":{"parts":[{"text":"beta"}]}}]}`,
			`{"embeddings":[{"values":[0.125,0.25]},{"values":[0.5,0.75]}]}`, 17},
		{"/v1/embeddings", `{"model":"embed-gemini","input":"alpha","encoding_format":"base64"}`,
			`{"data":[{"embedding":"AAAAPgAAgD4=","index":0,"object":"embedding"}],"model":"embed-gemini","object":"list","usage":{"prompt_tokens":11,"total_tokens":11}}`, 11},
	} {
		w := p0aCall(t, srv, key, tc.path, tc.request, 200)
		if strings.TrimSpace(w.Body.String()) != tc.expected {
			t.Fatalf("%s output differed: %s", tc.path, w.Body.String())
		}
		requestID := w.Header().Get("X-RelayMux-Request-Id")
		usage, _, err := st.GetUsageByRequestID(ctx, requestID)
		if err != nil || usage.RequestID != requestID || usage.UserID != user.ID ||
			usage.InputTokens != tc.tokens || usage.ChargeMicro != 3*tc.tokens || usage.OutputTokens != 0 {
			t.Fatalf("wrong embedding token settlement: %+v %v", usage, err)
		}
	}
	bill, err := st.GetUserByID(ctx, user.ID)
	if err != nil || bill.HeldMicro != 0 || user.BalanceMicro-bill.BalanceMicro != 156 {
		t.Fatalf("embedding debit or hold incorrect: %+v %v", bill, err)
	}
	if p, err := st.GetProvider(ctx, bad.ID, false); err != nil || p.CircuitOpenUntil == nil {
		t.Fatal("malformed upstream did not open circuit", err)
	}
}
