package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const arkFixtureKey = "ark-offline-fixture-key"

func newArkTestServer(t *testing.T, handle func(string, http.ResponseWriter, *http.Request)) (*Server, *store.Store, string, string, string) {
	t.Helper()
	s, st := openM1TestServer(t)
	ctx := t.Context()
	u, key := p0aUser(t, s)
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/cdn/") && r.Header.Get("Authorization") != "Bearer "+arkFixtureKey {
			t.Error("wrong upstream authorization")
			w.WriteHeader(401)
			return
		}
		handle(upstream.URL, w, r)
	}))
	t.Cleanup(upstream.Close)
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
			}
			objects[r.URL.Path] = object{raw, r.Header.Get("Content-Type")}
		case http.MethodGet:
			value, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", value.kind)
			_, _ = w.Write(value.body)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
		default:
			w.WriteHeader(405)
		}
	}))
	t.Cleanup(s3.Close)
	if _, err := st.SaveMediaS3Settings(ctx, domain.Actor{UserID: "fixture-admin"}, domain.S3Config{
		Enabled: true, Endpoint: s3.URL, Bucket: "custody", AccessKeyID: "fixture-store-key",
		SecretAccessKey: "fixture-store-secret", ForcePathStyle: true, Region: "test",
	}, false); err != nil {
		t.Fatal(err)
	}
	return s, st, key, u.ID, upstream.URL
}

func arkTestModel(t *testing.T, st *store.Store, base, model string, modality domain.Modality, plugin, retail string) {
	t.Helper()
	_, err := st.UpsertModel(t.Context(), domain.Model{
		ID: model, Modality: modality, Enabled: true, BillingMode: domain.BillingItems, RetailSpecJSON: retail, MinHoldMicro: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := st.CreateProvider(t.Context(), domain.Provider{
		Name: model, BaseURL: base, APIKey: arkFixtureKey, ProtocolType: domain.ProtocolOpenAIChat,
		OutboundProfile: domain.OutboundProfile{VersionPrefix: "/api/v3"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(t.Context(), domain.ModelRoute{
		ProviderID: prov.ID, ModelID: model, PluginID: plugin, UpstreamModel: "private-" + model, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func arkCall(t *testing.T, srv *Server, key, method, path, body string, headers map[string]string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s status %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	for _, secret := range []string{arkFixtureKey, "127.0.0.1", "fixture-store-secret", "/cdn/", "private-"} {
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Header().Get("Location"), secret) {
			t.Fatal("upstream identifier leaked")
		}
	}
	return w
}

func arkJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func arkRunPoller(t *testing.T, srv *Server) {
	t.Helper()
	if err := srv.multimodal.ProcessOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func arkCheckCharge(t *testing.T, st *store.Store, owner, requestID string, amount int64) {
	t.Helper()
	rows, err := st.ListUsageRecords(t.Context(), owner, 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.RequestID == requestID {
			if row.ChargeMicro != amount {
				t.Fatalf("request charge %d, want %d", row.ChargeMicro, amount)
			}
			return
		}
	}
	t.Fatal("usage record missing")
}

func TestArkSpeechAndImagesOffline(t *testing.T) {
	const speechBytes = "ID3\x00\x03\xfftest-speech"
	var outbound atomic.Int32
	s, st, key, owner, base := newArkTestServer(t, func(base string, w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/speech":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["model"] != "private-speech" || req["voice"] != "alloy" ||
				req["speed"] != 1.25 || req["instructions"] != "Read clearly" {
				t.Error("unexpected TTS wire body")
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, speechBytes)
		case "/api/v3/images/generations":
			outbound.Add(1)
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["model"] != "private-seedream" || req["size"] != "2K" {
				t.Error("unexpected Seedream payload")
			}
			if req["prompt"] == "edit" {
				if imgs, ok := req["image"].([]any); !ok || len(imgs) != 2 {
					t.Errorf("multi-reference image edit was lossy: %#v", req)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"created": 1700000000, "data": []map[string]string{
				{"url": base + "/cdn/one.png", "size": "2048x2048"},
				{"url": base + "/cdn/two.png", "size": "2048x2048"},
			}})
		case "/cdn/one.png", "/cdn/two.png":
			if r.Header.Get("Authorization") != "" {
				t.Error("public artifact fetch received a credential")
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, "image-bytes")
		default:
			w.WriteHeader(404)
		}
	})
	arkTestModel(t, st, base, "speech", domain.ModalityAudio, "openai-audio",
		`{"v":1,"items":[{"meter":"characters","basis":1,"tiers":[{"price_micro":7}]}]}`)
	arkTestModel(t, st, base+"/api/v3", "seedream", domain.ModalityImage, "volcengine-image",
		`{"v":1,"items":[{"meter":"images","basis":1,"tiers":[{"price_micro":5}]}]}`)
	const speech = `{"model":"speech","input":"hello","voice":"alloy","speed":1.25,"instructions":"Read clearly"}`
	w := arkCall(t, s, key, "POST", "/v1/audio/speech", speech, map[string]string{"Accept": "*/*"}, 200)
	if w.Body.String() != speechBytes || w.Header().Get("Content-Type") != "audio/mpeg" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("X-RelayMux-Request-Id") == "" {
		t.Fatal("SDK-style speech call did not return raw bytes with expected headers")
	}
	arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), 35)
	w = arkCall(t, s, key, "POST", "/v1/audio/speech", speech, map[string]string{"Accept": "*/*, application/json;q=0.5"}, 200)
	audio := arkJSON(t, w)["audio"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(audio, "/v1/media/") ||
		arkCall(t, s, key, "GET", audio, "", nil, 200).Body.String() != speechBytes {
		t.Fatal("speech metadata URL did not serve hosted audio")
	}
	w = arkCall(t, s, key, "POST", "/v1/audio/speech", strings.TrimSuffix(speech, "}")+`,"async":true}`, nil, 202)
	arkRunPoller(t, s)
	arkCall(t, s, key, "GET", "/v1/tasks/"+arkJSON(t, w)["id"].(string), "", nil, 200)
	w = arkCall(t, s, key, "POST", "/v1/images/generations", `{"model":"seedream","prompt":"generate","size":"2K","n":2}`, nil, 200)
	arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), 10)
	w = arkCall(t, s, key, "POST", "/v1/images/edits",
		`{"model":"seedream","prompt":"edit","size":"2K","image":["https://203.0.113.1/a.png","https://203.0.113.2/b.png"],"n":2}`, nil, 200)
	arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), 10)
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"model": "seedream", "prompt": "edit", "size": "2K", "n": "2"} {
		if err := form.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"image", "image[]"} {
		f, err := form.CreateFormFile(name, "fixture.png")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(f, "\x89PNG\r\n\x1a\n")
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	w = arkCall(t, s, key, "POST", "/v1/images/edits", buf.String(), map[string]string{"Content-Type": form.FormDataContentType()}, 200)
	for _, item := range arkJSON(t, w)["data"].([]any) {
		path := item.(map[string]any)["url"].(string)
		if !strings.HasPrefix(path, "/v1/media/") {
			t.Fatal("image URL is not hosted")
		}
		arkCall(t, s, key, "GET", path, "", nil, 200)
	}
	if outbound.Load() != 3 {
		t.Fatal("unexpected number of image calls")
	}
}

func TestArkSeedanceProjectionAndCancellation(t *testing.T) {
	var deletions atomic.Int32
	const video = "seedance-video-bytes"
	s, st, key, owner, base := newArkTestServer(t, func(base string, w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/contents/generations/tasks" && r.Method == "POST":
			var m struct {
				Model      string           `json:"model"`
				Content    []map[string]any `json:"content"`
				Duration   int              `json:"duration"`
				Resolution string           `json:"resolution"`
				Ratio      string           `json:"ratio"`
			}
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil || m.Model != "private-seedance" ||
				m.Duration != 5 || m.Resolution != "720p" || m.Ratio != "9:16" || len(m.Content) != 5 {
				t.Errorf("unexpected Seedance input: %+v %v", m, err)
				w.WriteHeader(400)
				return
			}
			roles := []string{"reference_video", "reference_audio", "first_frame", "last_frame"}
			for i, want := range roles {
				if m.Content[i+1]["role"] != want {
					t.Errorf("reference role %d: %+v", i, m.Content[i+1])
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": m.Content[0]["text"]})
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/will-complete"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "succeeded", "duration": 5, "resolution": "720p", "ratio": "9:16",
				"content": map[string]string{"video_url": base + "/cdn/video.mp4"},
				"usage":   map[string]int{"completion_tokens": 401},
			})
		case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/will-cancel"):
			deletions.Add(1)
			_, _ = io.WriteString(w, "{}")
		case r.Method == "DELETE" && strings.HasSuffix(r.URL.Path, "/already-running"):
			w.WriteHeader(409)
		case r.URL.Path == "/cdn/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, video)
		default:
			w.WriteHeader(404)
		}
	})
	arkTestModel(t, st, base, "seedance", domain.ModalityVideo, "volcengine-video",
		`{"v":1,"items":[{"meter":"output_tokens","basis":1,"tiers":[{"price_micro":3}]},{"meter":"output_video_ms","basis":1,"tiers":[{"price_micro":2}]}]}`)
	const create = `{"model":"seedance","prompt":"PROMPT","seconds":"5","size":"720x1280","first_frame_url":"https://203.0.113.1/f.png","last_frame_url":"https://203.0.113.1/l.png","content":[{"type":"video_url","role":"reference_video","video_url":{"url":"https://203.0.113.2/v.mp4"}},{"type":"audio_url","role":"reference_audio","audio_url":{"url":"https://203.0.113.3/a.wav"}}]}`
	w := arkCall(t, s, key, "POST", "/v1/videos", strings.Replace(create, "PROMPT", "will-complete", 1), nil, 202)
	item := arkJSON(t, w)
	if item["object"] != "video" || item["status"] != "queued" {
		t.Fatal("invalid video creation projection", item)
	}
	id := item["id"].(string)
	path := "/v1/videos/" + id
	arkRunPoller(t, s)
	if got := arkJSON(t, arkCall(t, s, key, "GET", path, "", nil, 200)); got["status"] != "in_progress" {
		t.Fatal("invalid video status projection", got)
	}
	arkCall(t, s, key, "GET", path+"/content", "", nil, 409)
	if err := st.UpdateTaskPollProgress(t.Context(), id, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	arkRunPoller(t, s)
	if got := arkJSON(t, arkCall(t, s, key, "GET", path, "", nil, 200)); got["status"] != "completed" || got["seconds"] != "5" {
		t.Fatal("invalid completed video projection", got)
	}
	binary := arkCall(t, s, key, "GET", path+"/content", "", nil, 200)
	if binary.Body.String() != video || binary.Header().Get("Content-Type") != "video/mp4" {
		t.Fatal("incorrect video content response")
	}
	head := arkCall(t, s, key, "HEAD", path+"/content", "", nil, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != binary.Header().Get("Content-Length") {
		t.Fatal("incorrect video HEAD response")
	}
	arkCheckCharge(t, st, owner, w.Header().Get("X-RelayMux-Request-Id"), 11203)

	other, err := s.AuthService().CreateUser(t.Context(), "other-video@example.test", "OfflineFixture123!", domain.RoleUser, 1000)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, err := s.AuthService().CreateAPIKey(t.Context(), other.ID, "other", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	arkCall(t, s, otherKey, "GET", path+"/content", "", nil, 404)
	cancelled := arkCall(t, s, key, "POST", "/v1/videos", strings.Replace(create, "PROMPT", "will-cancel", 1), nil, 202)
	cancelPath := "/v1/videos/" + arkJSON(t, cancelled)["id"].(string)
	arkRunPoller(t, s)
	if got := arkJSON(t, arkCall(t, s, key, "DELETE", cancelPath, "", nil, 200)); got["deleted"] != true || deletions.Load() != 1 {
		t.Fatal("upstream cancellation was not confirmed")
	}
	arkCheckCharge(t, st, owner, cancelled.Header().Get("X-RelayMux-Request-Id"), 0)
	if u, err := st.GetUserByID(t.Context(), owner); err != nil || u.HeldMicro != 0 {
		t.Fatal("cancelled task hold was not refunded", err)
	}
	running := arkCall(t, s, key, "POST", "/v1/videos", strings.Replace(create, "PROMPT", "already-running", 1), nil, 202)
	arkRunPoller(t, s)
	arkCall(t, s, key, "DELETE", "/v1/videos/"+arkJSON(t, running)["id"].(string), "", nil, 409)
	if u, err := st.GetUserByID(t.Context(), owner); err != nil || u.HeldMicro == 0 {
		t.Fatal("a rejected cancellation released the hold", err)
	}
}

func TestArkAudioLongSubmitAndArtifacts(t *testing.T) {
	cases := []struct{ name, content, dubbing string }{
		{"text_to_audio", `[{"type":"text","text":"text_to_audio"}]`, `{}`},
		{"video_dubbing", `[{"type":"text","text":"video_dubbing"},{"type":"video_url","role":"reference_video","video_url":{"url":"https://203.0.113.12/film.mp4"}},{"type":"audio_url","role":"reference_audio","audio_url":{"url":"https://203.0.113.12/voice.wav"}}]`, `{}`},
		{"stem_separation", `[{"type":"text","text":"stem_separation"},{"type":"audio_url","role":"separate_audio","audio_url":{"url":"https://203.0.113.12/mix.wav"}}]`, `{}`},
		{"video_translation", `[{"type":"text","text":"video_translation"},{"type":"video_url","role":"dubbing_video","video_url":{"url":"https://203.0.113.12/film.mp4"}}]`, `{"target_language":"fr","glossaries":[{"source":"blue","target":"bleu"}]}`},
	}
	expected := make(map[string]map[string]any)
	requests := make([]string, 0, len(cases))
	for _, tc := range cases {
		body := `{"model":"seed-audio","async":false,"content":` + tc.content + `,"output_format":"wav","audio_config":{"sample_rate":44100,"speech_rate":-2},"dubbing_config":` + tc.dubbing + `,"include":["video_url"],"watermark":true}`
		requests = append(requests, body)
		var req map[string]any
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatal(err)
		}
		req["model"] = "private-seed-audio"
		delete(req, "async")
		expected[tc.name] = req
	}
	var submissions atomic.Int32
	s, st, key, owner, base := newArkTestServer(t, func(base string, w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			if r.Header.Get("Authorization") != "" {
				t.Error("audio artifact fetch received upstream key")
			}
			kind := "audio/wav"
			if strings.HasSuffix(r.URL.Path, ".mp4") {
				kind = "video/mp4"
			}
			w.Header().Set("Content-Type", kind)
			_, _ = io.WriteString(w, "artifact")
			return
		}
		if r.Method != "POST" || r.URL.Path != "/api/v3/contents/generations" {
			w.WriteHeader(404)
			return
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		content, _ := req["content"].([]any)
		if len(content) == 0 {
			t.Error("content was lost")
			w.WriteHeader(400)
			return
		}
		prompt := content[0].(map[string]any)["text"].(string)
		if !reflect.DeepEqual(req, expected[prompt]) {
			t.Errorf("native fields altered for %s: %+v", prompt, req)
		}
		submissions.Add(1)
		usage := map[string]int{"duration_ms": 2189, "final_duration_ms": 1723}
		if prompt == "text_to_audio" {
			// Real host I/O outlasts the unchanged five-second Goja budget.
			select {
			case <-time.After(5250 * time.Millisecond):
			case <-r.Context().Done():
				t.Error("slow upstream cancelled early", r.Context().Err())
				return
			}
		}
		if prompt == "video_translation" {
			delete(usage, "final_duration_ms")
		}
		artifacts := map[string]any{
			"audios": []map[string]any{{"url": base + "/cdn/lead.wav", "type": "speaker", "description": "lead"}, {"url": base + "/cdn/bgm.wav", "type": "bgm"}},
			"videos": []map[string]any{{"url": base + "/cdn/first.mp4", "duration_ms": 1723}, {"url": base + "/cdn/second.mp4", "duration_ms": 1723}},
		}
		if prompt == "video_translation" {
			delete(artifacts, "videos")
			artifacts["video_url"] = base + "/cdn/translated.mp4"
			artifacts["subtitles_source"] = []map[string]string{{"format": "srt", "url": base + "/cdn/captions.srt"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "upstream-opaque", "model": "private-seed-audio", "output_format": "wav", "usage": usage,
			"audio_config": req["audio_config"], "dubbing_config": req["dubbing_config"],
			"content": artifacts,
		})
	})
	arkTestModel(t, st, base, "seed-audio", domain.ModalityAudio, "volcengine-audio",
		`{"v":1,"items":[{"meter":"audio_ms","basis":1,"tiers":[{"price_micro":3}]}]}`)
	for _, bad := range []string{"file:///tmp/secret", "http://169.254.169.254/meta", "https://user:key@203.0.113.13/film.mp4", "http://[::ffff:127.0.0.1]/local"} {
		arkCall(t, s, key, "POST", "/v1/audio/generations",
			`{"model":"seed-audio","content":[{"type":"video_url","video_url":{"url":"`+bad+`"}}]}`, nil, 400)
	}
	// Plugin validate(ctx) rejects missing content (even with prompt fallback) and unsupported output_format with HTTP 400 before admission.
	for _, tc := range []struct {
		body    string
		wantSub string
	}{
		{`{"model":"seed-audio","prompt":"rain","output_format":"mp3"}`, "content"},
		{`{"model":"seed-audio","content":[{"type":"text","text":"rain"}],"output_format":"flac"}`, "mp3"},
	} {
		badResp := arkJSON(t, arkCall(t, s, key, "POST", "/v1/audio/generations", tc.body, nil, 400))
		errObj := badResp["error"].(map[string]any)
		msg, _ := errObj["message"].(string)
		if errObj["code"] != "invalid_audio_request" || !strings.Contains(msg, tc.wantSub) {
			t.Fatalf("expected invalid_audio_request containing %q, got %+v", tc.wantSub, badResp)
		}
	}
	// Missing/empty content with no prompt also returns HTTP 400 before task admission.
	for _, invalidBody := range []string{
		`{"model":"seed-audio","output_format":"mp3"}`,
		`{"model":"seed-audio","content":[],"output_format":"mp3"}`,
	} {
		arkCall(t, s, key, "POST", "/v1/audio/generations", invalidBody, nil, 400)
	}
	if existing, err := st.ListAsyncTasks(t.Context(), owner, "", 10); err != nil || len(existing) != 0 {
		t.Fatalf("pre-validation leaked async_tasks: count=%d err=%v", len(existing), err)
	}
	if u, err := st.GetUserByID(t.Context(), owner); err != nil || u.HeldMicro != 0 {
		t.Fatalf("pre-validation leaked hold: user=%+v err=%v", u, err)
	}
	arkCall(t, s, key, "POST", "/v1/audio/speech", `{"model":"seed-audio","input":"should not route","voice":"alloy"}`, nil, 503)
	var tasks []string
	for _, body := range requests {
		w := arkCall(t, s, key, "POST", "/v1/audio/generations", body, nil, 202)
		tasks = append(tasks, arkJSON(t, w)["id"].(string))
	}
	start := time.Now()
	arkRunPoller(t, s)
	if time.Since(start) > time.Second {
		t.Fatal("long submission blocked the poll loop")
	}
	deadline := time.Now().Add(15 * time.Second)
	for i, id := range tasks {
		var task domain.AsyncTask
		for time.Now().Before(deadline) {
			var err error
			task, err = st.GetAsyncTask(t.Context(), id, false)
			if err != nil {
				t.Fatal(err)
			}
			if task.Status.IsTerminal() {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if task.Status != domain.TaskCompleted {
			t.Fatalf("%s failed: %s %s", cases[i].name, task.Status, task.ErrorCode)
		}
		w := arkCall(t, s, key, "GET", "/v1/tasks/"+id, "", nil, 200)
		result := arkJSON(t, w)["result"].(map[string]any)
		c := result["content"].(map[string]any)
		groups := []string{"audios", "videos"}
		if cases[i].name == "video_translation" {
			groups = []string{"audios"}
			path, ok := c["video_url"].(string)
			if !ok || !strings.HasPrefix(path, "/v1/media/") {
				t.Fatal("native singular video URL not staged")
			}
			arkCall(t, s, key, "GET", path, "", nil, 200)
			subtitles := c["subtitles_source"].([]any)[0].(map[string]any)
			if subtitles["format"] != "srt" {
				t.Fatal("subtitle format lost")
			}
			arkCall(t, s, key, "GET", subtitles["url"].(string), "", nil, 200)
		}
		for _, kind := range groups {
			items := c[kind].([]any)
			if len(items) != 2 {
				t.Fatal("pending media array collapsed", kind)
			}
			for _, row := range items {
				path := row.(map[string]any)["url"].(string)
				if !strings.HasPrefix(path, "/v1/media/") {
					t.Fatal("artifact was not stored")
				}
				arkCall(t, s, key, "GET", path, "", nil, 200)
			}
		}
		if c["audios"].([]any)[0].(map[string]any)["description"] != "lead" ||
			(cases[i].name != "video_translation" && c["videos"].([]any)[1].(map[string]any)["duration_ms"] != float64(1723)) {
			t.Fatal("media metadata lost")
		}
		charge := int64(3 * 1723)
		if cases[i].name == "video_translation" {
			charge = 3 * 2189
		}
		arkCheckCharge(t, st, owner, task.RequestID, charge)
	}
	if submissions.Load() != 4 {
		t.Fatal("invalid URL was forwarded or a valid task was duplicated")
	}
	if user, err := st.GetUserByID(t.Context(), owner); err != nil || user.HeldMicro != 0 {
		t.Fatal("audio holds were not settled", err)
	}
}

func TestArkTextResponsesAndEmbeddingsWithOutboundProfile(t *testing.T) {
	s, st, key, _, base := newArkTestServer(t, func(_ string, w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/chat/completions":
			if request["model"] != "private-chat" {
				t.Error("wrong Chat model")
			}
			_, _ = io.WriteString(w, `{"model":"private-chat","choices":[{"message":{"role":"assistant","content":"hello"}}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
		case "/api/v3/responses":
			if request["model"] != "private-responses" {
				t.Error("wrong Responses model")
			}
			_, _ = io.WriteString(w, `{"model":"private-responses","output":[],"usage":{"input_tokens":11,"output_tokens":3}}`)
		case "/api/v3/embeddings":
			if request["model"] != "private-embed" {
				t.Error("wrong Embeddings model")
			}
			_, _ = io.WriteString(w, `{"model":"private-embed","data":[{"index":0,"embedding":[0.25]}],"usage":{"prompt_tokens":11,"total_tokens":11}}`)
		default:
			w.WriteHeader(404)
		}
	})
	for _, tc := range []struct {
		model, path, body string
		proto             domain.ProtocolType
		modality          domain.Modality
	}{
		{"chat", "/v1/chat/completions", `{"model":"chat","messages":[{"role":"user","content":"hello"}]}`, domain.ProtocolOpenAIChat, domain.ModalityLLM},
		{"responses", "/v1/responses", `{"model":"responses","input":"hello"}`, domain.ProtocolOpenAIResponses, domain.ModalityLLM},
		{"embed", "/v1/embeddings", `{"model":"embed","input":"hello"}`, domain.ProtocolOpenAIChat, domain.ModalityEmbedding},
	} {
		if _, err := st.UpsertModel(t.Context(), domain.Model{ID: tc.model, Modality: tc.modality, Enabled: true, InputMicroPer1M: 1000000}); err != nil {
			t.Fatal(err)
		}
		p := p0aProvider(t, st, domain.Provider{Name: tc.model, BaseURL: base, ProtocolType: tc.proto, APIKey: arkFixtureKey,
			OutboundProfile: domain.OutboundProfile{VersionPrefix: "/api/v3"}}, tc.model, "private-"+tc.model, 0)
		if p.OutboundProfile.VersionPrefix != "/api/v3" {
			t.Fatal("missing Ark provider profile")
		}
		w := arkCall(t, s, key, "POST", tc.path, tc.body, nil, 200)
		if arkJSON(t, w)["model"] != tc.model {
			t.Fatal("Ark public model name mismatch")
		}
	}
}
