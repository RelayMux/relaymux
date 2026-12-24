package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func m14PluginRoute(t *testing.T, st *store.Store, base string, model domain.Model, plugin, config, cost string) {
	t.Helper()
	ctx := t.Context()
	model.Enabled = true
	model.MinHoldMicro = 1000
	if _, err := st.UpsertModel(ctx, model); err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{
		Name: model.ID, BaseURL: base, APIKey: arkFixtureKey, ProtocolType: domain.ProtocolOpenAIChat, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "private-" + model.ID,
		PluginID: plugin, PluginConfigJSON: config, CostSpecJSON: cost, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func m14RangeStore(t *testing.T, st *store.Store) {
	t.Helper()
	type object struct {
		body []byte
		kind string
	}
	var mu sync.Mutex
	objects := map[string]object{}
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			objects[r.URL.Path] = object{raw, r.Header.Get("Content-Type")}
		case http.MethodGet:
			item, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", item.kind)
			http.ServeContent(w, r, "fixture.mp4", time.Time{}, bytes.NewReader(item.body))
		default:
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(s3.Close)
	_, err := st.SaveMediaS3Settings(t.Context(), domain.Actor{UserID: "fixture-admin"}, domain.S3Config{
		Enabled: true, Endpoint: s3.URL, Bucket: "custody", Region: "test", ForcePathStyle: true,
		AccessKeyID: "fixture-store-key", SecretAccessKey: "fixture-store-secret",
	}, false)
	if err != nil {
		t.Fatal(err)
	}
}

func TestM14OpenAIVideoLoopback(t *testing.T) {
	const video = "0123456789"
	var submits, deletes, protectedFetches, directFetches atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn/fixture.mp4" {
			directFetches.Add(1)
			if r.Header.Get("Authorization") != "" {
				t.Error("direct media received provider credentials")
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, video)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+arkFixtureKey {
			t.Error("provider request is missing its static key")
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/videos", "POST /v1/videos/generations":
			submits.Add(1)
			var body struct {
				Model      string   `json:"model"`
				Prompt     string   `json:"prompt"`
				Seconds    string   `json:"seconds"`
				References []string `json:"reference_images"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Seconds != "6" || len(body.References) != 1 ||
				(body.Prompt == "protected") != (r.URL.Path == "/v1/videos/generations") ||
				!strings.HasPrefix(body.Model, "private-m14-video-") {
				t.Errorf("unexpected video submission %s: %+v, %v", r.URL.Path, body, err)
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(202)
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, "job-"+body.Prompt)
		case "GET /v1/videos/job-direct":
			_, _ = fmt.Fprintf(w, `{"status":"succeeded","data":{"video_url":%q},"usage":{"output_video_ms":4750,"input_video_ms":900,"output_tokens":47}}`, "http://"+r.Host+"/cdn/fixture.mp4")
		case "GET /v1/videos/job-protected":
			_, _ = io.WriteString(w, `{"status":"completed","duration_ms":4950}`)
		case "GET /v1/videos/job-protected/content":
			protectedFetches.Add(1)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, video)
		case "DELETE /v1/videos/job-cancel":
			deletes.Add(1)
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected video provider call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(up.Close)
	s, st := openM1TestServer(t)
	user, key := p0aUser(t, s)
	m14RangeStore(t, st)
	const secondsModel = "m14-video-seconds"
	const callsModel = "m14-video-calls"
	m14PluginRoute(t, st, up.URL, domain.Model{ID: secondsModel, Modality: domain.ModalityVideo, BillingMode: domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`}, "openai-videos", "", "")
	m14PluginRoute(t, st, up.URL+"/v1", domain.Model{ID: callsModel, Modality: domain.ModalityVideo, BillingMode: domain.BillingPerCall, FixedMicro: 7000},
		"openai-videos", `{"path_profile":"videos_generations"}`, "")
	for _, field := range []string{"reference_images", "reference_videos", "reference_audios"} {
		body := fmt.Sprintf(`{"model":%q,"prompt":"validate","%s":["http://127.0.0.1/reference"]}`, secondsModel, field)
		arkCall(t, s, key, "POST", "/v1/videos", body, nil, 400)
	}
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	for _, field := range [][2]string{
		{"model", secondsModel}, {"prompt", "validate"},
		{"reference_images", "https://203.0.113.1/reference.png"}, {"reference_images", "http://127.0.0.1/reference"},
	} {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	arkCall(t, s, key, "POST", "/v1/videos", form.String(), map[string]string{"Content-Type": writer.FormDataContentType()}, 400)
	if submits.Load() != 0 {
		t.Fatal("blocked media validation reached the fixture")
	}

	create := func(t *testing.T, model, prompt string) (string, string) {
		t.Helper()
		body := fmt.Sprintf(`{"model":%q,"prompt":%q,"seconds":"6","reference_images":["data:image/png;base64,aQ=="]}`, model, prompt)
		response := arkCall(t, s, key, "POST", "/v1/videos", body, nil, 202)
		created := arkJSON(t, response)
		if created["status"] != "queued" || created["object"] != "video" {
			t.Fatalf("invalid video projection: %+v", created)
		}
		id, ok := created["id"].(string)
		if !ok || id == "" || strings.HasPrefix(id, "job-") {
			t.Fatal("missing white-label video ID")
		}
		return id, response.Header().Get("X-RelayMux-Request-Id")
	}
	for _, tc := range []struct {
		prompt, model, duration string
		charge                  int64
	}{{"direct", secondsModel, "4.75", 9500}, {"protected", callsModel, "4.95", 7000}} {
		t.Run(tc.prompt, func(t *testing.T) {
			id, requestID := create(t, tc.model, tc.prompt)
			path := "/v1/videos/" + id
			arkRunPoller(t, s)
			if got := arkJSON(t, arkCall(t, s, key, "GET", path, "", nil, 200)); got["status"] != "in_progress" {
				t.Fatalf("expected running video: %+v", got)
			}
			if err := st.UpdateTaskPollProgress(t.Context(), id, time.Now().Add(-time.Second)); err != nil {
				t.Fatal(err)
			}
			arkRunPoller(t, s)
			if got := arkJSON(t, arkCall(t, s, key, "GET", path, "", nil, 200)); got["status"] != "completed" || got["seconds"] != tc.duration || got["model"] != tc.model {
				t.Fatalf("invalid completed video: %+v", got)
			}
			for _, req := range []struct {
				method, wantBody string
				ranged           bool
			}{{"HEAD", "", false}, {"GET", video, false}, {"GET", "2345", true}, {"HEAD", "", true}} {
				headers := map[string]string{}
				status := http.StatusOK
				if req.ranged {
					headers["Range"] = "bytes=2-5"
					status = http.StatusPartialContent
				}
				out := arkCall(t, s, key, req.method, path+"/content", "", headers, status)
				if out.Body.String() != req.wantBody || out.Header().Get("Accept-Ranges") != "bytes" ||
					out.Header().Get("Content-Type") != "video/mp4" || (req.ranged && out.Header().Get("Content-Range") != "bytes 2-5/10") {
					t.Fatalf("invalid video content projection: %s %v", out.Body.String(), out.Header())
				}
			}
			arkCheckCharge(t, st, user.ID, requestID, tc.charge)
		})
	}
	before, err := st.GetUserByID(t.Context(), user.ID)
	if err != nil || before.HeldMicro != 0 {
		t.Fatalf("pre-cancellation wallet: %+v, %v", before, err)
	}
	id, requestID := create(t, secondsModel, "cancel")
	arkRunPoller(t, s)
	if held, err := st.GetUserByID(t.Context(), user.ID); err != nil || held.HeldMicro <= 0 {
		t.Fatalf("missing video hold: %+v, %v", held, err)
	}
	if got := arkJSON(t, arkCall(t, s, key, "DELETE", "/v1/videos/"+id, "", nil, 200)); got["deleted"] != true {
		t.Fatal("video cancellation was not acknowledged")
	}
	after, err := st.GetUserByID(t.Context(), user.ID)
	if err != nil || after.HeldMicro != 0 || after.BalanceMicro != before.BalanceMicro {
		t.Fatalf("video hold not fully released: before=%+v after=%+v err=%v", before, after, err)
	}
	arkCheckCharge(t, st, user.ID, requestID, 0)
	if submits.Load() != 3 || deletes.Load() != 1 || protectedFetches.Load() != 1 || directFetches.Load() != 1 {
		t.Fatal("video provider and custody calls did not match the fixtures")
	}
}

func TestM14OpenAIImageTierAndTokenSettlement(t *testing.T) {
	s, st, key, _, base := newArkTestServer(t, func(base string, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cdn/artwork.webp" && r.Method == "GET" {
			if r.Header.Get("Authorization") != "" {
				t.Error("image CDN received provider credentials")
			}
			_, _ = io.WriteString(w, "webp-bytes")
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" || body["output_format"] != "webp" ||
			body["aspect_ratio"] != "4:3" || body["watermark"] != false || body["seed"] != float64(0) {
			t.Errorf("image extension fields missing on %s: %+v, %v", r.URL.Path, body, err)
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/v1/images/generations":
			if body["model"] != "private-m14-tier-image" || (body["resolution"] != "1K" && body["resolution"] != "2K") {
				t.Errorf("unexpected image generation: %+v", body)
			}
		case "/v1/images/edits":
			if body["model"] != "private-m14-token-image" || body["images"] == nil || body["resolution"] != "2K" {
				t.Errorf("unexpected image edit: %+v", body)
			}
		default:
			t.Errorf("unexpected upstream image request: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":[{"url":%q},{"b64_json":"data:image/jpeg;base64,anBlZy1ieXRlcw=="}],"output_format":"webp","usage":{"input_tokens":17,"output_tokens":23,"total_tokens":40}}`, base+"/cdn/artwork.webp")
	})
	const tierModel = "m14-tier-image"
	const tokenModel = "m14-token-image"
	if _, err := st.SaveCommerceSettings(t.Context(), domain.Actor{UserID: "fixture-admin"}, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	m14PluginRoute(t, st, base, domain.Model{ID: tierModel, Modality: domain.ModalityImage, BillingMode: domain.BillingItems,
		RetailSpecJSON: `{"v":1,"specs":[{"resolution":"1K","aspect_ratio":"4:3"},{"resolution":"2K","aspect_ratio":"4:3"}],"items":[{"meter":"images","basis":1,"when":{"resolution":"1K","aspect_ratio":"4:3"},"tiers":[{"price_micro":400}]},{"meter":"images","basis":1,"when":{"resolution":"2K","aspect_ratio":"4:3"},"tiers":[{"price_micro":800}]}]}`},
		"openai-images", "", `{"v":1,"currency":"USD","items":[{"meter":"output_tokens","basis":1,"max_per_unit":50,"tiers":[{"price_micro":3}]}]}`)
	m14PluginRoute(t, st, base, domain.Model{ID: tokenModel, Modality: domain.ModalityImage, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 2_000_000, OutputMicroPer1M: 5_000_000}, "openai-images", "", "")
	for _, tc := range []struct {
		model, resolution, endpoint, extra string
		charge                             int64
	}{
		{tierModel, "1K", "/v1/images/generations", "", 800},
		{tierModel, "2K", "/v1/images/generations", "", 1600},
		{tokenModel, "2K", "/v1/images/edits", `,"images":[{"file_id":"fixture-source"}]`, 149},
	} {
		body := fmt.Sprintf(`{"model":%q,"prompt":"Artwork","n":2,"resolution":%q,"aspect_ratio":"4:3","output_format":"webp","watermark":false,"seed":0%s}`, tc.model, tc.resolution, tc.extra)
		w := arkCall(t, s, key, "POST", tc.endpoint, body, nil, 200)
		result := arkJSON(t, w)
		items, ok := result["data"].([]any)
		if !ok || len(items) != 2 || result["model"] != tc.model {
			t.Fatalf("incorrect image projection: %+v", result)
		}
		for i, want := range []struct{ kind, body string }{{"image/webp", "webp-bytes"}, {"image/jpeg", "jpeg-bytes"}} {
			item := items[i].(map[string]any)
			path, _ := item["url"].(string)
			if !strings.HasPrefix(path, "/v1/media/") || item["content_type"] != want.kind {
				t.Fatalf("image escaped custody or changed MIME: %+v", item)
			}
			raw := arkCall(t, s, key, "GET", path, "", nil, 200)
			if raw.Header().Get("Content-Type") != want.kind || raw.Body.String() != want.body {
				t.Fatal("staged image MIME or bytes differ")
			}
		}
		usage, supplier, err := st.GetUsageByRequestID(t.Context(), w.Header().Get("X-RelayMux-Request-Id"))
		if err != nil || usage.ChargeMicro != tc.charge || usage.InputTokens != 17 || usage.OutputTokens != 23 {
			t.Fatalf("unexpected image settlement: %+v, %v", usage, err)
		}
		if tc.model == tierModel && (len(supplier) != 1 || supplier[0].CostMicro != 69) {
			t.Fatalf("unexpected per-token purchase cost for per-image retail: %+v", supplier)
		}
	}
	history, err := st.ReferenceReplayUsage(t.Context(), tierModel, 10)
	if err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
	model, err := st.GetModel(t.Context(), tierModel)
	if err != nil {
		t.Fatal(err)
	}
	prices, err := s.prices(t.Context(), model)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := st.ListRoutesForModel(t.Context(), tierModel, false)
	if err != nil || len(routes) != 1 {
		t.Fatal(routes, err)
	}
	purchase, err := prices.Purchase(routes[0].Route)
	if err != nil {
		t.Fatal(err)
	}
	totals := referenceReplayTotals{quote: pricing.QuoteSnapshot{Version: 2, Retail: prices.Retail, RetailPPM: domain.MicroScale,
		Purchase: purchase, CostPPM: domain.MicroScale}}
	for _, record := range history {
		totals.add(record)
	}
	replayed := totals.result()
	if totals.matched != 2 || replayed["retail_micro"] != "2400" || replayed["cost_micro"] != "138" {
		t.Fatalf("image resolution and actual token replay: %+v", replayed)
	}
}

func TestM14StaticKeyFourProtocolLoopback(t *testing.T) {
	const staticKey = "m14-fake-provider-key"
	const privateModel = "private-m14-llm"
	const publicModel = "m14-public-llm"
	for _, tc := range []struct {
		protocol                         domain.ProtocolType
		clientPath, upstreamPath         string
		header, value, body, stream      string
		input, output, writes, reasoning int64
	}{
		{
			domain.ProtocolOpenAIChat, "/v1/chat/completions", "/v1/chat/completions", "Authorization", "Bearer " + staticKey,
			`{"model":"m14-public-llm","stream":true,"messages":[{"role":"user","content":"weather-fixture"}],"tools":[{"type":"function","function":{"name":"lookup_city","parameters":{"type":"object"}}}]}`,
			`data: {"id":"chat-1","object":"chat.completion.chunk","model":"private-m14-llm","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"lookup_city","arguments":"{}"}}]},"finish_reason":null}]}

data: {"id":"chat-1","object":"chat.completion.chunk","model":"private-m14-llm","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: {"id":"chat-1","object":"chat.completion.chunk","model":"private-m14-llm","choices":[],"usage":{"prompt_tokens":17,"completion_tokens":11,"prompt_tokens_details":{"cached_tokens":3},"completion_tokens_details":{"reasoning_tokens":4}}}

data: [DONE]

`, 14, 7, 0, 4,
		},
		{
			domain.ProtocolOpenAIResponses, "/v1/responses", "/v1/responses", "Authorization", "Bearer " + staticKey,
			`{"model":"m14-public-llm","stream":true,"input":"weather-fixture","tools":[{"type":"function","name":"lookup_city","parameters":{"type":"object"}}]}`,
			`event: response.output_item.added
data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc-1","call_id":"call-1","name":"lookup_city","arguments":""}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","item_id":"fc-1","output_index":0,"delta":"{}"}

event: response.completed
data: {"type":"response.completed","response":{"id":"resp-1","object":"response","model":"private-m14-llm","status":"completed","output":[{"type":"function_call","id":"fc-1","call_id":"call-1","name":"lookup_city","arguments":"{}"}],"usage":{"input_tokens":17,"output_tokens":11,"input_tokens_details":{"cached_tokens":3},"output_tokens_details":{"reasoning_tokens":4}}}}

`, 14, 7, 0, 4,
		},
		{
			domain.ProtocolAnthropic, "/v1/messages", "/v1/messages", "x-api-key", staticKey,
			`{"model":"m14-public-llm","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"weather-fixture"}],"tools":[{"name":"lookup_city","input_schema":{"type":"object"}}]}`,
			`event: message_start
data: {"type":"message_start","message":{"id":"msg-1","type":"message","role":"assistant","model":"private-m14-llm","content":[],"usage":{"input_tokens":17,"output_tokens":0,"cache_read_input_tokens":3,"cache_creation_input_tokens":5}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tool-1","name":"lookup_city","input":{}}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":11}}

event: message_stop
data: {"type":"message_stop"}

`, 17, 11, 5, 0,
		},
		{
			domain.ProtocolGemini, "/v1beta/models/m14-public-llm:streamGenerateContent?alt=sse", "/v1beta/models/private-m14-llm:streamGenerateContent", "x-goog-api-key", staticKey,
			`{"contents":[{"role":"user","parts":[{"text":"weather-fixture"}]}],"tools":[{"functionDeclarations":[{"name":"lookup_city","parameters":{"type":"object"}}]}]}`,
			`data: {"modelVersion":"private-m14-llm","candidates":[{"index":0,"content":{"role":"model","parts":[{"functionCall":{"name":"lookup_city","args":{}}}]},"finishReason":"STOP"}]}

data: {"usageMetadata":{"promptTokenCount":17,"candidatesTokenCount":11,"cachedContentTokenCount":3,"thoughtsTokenCount":4}}

`, 14, 11, 0, 4,
		},
	} {
		t.Run(string(tc.protocol), func(t *testing.T) {
			srv, st := openM1TestServer(t)
			_, key := p0aUser(t, srv)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				if err != nil || r.Method != "POST" || r.URL.Path != tc.upstreamPath || r.Header.Get(tc.header) != tc.value ||
					bytes.Contains(raw, []byte(publicModel)) || !bytes.Contains(raw, []byte("lookup_city")) {
					t.Errorf("unexpected upstream request on %s: %s %s, %v", tc.protocol, r.Method, r.URL.Path, err)
					w.WriteHeader(502)
					return
				}
				if tc.protocol != domain.ProtocolGemini {
					var fields map[string]any
					if json.Unmarshal(raw, &fields) != nil || fields["model"] != privateModel {
						t.Error("missing upstream model remap")
					}
				}
				if bytes.Contains(raw, []byte("reject-this")) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					_, _ = fmt.Fprintf(w, `{"error":{"message":%q}}`, staticKey+" "+privateModel+" "+r.Host)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, tc.stream)
			}))
			defer upstream.Close()
			if _, err := st.UpsertModel(t.Context(), domain.Model{
				ID: publicModel, Enabled: true, BillingMode: domain.BillingItems, MinHoldMicro: 1000,
				RetailSpecJSON: `{"v":1,"items":[{"meter":"input_tokens","basis":1,"tiers":[{"price_micro":2}]},{"meter":"output_tokens","basis":1,"tiers":[{"price_micro":5}]},{"meter":"cache_read_tokens","basis":1,"tiers":[{"price_micro":1}]},{"meter":"cache_write_tokens","basis":1,"tiers":[{"price_micro":3}]},{"meter":"reasoning_tokens","basis":1,"tiers":[{"price_micro":7}]}]}`,
			}); err != nil {
				t.Fatal(err)
			}
			p0aProvider(t, st, domain.Provider{Name: "m14-static-key", ProtocolType: tc.protocol, BaseURL: upstream.URL, APIKey: staticKey}, publicModel, privateModel, 1)
			w := p0aCall(t, srv, key, tc.clientPath, tc.body, 200)
			if !strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(w.Body.String(), "lookup_city") {
				t.Fatal("native tool call was not streamed")
			}
			usage, _, err := st.GetUsageByRequestID(t.Context(), w.Header().Get("X-RelayMux-Request-Id"))
			wantCharge := 2*tc.input + 5*tc.output + 3 + 3*tc.writes + 7*tc.reasoning
			if err != nil || usage.Protocol != tc.protocol || !usage.IsStream || usage.InputTokens != tc.input || usage.OutputTokens != tc.output ||
				usage.CachedInputTokens != 3 || usage.ReasoningTokens != tc.reasoning || usage.CacheWriteTokens != tc.writes || usage.ChargeMicro != wantCharge {
				t.Fatalf("incorrect SSE settlement (want %d): %+v, %v", wantCharge, usage, err)
			}
			bad := p0aCall(t, srv, key, tc.clientPath, strings.Replace(tc.body, "weather-fixture", "reject-this", 1), 400)
			for _, secret := range []string{staticKey, privateModel, strings.TrimPrefix(upstream.URL, "http://")} {
				if strings.Contains(bad.Body.String(), secret) || strings.Contains(w.Body.String(), secret) {
					t.Fatal("upstream fixture data escaped in a public response")
				}
			}
		})
	}
}

func TestM14ArkSeedAudioDurationAndTracks(t *testing.T) {
	const model = "m14-seed-audio-1-5"
	const wavHeader = "RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00"
	wavTracks := map[string]string{
		"dialogue.wav": wavHeader + "\x00\x00\x01\x00",
		"music.wav":    wavHeader + "\x01\x00\x02\x00",
	}
	fixture, err := os.ReadFile("../../tests/golden/multimodal/ark-seed-audio.json")
	if err != nil {
		t.Fatal(err)
	}
	srv, st, key, owner, base := newArkTestServer(t, func(base string, w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("X-Tos-Signature") != "fixture" {
				t.Error("audio artifact fetch did not preserve its anonymous signed URL")
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.WriteString(w, wavTracks[strings.TrimPrefix(r.URL.Path, "/cdn/")])
			return
		}
		var body struct {
			Model   string `json:"model"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" ||
			r.URL.Path != "/api/v3/contents/generations" || body.Model != "private-"+model || len(body.Content) != 1 {
			t.Errorf("bad Ark Seed Audio request: %s %s, %v", r.Method, r.URL.Path, err)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if body.Content[0].Text == "final" {
			_, _ = w.Write(bytes.ReplaceAll(fixture, []byte("https://media.example.test"), []byte(base)))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "private-" + model, "output_format": "wav", "usage": map[string]int{"duration_ms": 2000},
			"content": map[string]any{"audios": []map[string]string{
				{"url": base + "/cdn/dialogue.wav?X-Tos-Signature=fixture", "type": "speaker"},
				{"url": base + "/cdn/music.wav?X-Tos-Signature=fixture", "type": "bgm"},
			}},
		})
	})
	arkTestModel(t, st, base+"/api/v3", model, domain.ModalityAudio, "volcengine-audio",
		`{"v":1,"items":[{"meter":"audio_ms","basis":1,"tiers":[{"price_micro":3}]}]}`)
	for _, tc := range []struct {
		prompt string
		ms     int64
	}{{"final", 1572}, {"duration-only", 2000}} {
		body := fmt.Sprintf(`{"model":%q,"content":[{"type":"text","text":%q}],"output_format":"wav"}`, model, tc.prompt)
		created := arkCall(t, srv, key, "POST", "/v1/audio/generations", body, nil, 202)
		id := arkJSON(t, created)["id"].(string)
		arkRunPoller(t, srv)
		deadline := time.Now().Add(5 * time.Second)
		var task domain.AsyncTask
		for {
			var err error
			task, err = st.GetAsyncTask(t.Context(), id, false)
			if err != nil {
				t.Fatal(err)
			}
			if task.Status.IsTerminal() || !time.Now().Before(deadline) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if task.Status != domain.TaskCompleted {
			t.Fatalf("audio task %s: %s", task.Status, task.ErrorCode)
		}
		result := arkJSON(t, arkCall(t, srv, key, "GET", "/v1/tasks/"+id, "", nil, 200))["result"].(map[string]any)
		tracks := result["content"].(map[string]any)["audios"].([]any)
		if len(tracks) != 2 {
			t.Fatal("expected two independently hosted tracks")
		}
		for i, kind := range []string{"speaker", "bgm"} {
			track := tracks[i].(map[string]any)
			path := track["url"].(string)
			signed, err := url.Parse(path)
			if err != nil || track["type"] != kind || signed.Host != "" || !strings.HasPrefix(signed.Path, "/v1/media/") ||
				signed.Query().Get("sig") == "" || signed.Query().Get("exp") == "" || signed.Query().Has("X-Tos-Signature") {
				t.Fatal("track is missing its white-label custody URL or metadata")
			}
			raw := arkCall(t, srv, "", "GET", path, "", nil, 200)
			name := []string{"dialogue.wav", "music.wav"}[i]
			if raw.Header().Get("Content-Type") != "audio/wav" || raw.Body.String() != wavTracks[name] {
				t.Fatal("downloaded track has incorrect bytes or MIME")
			}
		}
		arkCheckCharge(t, st, owner, task.RequestID, 3*tc.ms)
	}
}
