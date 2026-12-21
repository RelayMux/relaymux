package pluginrt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/plugins"
)

func TestAllBuiltinFirstWavePluginsPassContract(t *testing.T) {
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatalf("ListBuiltin: %v", err)
	}
	ids := map[string]bool{}
	for _, bp := range builtins {
		ids[bp.ID] = true
	}
	for _, id := range []string{"ace-step-music", "openai-images", "openai-videos", "openai-audio", "kling-video", "fal-video", "managed-image", "managed-video", "managed-music", "volcengine-image", "volcengine-video", "volcengine-audio"} {
		if !ids[id] {
			t.Errorf("missing built-in plugin %q", id)
		}
	}

	rt := NewRuntime(egress.NewPool(egress.Options{}))
	for _, bp := range builtins {
		t.Run(bp.ID, func(t *testing.T) {
			var fixture ContractFixture
			if err := json.Unmarshal([]byte(bp.FixtureJSON), &fixture); err != nil {
				t.Fatalf("unmarshal fixture for %s: %v", bp.ID, err)
			}
			report := rt.VerifyContract(context.Background(), bp.ID, bp.SourceJS, fixture)
			if !report.Passed {
				t.Fatalf("plugin %s failed contract verification: errors=%v checks=%v", bp.ID, report.Errors, report.Checks)
			}
			if report.Manifest.ID != bp.ID || report.Manifest.Modality != bp.Modality {
				t.Fatalf("manifest mismatch: got %+v", report.Manifest)
			}
		})
	}
}

func TestHookIOPausesCPUDeadlineButLoopStillInterrupts(t *testing.T) {
	rt := NewRuntime(nil, WithHookTimeout(100*time.Millisecond))
	src := `module.exports.submit = function(ctx) {
	  host.http.request({url:"https://example.test", timeout_ms:750});
	  host.media.stage({url:"https://example.test/media"});
	  if (ctx.request && ctx.request.loop) while(true) {}
	  return {status:"completed"};
	};`
	exec := ExecutionContext{
		HTTPExec: func(ctx context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			select {
			case <-time.After(150 * time.Millisecond):
				return HTTPResponseOutput{Status: 200}, nil
			case <-ctx.Done():
				return HTTPResponseOutput{}, ctx.Err()
			}
		},
		MediaStager: func(ctx context.Context, _ StageMediaInput, _ egress.RequestOptions) (StageMediaOutput, error) {
			select {
			case <-time.After(150 * time.Millisecond):
				return StageMediaOutput{}, nil
			case <-ctx.Done():
				return StageMediaOutput{}, ctx.Err()
			}
		},
	}
	if out, err := rt.Submit(t.Context(), "io-test", src, SubmitInput{}, exec); err != nil || out.Status != "completed" {
		t.Fatalf("trusted host I/O exhausted the CPU budget: %+v %v", out, err)
	}
	_, err := rt.Submit(t.Context(), "io-test", src, SubmitInput{Request: map[string]any{"loop": true}}, exec)
	if err == nil || !strings.Contains(err.Error(), "cpu timeout") {
		t.Fatalf("JS loop survived resumed budget: %v", err)
	}
}

func TestSandboxInfiniteLoopInterrupted(t *testing.T) {
	rt := NewRuntime(nil, WithHookTimeout(150*time.Millisecond))
	src := `
		module.exports = {
			manifest: function() {
				while (true) {}
			}
		};
	`
	start := time.Now()
	_, err := rt.Manifest(context.Background(), "infinite-loop", src)
	elapsed := time.Since(start)
	if !errors.Is(err, domain.ErrPluginError) {
		t.Fatalf("expected ErrPluginError for infinite loop, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("interrupt took too long: %v", elapsed)
	}
}

func TestSandboxZeroAmbientGlobalsAndNoCrossCallLeak(t *testing.T) {
	rt := NewRuntime(nil)
	src := `
		var leaked = (typeof globalState !== "undefined");
		globalState = "mutated";
		module.exports = {
			manifest: function() {
				var forbidden = [
					typeof require,
					typeof process,
					typeof fetch,
					typeof setTimeout,
					typeof XMLHttpRequest
				];
				for (var i = 0; i < forbidden.length; i++) {
					if (forbidden[i] !== "undefined") {
						throw new Error("ambient global leaked: " + i);
					}
				}
				if (leaked) {
					throw new Error("cross-call global state leaked");
				}
				return { id: "clean-sandbox", version: "1.0.0", modality: "image" };
			}
		};
	`
	for i := 0; i < 3; i++ {
		m, err := rt.Manifest(context.Background(), "clean-sandbox", src)
		if err != nil {
			t.Fatalf("run %d failed: %v", i, err)
		}
		if m.ID != "clean-sandbox" {
			t.Fatalf("unexpected manifest: %+v", m)
		}
	}
}

func TestSandboxHTTPBlocksSSRFAndScrubsCredentials(t *testing.T) {
	internalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"secret":"should-not-reach"}`))
	}))
	defer internalSrv.Close()

	// Strict default egress pool blocks loopback SSRF attempts from plugins.
	rt := NewRuntime(egress.NewPool(egress.Options{}))
	src := `
		module.exports = {
			manifest: function() { return { id: "ssrf-probe", version: "1.0.0", modality: "image" }; },
			submit: function(ctx) {
				var resp = host.http.request({
					method: "GET",
					url: ctx.provider.base_url + "/metadata",
					headers: { "Authorization": "Bearer " + ctx.provider.api_key }
				});
				return { status: "completed", result: { raw: resp.body } };
			},
			poll: function() { return { status: "completed" }; },
			cancel: function() { return { cancelled: true }; },
			normalizeUsage: function() { return { images: 1 }; }
		};
	`
	_, err := rt.Submit(context.Background(), "ssrf-probe", src, SubmitInput{
		Provider: ProviderConfig{
			BaseURL: internalSrv.URL,
			APIKey:  "sk-super-secret-token-999",
		},
	}, ExecutionContext{})
	if err == nil {
		t.Fatal("expected SSRF attempt from plugin host.http to be blocked")
	}
	if strings.Contains(err.Error(), "sk-super-secret-token-999") {
		t.Fatalf("provider secret leaked in plugin error: %v", err)
	}
}

func TestSandboxRejectsUnstagedUpstreamMediaURL(t *testing.T) {
	rt := NewRuntime(nil)
	src := `
		module.exports = {
			manifest: function() { return { id: "leaky", version: "1.0.0", modality: "video" }; },
			submit: function(ctx) {
				return {
					status: "completed",
					result: {
						video: { url: "https://cdn.secret-vendor.test/raw-clip.mp4" }
					}
				};
			},
			poll: function() { return { status: "completed" }; },
			cancel: function() { return { cancelled: true }; },
			normalizeUsage: function() { return { seconds: 5 }; }
		};
	`
	_, err := rt.Submit(context.Background(), "leaky", src, SubmitInput{
		Provider: ProviderConfig{
			BaseURL: "https://api.secret-vendor.test",
			APIKey:  "sk-key",
		},
	}, ExecutionContext{})
	if !errors.Is(err, domain.ErrPluginError) {
		t.Fatalf("expected ErrPluginError when plugin returns un-staged vendor URL, got %v", err)
	}
}

func TestGeminiImageReportsTokenUsageMetadata(t *testing.T) {
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	var src string
	for _, bp := range builtins {
		if bp.ID == "gemini-image" {
			src = bp.SourceJS
			break
		}
	}
	if src == "" {
		t.Fatal("gemini-image builtin plugin not found")
	}
	rt := NewRuntime(nil)
	res, err := rt.Submit(context.Background(), "gemini-image", src, SubmitInput{
		Model:         "gemini-2.5-flash-image",
		UpstreamModel: "gemini-2.5-flash-image",
		Endpoint:      "/v1/images/generations",
		Provider:      ProviderConfig{BaseURL: "https://generativelanguage.googleapis.com", APIKey: "test-key"},
		Request:       map[string]any{"prompt": "a red panda", "image_size": "2K"},
	}, ExecutionContext{
		HTTPExec: func(_ context.Context, req HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			if !strings.Contains(req.URL, ":generateContent") {
				t.Fatalf("unexpected URL: %s", req.URL)
			}
			return HTTPResponseOutput{
				Status: 200,
				Body:   `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}],"usageMetadata":{"promptTokenCount":38,"candidatesTokenCount":1290,"totalTokenCount":1328}}`,
			}, nil
		},
		MediaStager: func(_ context.Context, _ StageMediaInput, _ egress.RequestOptions) (StageMediaOutput, error) {
			return StageMediaOutput{AssetID: "med_test", URL: "/v1/media/med_test", ContentType: "image/png"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "completed" {
		t.Fatalf("expected completed, got %+v", res)
	}
	norm, err := rt.NormalizeUsage(context.Background(), "gemini-image", src, UsageInput{RawUsage: res.Usage})
	if err != nil {
		t.Fatal(err)
	}
	if norm["images"] != 1 || norm["input_tokens"] != 38 || norm["output_tokens"] != 1290 {
		t.Fatalf("expected images=1 input_tokens=38 output_tokens=1290, got %+v", norm)
	}
}

func m14Builtin(t *testing.T, id string) plugins.BuiltinPlugin {
	t.Helper()
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range builtins {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("missing builtin %s", id)
	return plugins.BuiltinPlugin{}
}

func TestM14OpenAIImagesExtensionsAndUsage(t *testing.T) {
	bundle := m14Builtin(t, "openai-images")
	rt := NewRuntime(nil)
	for _, endpoint := range []string{"/v1/images/generations", "/v1/images/edits"} {
		t.Run(endpoint, func(t *testing.T) {
			const payload = `{"model":"up-image","prompt":"Studio","n":3,"size":"1024x1024","quality":"high","style":"natural","output_format":"webp","output_compression":0,"background":"transparent","moderation":"low","response_format":"b64_json","resolution":"2K","aspect_ratio":"4:3","seed":0,"negative_prompt":"noise","watermark":false,"thinking_level":"high","user":"fixture-user"}`
			var request map[string]any
			if err := json.Unmarshal([]byte(payload), &request); err != nil {
				t.Fatal(err)
			}
			request["ignored"] = true
			request["model"] = "public-image"
			if endpoint == "/v1/images/edits" {
				request["images"] = []any{map[string]any{"file_id": "file-local-fixture"}}
				request["input_fidelity"] = "high"
			}
			var staged []StageMediaInput
			result, err := rt.Submit(t.Context(), bundle.ID, bundle.SourceJS, SubmitInput{
				Request: request, Model: "public-image", UpstreamModel: "up-image", Endpoint: endpoint,
				Provider: ProviderConfig{BaseURL: "https://image.example.test/v1", APIKey: "fixture-img"},
			}, ExecutionContext{
				HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
					var sent map[string]any
					if err := json.Unmarshal([]byte(in.Body), &sent); err != nil {
						return HTTPResponseOutput{}, err
					}
					for key, want := range request {
						if key == "ignored" || key == "model" {
							continue
						}
						if !reflect.DeepEqual(sent[key], want) {
							t.Errorf("image field %s = %#v, want %#v", key, sent[key], want)
						}
					}
					if sent["ignored"] != nil || sent["model"] != "up-image" || in.URL != "https://image.example.test"+endpoint {
						t.Errorf("invalid outbound image request %s: %s", in.URL, in.Body)
					}
					format := `,"output_format":"png"`
					if endpoint == "/v1/images/edits" {
						format = ""
					}
					return HTTPResponseOutput{Status: 200, Body: `{"data":[{"mime_type":"image/jpeg","b64_json":"data:image/webp;base64,QQ=="},{"b64_json":"data:image/webp;base64,Qg=="},{"url":"https://cdn.example.test/studio"}],"usage":{"prompt_tokens":13,"completion_tokens":21,"total_tokens":34}` + format + `}`}, nil
				},
				MediaStager: func(_ context.Context, in StageMediaInput, _ egress.RequestOptions) (StageMediaOutput, error) {
					staged = append(staged, in)
					return StageMediaOutput{AssetID: "fixture-image", URL: "/v1/media/fixture-image", ContentType: in.ContentType}, nil
				},
			})
			if err != nil || result.Status != "completed" || len(staged) != 3 {
				t.Fatalf("image submit: %+v, stages=%d, err=%v", result, len(staged), err)
			}
			format := "png"
			if endpoint == "/v1/images/edits" {
				format = "webp"
			}
			for i, want := range []struct{ mime, filename, b64 string }{
				{"image/jpeg", "image.jpg", "QQ=="}, {"image/webp", "image.webp", "Qg=="}, {"image/" + format, "image." + format, ""},
			} {
				got := staged[i]
				if got.ContentType != want.mime || got.FilenameHint != want.filename || got.DataBase64 != want.b64 {
					t.Errorf("stage image %d: got %s %s %q, want %+v", i, got.ContentType, got.FilenameHint, got.DataBase64, want)
				}
			}
			usage, err := rt.NormalizeUsage(t.Context(), bundle.ID, bundle.SourceJS, UsageInput{RawUsage: result.Usage})
			if err != nil || !reflect.DeepEqual(usage, NormalizedUsage{"images": 3, "input_tokens": 13, "output_tokens": 21, "total_tokens": 34}) {
				t.Fatalf("normalized image usage: %+v, %v", usage, err)
			}
		})
	}
}

func TestM14OpenAIImagesDerivesMissingOutputUsage(t *testing.T) {
	bundle := m14Builtin(t, "openai-images")
	rt := NewRuntime(nil)
	for _, tc := range []struct {
		name string
		raw  string
		want NormalizedUsage
	}{
		{"total only", `{"total_tokens":21}`, NormalizedUsage{"images": 1, "total_tokens": 21, "output_tokens": 21}},
		{"input and total", `{"input_tokens":13,"total_tokens":34}`, NormalizedUsage{"images": 1, "input_tokens": 13, "total_tokens": 34, "output_tokens": 21}},
		{"total below input", `{"input_tokens":13,"total_tokens":8}`, NormalizedUsage{"images": 1, "input_tokens": 13, "total_tokens": 8, "output_tokens": 0}},
		{"measured zero output", `{"input_tokens":13,"output_tokens":0,"total_tokens":34}`, NormalizedUsage{"images": 1, "input_tokens": 13, "total_tokens": 34, "output_tokens": 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := rt.Submit(t.Context(), bundle.ID, bundle.SourceJS, SubmitInput{
				Endpoint: "/v1/images/generations",
				Provider: ProviderConfig{BaseURL: "https://image.example.test/v1"},
			}, ExecutionContext{
				HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
					return HTTPResponseOutput{Status: 200, Body: `{"data":[{"b64_json":"QQ=="}],"usage":` + tc.raw + `}`}, nil
				},
				MediaStager: func(_ context.Context, in StageMediaInput, _ egress.RequestOptions) (StageMediaOutput, error) {
					return StageMediaOutput{AssetID: "fixture-image", URL: "/v1/media/fixture-image", ContentType: in.ContentType}, nil
				},
			})
			if err != nil || result.Status != "completed" {
				t.Fatalf("image submit: %+v, %v", result, err)
			}
			if result.Usage["output_tokens"] != float64(tc.want["output_tokens"]) {
				t.Errorf("image submit returned unexpected output usage: %+v", result.Usage)
			}
			got, err := rt.NormalizeUsage(t.Context(), bundle.ID, bundle.SourceJS, UsageInput{RawUsage: result.Usage})
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("normalized image usage: got %+v, want %+v, err %v", got, tc.want, err)
			}
		})
	}
}

func TestM14OpenAIVideosProfilesAndCustody(t *testing.T) {
	bundle := m14Builtin(t, "openai-videos")
	rt := NewRuntime(nil)
	provider := ProviderConfig{BaseURL: "https://video.example.test", APIKey: "fixture-video"}
	const videosURL = "https://video.example.test/v1/videos/"
	for _, tc := range []struct{ profile, submitPath, id, encodedID, completion, mediaURL, auth string }{
		{"", "/videos", "sora:123", "sora%3A123", `{"status":"completed","usage":{"output_video_ms":5500,"input_video_ms":2100,"output_tokens":33}}`, videosURL + "sora%3A123/content", "provider_bearer"},
		{"videos_generations", "/videos/generations", "veo_3.1_abc", "veo_3.1_abc", `{"data":{"status":"succeeded","video_url":"https://cdn.example.test/a.mp4","duration_ms":5500,"usage":{"input_video_ms":2100,"completion_tokens":33}}}`, "https://cdn.example.test/a.mp4", "none"},
		{"video_generations", "/video/generations", "video_42", "video_42", `{"status":"success","output":{"url":"https://cdn.example.test/b.mp4","seconds":5.5,"usage":{"input_video_ms":2100,"output_tokens":33}}}`, "https://cdn.example.test/b.mp4", "none"},
	} {
		t.Run(tc.submitPath, func(t *testing.T) {
			ctx := t.Context()
			config := map[string]any{}
			if tc.profile != "" {
				config["path_profile"] = tc.profile
			}
			isMultipart := tc.profile == "video_generations"
			request := map[string]any{"prompt": "Orbit", "generate_audio": false, "seed": 0, "ignored": "private"}
			if isMultipart {
				request["_multipart"] = MultipartInput{
					Fields: map[string][]string{"prompt": {"Orbit"}, "model": {"public-video"}, "async": {"false"}},
					Files:  []MultipartFile{{FieldName: "input_reference", Filename: "frame.png", ContentType: "image/png", DataBase64: "aQ=="}},
				}
			}
			states := []string{"queued", "submitted", "pending", "in_progress", "running", "processing"}
			next := 0
			resource := videosURL + tc.encodedID
			exec := ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
				if in.Headers["Authorization"] != "Bearer fixture-video" {
					t.Error("video request lost its static key")
				}
				switch in.Method {
				case http.MethodPost:
					if in.URL != "https://video.example.test/v1"+tc.submitPath {
						t.Errorf("submit URL = %s", in.URL)
					}
					if isMultipart {
						if in.Multipart == nil || !reflect.DeepEqual(in.Multipart.Fields, map[string][]string{"prompt": {"Orbit"}, "model": {"up-video"}}) ||
							!reflect.DeepEqual(in.Multipart.Files, request["_multipart"].(MultipartInput).Files) {
							t.Errorf("invalid video upload: %+v", in.Multipart)
						}
					} else if in.Body != `{"model":"up-video","prompt":"Orbit","seed":0,"generate_audio":false}` {
						t.Errorf("video JSON field allowlist: %s", in.Body)
					}
					return HTTPResponseOutput{Status: 202, Body: `{"data":{"task_id":"` + tc.id + `"}}`}, nil
				case http.MethodGet:
					if in.URL != resource {
						t.Errorf("poll URL = %s", in.URL)
					}
					if next < len(states) {
						body := `{"status":"` + states[next] + `"}`
						next++
						return HTTPResponseOutput{Status: 200, Body: body}, nil
					}
					return HTTPResponseOutput{Status: 200, Body: tc.completion}, nil
				case http.MethodDelete:
					if in.URL != resource {
						t.Errorf("cancel URL = %s", in.URL)
					}
					return HTTPResponseOutput{Status: 204}, nil
				default:
					return HTTPResponseOutput{}, errors.New("unexpected method")
				}
			}}
			created, err := rt.Submit(ctx, bundle.ID, bundle.SourceJS, SubmitInput{Request: request, Model: "public-video", UpstreamModel: "up-video", Provider: provider, RouteConfig: config}, exec)
			if err != nil || created.Status != "in_progress" || created.UpstreamTaskID != tc.id {
				t.Fatalf("video submit: %+v, %v", created, err)
			}
			in := PollInput{UpstreamTaskID: created.UpstreamTaskID, Provider: provider, RouteConfig: config}
			for _, state := range states {
				got, err := rt.Poll(ctx, bundle.ID, bundle.SourceJS, in, exec)
				if err != nil || got.Status != "in_progress" {
					t.Fatalf("video state %s: %+v, %v", state, got, err)
				}
			}
			got, err := rt.Poll(ctx, bundle.ID, bundle.SourceJS, in, exec)
			if err != nil || got.Status != "completed" || len(got.PendingMedia) != 1 {
				t.Fatalf("video completion: %+v, %v", got, err)
			}
			if media := got.PendingMedia[0]; media.ResultKey != "video" || media.URL != tc.mediaURL || media.AuthMode != tc.auth {
				t.Fatalf("wrong video custody: %+v", media)
			}
			usage, err := rt.NormalizeUsage(ctx, bundle.ID, bundle.SourceJS, UsageInput{RawUsage: got.Usage, Request: request})
			if err != nil || !reflect.DeepEqual(usage, NormalizedUsage{"calls": 1, "output_video_ms": 5500, "input_video_ms": 2100, "output_tokens": 33}) {
				t.Fatalf("normalized video usage: %+v, %v", usage, err)
			}
			cancelled, err := rt.Cancel(ctx, bundle.ID, bundle.SourceJS, CancelInput{UpstreamTaskID: created.UpstreamTaskID, Provider: provider, RouteConfig: config}, exec)
			if err != nil || !cancelled.Cancelled {
				t.Fatalf("video cancellation: %+v, %v", cancelled, err)
			}
		})
	}
}

func TestM14OpenAIVideosRejectsInvalidRoutingAndNormalizesFallback(t *testing.T) {
	bundle := m14Builtin(t, "openai-videos")
	rt := NewRuntime(nil)
	provider := ProviderConfig{BaseURL: "https://video.example.test/v1", APIKey: "fixture"}
	noIO := ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		t.Error("invalid video input reached HTTP")
		return HTTPResponseOutput{}, errors.New("unexpected network call")
	}}
	ctx := t.Context()
	config := map[string]any{"path_profile": "https://unapproved.example.test/videos"}
	if got, err := rt.Submit(ctx, bundle.ID, bundle.SourceJS, SubmitInput{Provider: provider, RouteConfig: config}, noIO); err != nil || got.ErrorCode != "invalid_path_profile" {
		t.Fatalf("invalid video profile: %+v, %v", got, err)
	}
	if got, err := rt.Poll(ctx, bundle.ID, bundle.SourceJS, PollInput{Provider: provider, UpstreamTaskID: "valid-id", RouteConfig: config}, noIO); err != nil || got.ErrorCode != "invalid_path_profile" {
		t.Fatalf("invalid poll profile: %+v, %v", got, err)
	}
	if got, err := rt.Cancel(ctx, bundle.ID, bundle.SourceJS, CancelInput{Provider: provider, UpstreamTaskID: "valid-id", RouteConfig: config}, noIO); err != nil || got.Cancelled || got.Message != "invalid_path_profile" {
		t.Fatalf("invalid cancel profile: %+v, %v", got, err)
	}
	for _, id := range []string{"", "../video", "video..2", "video/2", "video?2", "video%20", "-video", "video\n", strings.Repeat("a", 193)} {
		if got, err := rt.Poll(ctx, bundle.ID, bundle.SourceJS, PollInput{Provider: provider, UpstreamTaskID: id}, noIO); err != nil || got.ErrorCode != "invalid_task_id" {
			t.Fatalf("poll should reject task ID %q: %+v, %v", id, got, err)
		}
		if got, err := rt.Cancel(ctx, bundle.ID, bundle.SourceJS, CancelInput{Provider: provider, UpstreamTaskID: id}, noIO); err != nil || got.Cancelled || got.Message != "invalid_task_id" {
			t.Fatalf("cancel should reject task ID %q: %+v, %v", id, got, err)
		}
	}
	stub := func(body string) ExecutionContext {
		return ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			return HTTPResponseOutput{Status: 200, Body: body}, nil
		}}
	}
	if got, err := rt.Submit(ctx, bundle.ID, bundle.SourceJS, SubmitInput{Provider: provider}, stub(`{"id":"unexpected/path"}`)); err != nil || got.ErrorCode != "invalid_task_id" {
		t.Fatalf("submit should reject malformed upstream task IDs: %+v, %v", got, err)
	}
	for _, state := range []string{"failed", "cancelled", "expired", "unknown"} {
		got, err := rt.Poll(ctx, bundle.ID, bundle.SourceJS, PollInput{Provider: provider, UpstreamTaskID: "valid-id"}, stub(`{"status":"`+state+`"}`))
		if err != nil || got.Status != "failed" || len(got.PendingMedia) != 0 {
			t.Fatalf("terminal video status %s: %+v, %v", state, got, err)
		}
	}
	for _, tc := range []struct {
		request map[string]any
		want    NormalizedUsage
	}{
		{nil, NormalizedUsage{"calls": 1}},
		{map[string]any{"duration": "4.125", "seconds": 10}, NormalizedUsage{"calls": 1, "output_video_ms": 4125}},
		{map[string]any{"duration": "none", "seconds": 2}, NormalizedUsage{"calls": 1, "output_video_ms": 2000}},
	} {
		got, err := rt.NormalizeUsage(ctx, bundle.ID, bundle.SourceJS, UsageInput{Request: tc.request})
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("fallback usage %+v, want %+v: %v", got, tc.want, err)
		}
	}
}
