package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestP1RerankVendorsAndSettlement(t *testing.T) {
	s, st, key, owner, base := newArkTestServer(t, func(_ string, w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/broken") {
			_, _ = io.WriteString(w, `{"results":[{"index":99,"relevance_score":0.7}]}`)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if body["model"] != "provider-ranker" {
			t.Errorf("wire model: %#v", body)
		}
		if strings.Contains(r.URL.Path, "/services/") {
			if body["input"].(map[string]any)["query"] != "q" || body["parameters"].(map[string]any)["top_n"] != float64(1) {
				t.Errorf("DashScope envelope: %#v", body)
			}
			_, _ = io.WriteString(w, `{"output":{"results":[{"index":1,"relevance_score":0.7}]},"usage":{"total_tokens":17}}`)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/rerank") || body["query"] != "q" || body["top_n"] != float64(1) {
			t.Errorf("standard request: %s %#v", r.URL.Path, body)
		}
		if strings.HasPrefix(r.URL.Path, "/cohere/") {
			if _, ok := body["return_documents"]; ok {
				t.Error("Cohere v2 does not accept return_documents")
			}
		} else if body["return_documents"] != true {
			t.Error("return_documents lost")
		}
		_, _ = io.WriteString(w, `{"results":[{"index":1,"relevance_score":0.7}],"meta":{"billed_units":{"search_units":3,"input_tokens":17}},"id":"private-id"}`)
	})
	for _, tc := range []struct {
		name, prefix string
		format       domain.RerankFormat
		search       bool
	}{
		{"cohere", "/cohere/v2", domain.RerankCohere, true}, {"cohere-v1", "/cohere/v1", domain.RerankCohere, true},
		{"jina", "/jina/v1", "", false}, {"siliconflow", "/siliconflow/v1", "", false}, {"dashscope", "/api/v1", domain.RerankDashScope, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			retail := `{"v":1,"items":[{"meter":"documents","basis":1,"tiers":[{"price_micro":7}]},{"meter":"calls","basis":1,"tiers":[{"price_micro":5}]},{"meter":"input_tokens","basis":1,"tiers":[{"price_micro":2}]}`
			want := int64(53)
			if tc.search {
				retail += `,{"meter":"searches","basis":1,"tiers":[{"price_micro":11}]}`
				want += 33
			}
			retail += "]}"
			model := "rank-" + tc.name
			_, err := st.UpsertModel(t.Context(), domain.Model{ID: model, Modality: domain.ModalityRerank, Enabled: true, BillingMode: domain.BillingItems, RetailSpecJSON: retail})
			if err != nil {
				t.Fatal(err)
			}
			bad := p0aProvider(t, st, domain.Provider{Name: model + "-broken", BaseURL: base + "/broken/v1", APIKey: arkFixtureKey, ProtocolType: domain.ProtocolOpenAIChat, Enabled: true}, model, "provider-ranker", 1)
			p0aProvider(t, st, domain.Provider{Name: model + "-good", BaseURL: base + tc.prefix, APIKey: arkFixtureKey, ProtocolType: domain.ProtocolOpenAIChat,
				OutboundProfile: domain.OutboundProfile{RerankFormat: tc.format}, Enabled: true}, model, "provider-ranker", 2)
			body := fmt.Sprintf(`{"model":%q,"query":"q","documents":["red",{"text":"blue"}],"top_n":1,"return_documents":true}`, model)
			w := arkCall(t, s, key, "POST", "/v1/rerank", body, nil, 200)
			if got := strings.TrimSpace(w.Body.String()); got != fmt.Sprintf(`{"model":%q,"results":[{"document":{"text":"blue"},"index":1,"relevance_score":0.7}]}`, model) {
				t.Fatal(got)
			}
			arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), want)
			circuit, err := st.GetProvider(t.Context(), bad.ID, false)
			if err != nil || circuit.CircuitOpenUntil == nil {
				t.Fatal("malformed response did not open circuit", err)
			}
		})
	}
}

type p1Upload struct{ field, name, kind, body string }

func p1Multipart(t *testing.T, fields map[string]string, files ...p1Upload) (string, map[string]string) {
	t.Helper()
	var buffer bytes.Buffer
	form := multipart.NewWriter(&buffer)
	for key, value := range fields {
		if err := form.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, file.field, file.name))
		h.Set("Content-Type", file.kind)
		part, err := form.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, file.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.String(), map[string]string{"Content-Type": form.FormDataContentType()}
}

func TestP1OpenAIMultipartAndTranscriptionFormats(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\nfixture"
	const wave = "RIFF\x04\x00\x00\x00WAVEtest"
	const callRetail = `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":7}]}]}`
	editResponse, err := os.ReadFile("../../tests/golden/multimodal/openai-image-edit.json")
	if err != nil {
		t.Fatal(err)
	}
	var images, transcripts atomic.Int32
	s, st, key, owner, base := newArkTestServer(t, func(_ string, w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/images/edits":
			images.Add(1)
			if r.Header.Get("Content-Type") == "application/json" {
				var payload struct {
					Images []map[string]string `json:"images"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Images) != 1 || payload.Images[0]["image_url"] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString([]byte(png)) {
					t.Errorf("unexpected JSON edits: %+v %v", payload, err)
				}
			} else {
				checkP1Parts(t, r, "private-p1-image", "edit",
					p1Upload{"image", "one.png", "image/png", png}, p1Upload{"image[]", "two.png", "image/png", png}, p1Upload{"mask", "mask.png", "image/png", png})
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(editResponse)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"b64_json": base64.StdEncoding.EncodeToString([]byte(png))}}})
		case "/v1/audio/transcriptions", "/v1/audio/translations":
			transcripts.Add(1)
			checkP1Parts(t, r, "private-p1-whisper", "prompt", p1Upload{"file", "recording.wav", "audio/wav", wave})
			if r.URL.Path == "/v1/audio/translations" && r.FormValue("language") != "" {
				t.Error("sent language to translations")
			}
			switch r.FormValue("response_format") {
			case "text":
				w.Header().Set("Content-Type", "text/plain")
				_, _ = io.WriteString(w, "hello")
			case "json", "verbose_json":
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"text":"hello","language":"en","duration":1.25,"segments":[{"start":0,"end":1.25,"text":"hello"}]}`)
			default:
				t.Errorf("unexpected response format %q", r.FormValue("response_format"))
			}
		default:
			http.NotFound(w, r)
		}
	})
	arkTestModel(t, st, base, "p1-image", domain.ModalityImage, "openai-images", callRetail)
	arkTestModel(t, st, base, "p1-whisper", domain.ModalityAudio, "openai-audio", callRetail)
	body, headers := p1Multipart(t, map[string]string{"model": "p1-image", "prompt": "edit"}, p1Upload{"image", "one.png", "application/octet-stream", png}, p1Upload{"image[]", "two.png", "image/png", png}, p1Upload{"mask", "mask.png", "image/jpeg", png})
	response := arkCall(t, s, key, "POST", "/v1/images/edits", body, headers, 200)
	if !strings.Contains(response.Body.String(), "/v1/media/") {
		t.Fatal("edited image not hosted")
	}
	usage, _, err := st.GetUsageByRequestID(t.Context(), response.Header().Get("X-RelayMux-Request-Id"))
	if err != nil || usage.InputTokens != 109 || usage.OutputTokens != 425 || usage.ChargeMicro != 7 {
		t.Fatalf("multipart edit usage mismatch: %+v %v", usage, err)
	}
	arkCall(t, s, key, "POST", "/v1/images/edits", fmt.Sprintf(`{"model":"p1-image","images":[{"image_url":"data:image/png;base64,%s"}],"prompt":"edit"}`, base64.StdEncoding.EncodeToString([]byte(png))), nil, 200)
	for _, path := range []string{"/v1/audio/transcriptions", "/v1/audio/translations"} {
		for _, format := range []string{"json", "verbose_json", "text"} {
			body, headers := p1Multipart(t, map[string]string{"model": "p1-whisper", "prompt": "prompt", "language": "en", "response_format": format}, p1Upload{"file", "recording.wav", "audio/wav", wave})
			w := arkCall(t, s, key, "POST", path, body, headers, 200)
			switch format {
			case "json":
				if strings.TrimSpace(w.Body.String()) != `{"text":"hello"}` {
					t.Fatal(w.Body.String())
				}
			case "verbose_json":
				if !strings.Contains(w.Body.String(), `"segments":`) || !strings.Contains(w.Body.String(), `"duration":1.25`) {
					t.Fatal(w.Body.String())
				}
			case "text":
				if w.Body.String() != "hello" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
					t.Fatal(w.Body.String())
				}
			}
			arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), 7)
		}
	}
	arkCall(t, s, key, "POST", "/v1/audio/transcriptions", fmt.Sprintf(`{"model":"p1-whisper","filename":"recording.wav","file_base64":%q,"prompt":"prompt"}`, base64.StdEncoding.EncodeToString([]byte(wave))), nil, 200)
	if images.Load() != 2 || transcripts.Load() != 7 {
		t.Fatal("missing outbound requests")
	}
}

func checkP1Parts(t *testing.T, r *http.Request, model, prompt string, files ...p1Upload) {
	t.Helper()
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		t.Error(err)
		return
	}
	defer r.MultipartForm.RemoveAll()
	if r.FormValue("model") != model || r.FormValue("prompt") != prompt {
		t.Errorf("form fields %+v", r.MultipartForm.Value)
	}
	for _, expect := range files {
		headers := r.MultipartForm.File[expect.field]
		if len(headers) != 1 || headers[0].Filename != expect.name || headers[0].Header.Get("Content-Type") != expect.kind {
			t.Errorf("file metadata for %s: %+v", expect.field, headers)
			continue
		}
		f, err := headers[0].Open()
		if err != nil {
			t.Error(err)
			continue
		}
		data, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil || string(data) != expect.body {
			t.Errorf("file bytes for %s: %q %v", expect.field, data, err)
		}
	}
}

func TestP1ProtectedVeoVideoContent(t *testing.T) {
	const apiKey = "synthetic-veo-key"
	const bill = `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":7}]}]}`
	video := bytes.Repeat([]byte("offline-video"), (21<<20)/13)
	s, st := openM1TestServer(t)
	user, key := p0aUser(t, s)
	var secondOriginHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { secondOriginHits.Add(1); w.WriteHeader(403) }))
	defer other.Close()
	var stored []byte
	var storedMu sync.Mutex
	s3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		storedMu.Lock()
		defer storedMu.Unlock()
		if r.Method == "PUT" {
			stored, _ = io.ReadAll(r.Body)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(stored)
	}))
	defer s3.Close()
	_, err := st.SaveMediaS3Settings(t.Context(), domain.Actor{UserID: "fixture"}, domain.S3Config{Enabled: true, Endpoint: s3.URL, Bucket: "media", AccessKeyID: "ak-offline", SecretAccessKey: "sk-offline", ForcePathStyle: true, Region: "test"}, false)
	if err != nil {
		t.Fatal(err)
	}
	var up *httptest.Server
	up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != apiKey {
			t.Error("missing native Google auth")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v1beta/models/veo:predictLongRunning":
			var in struct{ Instances []map[string]string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			name := in.Instances[0]["prompt"]
			_, _ = fmt.Fprintf(w, `{"name":"models/veo/operations/%s"}`, name)
		case "/v1beta/models/veo/operations/good", "/v1beta/models/veo/operations/cross", "/v1beta/models/veo/operations/redirect":
			target := up.URL + "/v1beta/files/fixture:download"
			if strings.HasSuffix(r.URL.Path, "cross") {
				target = other.URL + "/steal"
			}
			if strings.HasSuffix(r.URL.Path, "redirect") {
				target = up.URL + "/redirect"
			}
			_, _ = fmt.Fprintf(w, `{"done":true,"response":{"generateVideoResponse":{"generatedSamples":[{"video":{"uri":%q}}]}}}`, target)
		case "/redirect":
			http.Redirect(w, r, other.URL+"/steal", 307)
		case "/v1beta/files/fixture:download":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(video)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	p1Route(t, st, "veo-public", domain.ModalityVideo, "gemini-video", up.URL, apiKey, "veo", bill)
	for _, name := range []string{"good", "cross", "redirect"} {
		w := arkCall(t, s, key, "POST", "/v1/videos", fmt.Sprintf(`{"model":"veo-public","prompt":%q}`, name), nil, 202)
		id := arkJSON(t, w)["id"].(string)
		arkRunPoller(t, s)
		if err := st.UpdateTaskPollProgress(t.Context(), id, time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		arkRunPoller(t, s)
		path := "/v1/videos/" + id
		status := arkJSON(t, arkCall(t, s, key, "GET", path, "", nil, 200))["status"]
		if name == "good" {
			if status != "completed" {
				t.Fatalf("video status %v", status)
			}
			head := arkCall(t, s, key, "HEAD", path+"/content", "", nil, 200)
			if head.Body.Len() != 0 || head.Header().Get("Content-Length") != fmt.Sprint(len(video)) {
				t.Fatal("invalid video HEAD")
			}
			got := arkCall(t, s, key, "GET", path+"/content", "", nil, 200)
			if !bytes.Equal(got.Body.Bytes(), video) {
				t.Fatal("video changed during custody")
			}
			arkCheckCharge(t, st, user.ID, w.Header().Get("X-RelayMux-Request-Id"), 7)
		} else {
			if status != "failed" {
				t.Fatalf("cross-origin video status %v", status)
			}
			arkCheckCharge(t, st, user.ID, w.Header().Get("X-RelayMux-Request-Id"), 0)
		}
	}
	if secondOriginHits.Load() != 0 {
		t.Fatal("cross-origin protected fetch reached second origin")
	}
}

func p1Route(t *testing.T, st *store.Store, model string, modality domain.Modality, plugin, base, key, upstream, retail string) {
	t.Helper()
	ctx := t.Context()
	if _, err := st.UpsertModel(ctx, domain.Model{ID: model, Modality: modality, Enabled: true, BillingMode: domain.BillingItems, RetailSpecJSON: retail}); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(ctx, domain.Provider{Name: model, BaseURL: base, APIKey: key, ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ProviderID: p.ID, ModelID: model, PluginID: plugin, UpstreamModel: upstream, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func TestP1BusinessFailureVoiceApprovalAndFalCancel(t *testing.T) {
	const retail = `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":7}]}]}`
	s, st := openM1TestServer(t)
	user, key := p0aUser(t, s)
	var clone, sound, cancel atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/image_generation":
			_, _ = io.WriteString(w, `{"base_resp":{"status_code":1008,"status_msg":"internal account information"},"data":{"image_urls":["https://private.invalid/asset"]}}`)
		case "/v1/voices/add":
			clone.Add(1)
			if r.Header.Get("xi-api-key") != "synthetic-p1" {
				t.Error("expected ElevenLabs API key")
			}
			if err := r.ParseMultipartForm(1 << 16); err != nil {
				t.Error(err)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("name") != "offline sample" || len(r.MultipartForm.File["files"]) != 1 {
				t.Error("voice upload differed")
			}
			_, _ = io.WriteString(w, `{"voice_id":"mock-voice-id"}`)
		case "/v1/sound-generation":
			sound.Add(1)
			// This suite checks local approval and forwarding. The media path is tested
			// separately with a fully wired custody server.
			w.WriteHeader(502)
		case "/fal-ai/video/image-to-video":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["image_url"] != "https://203.0.113.21/reference.png" {
				t.Error("fal input reference was lost")
			}
			if r.Header.Get("Authorization") != "Key synthetic-p1" {
				t.Error("wrong fal key header")
			}
			_, _ = io.WriteString(w, `{"request_id":"mock-fal-job"}`)
		case "/fal-ai/video/requests/mock-fal-job/cancel":
			cancel.Add(1)
			if r.Method != "PUT" {
				t.Error("incorrect fal cancellation method")
			}
			w.WriteHeader(202)
			_, _ = io.WriteString(w, `{"status":"CANCELLATION_REQUESTED"}`)
		default:
			t.Errorf("unexpected upstream request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	p1Route(t, st, "minimax-public", domain.ModalityImage, "minimax-image", up.URL, "synthetic-p1", "image-01", retail)
	p1Route(t, st, "voices-off", domain.ModalityAudio, "elevenlabs-audio", up.URL, "synthetic-p1", "eleven_multilingual_v2", retail)
	p1Route(t, st, "fal-public", domain.ModalityVideo, "fal-video", up.URL, "synthetic-p1", "fal-ai/video/image-to-video", retail)
	_, err := st.UpsertModel(t.Context(), domain.Model{ID: "voices-on", Modality: domain.ModalityAudio, Enabled: true, BillingMode: domain.BillingPerCall, FixedMicro: 7})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(t.Context(), domain.Provider{Name: "voice-fixture", BaseURL: up.URL, APIKey: "synthetic-p1", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateRoute(t.Context(), domain.ModelRoute{ModelID: "voices-on", ProviderID: p.ID, PluginID: "elevenlabs-audio", Enabled: true,
		UpstreamModel: "eleven_multilingual_v2", PluginConfigJSON: `{"allow_voice_cloning":true}`})
	if err != nil {
		t.Fatal(err)
	}
	failed := arkCall(t, s, key, "POST", "/v1/images/generations", `{"model":"minimax-public","prompt":"a cloud"}`, nil, 502)
	if strings.Contains(failed.Body.String(), "internal account information") {
		t.Fatal("upstream business error leaked")
	}
	arkCheckCharge(t, st, user.ID, failed.Header().Get("X-RelayMux-Request-Id"), 0)
	for _, model := range []string{"voices-off", "voices-on"} {
		payload := fmt.Sprintf(`{"model":%q,"task_type":"voice_cloning","name":"offline sample","file_base64":"UklGRgQAAABXQVZF"}`, model)
		pushed := arkCall(t, s, key, "POST", "/v1/audio/generations", payload, nil, 202)
		arkRunPoller(t, s)
		task := arkJSON(t, arkCall(t, s, key, "GET", "/v1/tasks/"+arkJSON(t, pushed)["id"].(string), "", nil, 200))
		if model == "voices-off" {
			if task["error_code"] != "voice_cloning_not_allowed" || clone.Load() != 0 {
				t.Fatal("voice cloning reached upstream without approval", task)
			}
			arkCheckCharge(t, st, user.ID, pushed.Header().Get("X-RelayMux-Request-Id"), 0)
		} else {
			if task["status"] != "completed" || clone.Load() != 1 {
				t.Fatal("approved voice cloning was not forwarded", task)
			}
			arkCheckCharge(t, st, user.ID, pushed.Header().Get("X-RelayMux-Request-Id"), 7)
		}
	}
	// This request still requires authorization through the route and runs as a Track B task.
	arkCall(t, s, key, "POST", "/v1/audio/generations", `{"model":"voices-off","prompt":"gentle rain"}`, nil, 202)
	arkRunPoller(t, s)
	// No media backend is configured for this negative-path suite.
	if sound.Load() != 0 {
		t.Fatal("sound request ran without media custody configuration")
	}
	video := arkCall(t, s, key, "POST", "/v1/videos", `{"model":"fal-public","prompt":"A cloud","input_reference":"https://203.0.113.21/reference.png"}`, nil, 202)
	path := "/v1/videos/" + arkJSON(t, video)["id"].(string)
	arkRunPoller(t, s)
	if got := arkJSON(t, arkCall(t, s, key, "DELETE", path, "", nil, 200)); got["deleted"] != true || cancel.Load() != 1 {
		t.Fatal("fal queue cancellation was not confirmed", got)
	}
	arkCheckCharge(t, st, user.ID, video.Header().Get("X-RelayMux-Request-Id"), 0)
}

func TestP1DashScopeMultipartASR(t *testing.T) {
	const audio = "RIFF\x00\x00\x00\x00WAVEtest"
	const bill = `{"v":1,"items":[{"meter":"audio_ms","basis":1,"tiers":[{"price_micro":2}]}]}`
	s, st := openM1TestServer(t)
	user, key := p0aUser(t, s)
	var up *httptest.Server
	up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/uploads":
			if r.URL.Query().Get("model") != "paraformer-v2" || r.Header.Get("Authorization") != "Bearer synthetic-ds" {
				t.Error("incorrect upload policy request")
			}
			_, _ = fmt.Fprintf(w, `{"data":{"policy":"offline-policy","signature":"offline-signature","upload_dir":"dashscope/name","upload_host":%q,"oss_access_key_id":"offline-access-key","x_oss_object_acl":"private","x_oss_forbid_overwrite":"true"}}`, up.URL+"/oss")
		case "/oss":
			if r.Header.Get("Authorization") != "" {
				t.Error("provider credential was forwarded to OSS")
			}
			if err := r.ParseMultipartForm(64 << 10); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("key") != "dashscope/name/test.wav" || r.FormValue("policy") != "offline-policy" || r.FormValue("x-oss-object-acl") != "private" {
				t.Errorf("OSS form fields changed: %+v", r.MultipartForm.Value)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			defer file.Close()
			raw, _ := io.ReadAll(file)
			if header.Filename != "test.wav" || header.Header.Get("Content-Type") != "audio/wav" || string(raw) != audio {
				t.Error("OSS upload file changed")
			}
		case "/api/v1/services/audio/asr/transcription":
			var body struct {
				Input struct {
					URLs []string `json:"file_urls"`
				} `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Input.URLs) != 1 || body.Input.URLs[0] != "oss://dashscope/name/test.wav" ||
				r.Header.Get("X-DashScope-Async") != "enable" || r.Header.Get("X-DashScope-OssResourceResolve") != "enable" {
				t.Errorf("unexpected Paraformer request %+v %v", body, err)
			}
			_, _ = io.WriteString(w, `{"output":{"task_id":"asr-fixture"}}`)
		case "/api/v1/tasks/asr-fixture":
			_, _ = fmt.Fprintf(w, `{"output":{"task_status":"SUCCEEDED","results":[{"transcription_url":%q}]},"usage":{"duration":2.5}}`, up.URL+"/transcript")
		case "/transcript":
			if r.Header.Get("Authorization") != "" {
				t.Error("provider credential sent to transcript CDN")
			}
			_, _ = io.WriteString(w, `{"transcripts":[{"text":"offline transcript"}]}`)
		default:
			t.Error(r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer up.Close()
	model := "dashscope-asr"
	_, err := st.UpsertModel(t.Context(), domain.Model{ID: model, Modality: domain.ModalityAudio, Enabled: true, BillingMode: domain.BillingItems, RetailSpecJSON: bill})
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(t.Context(), domain.Provider{Name: model, BaseURL: up.URL, APIKey: "synthetic-ds", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`{"oss_upload_origin":%q}`, up.URL+"/oss")
	_, err = st.CreateRoute(t.Context(), domain.ModelRoute{ProviderID: p.ID, ModelID: model, PluginID: "dashscope-audio", UpstreamModel: "paraformer-v2", PluginConfigJSON: config, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	body, headers := p1Multipart(t, map[string]string{"model": model, "async": "true"}, p1Upload{"file", "test.wav", "audio/wav", audio})
	w := arkCall(t, s, key, "POST", "/v1/audio/transcriptions", body, headers, 202)
	id := arkJSON(t, w)["id"].(string)
	arkRunPoller(t, s)
	if err := st.UpdateTaskPollProgress(t.Context(), id, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	arkRunPoller(t, s)
	task := arkJSON(t, arkCall(t, s, key, "GET", "/v1/tasks/"+id, "", nil, 200))
	if task["status"] != "completed" || task["result"].(map[string]any)["text"] != "offline transcript" {
		t.Fatal(task)
	}
	arkCheckCharge(t, st, user.ID, w.Header().Get("X-RelayMux-Request-Id"), 5000)
}
