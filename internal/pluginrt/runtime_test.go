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

func TestSubmitBudgetBoundsAndLegacyImageDefault(t *testing.T) {
	rt := NewRuntime(nil)
	for _, tc := range []struct {
		name, fields string
		budget       int
		reject       bool
	}{
		{"synchronous equality", `timeout_sec:90,submit_timeout_sec:90`, 90, false},
		{"legacy built-in image", `timeout_sec:120`, 90, false},
		{"legacy built-in image short lifetime", `timeout_sec:40`, 40, false},
		{"legacy async", `timeout_sec:120,async:true`, 0, false},
		{"explicit zero", `timeout_sec:120,submit_timeout_sec:0`, 0, true},
		{"explicit null", `timeout_sec:120,submit_timeout_sec:null`, 0, true},
		{"negative", `timeout_sec:120,submit_timeout_sec:-1`, 0, true},
		{"fractional", `timeout_sec:120,submit_timeout_sec:1.5`, 0, true},
		{"above task lifetime", `timeout_sec:120,submit_timeout_sec:121`, 0, true},
		{"above hard cap", `timeout_sec:800,submit_timeout_sec:241`, 0, true},
		{"long submit needs poll time", `timeout_sec:120,async:true,long_submit:true,submit_timeout_sec:120`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `module.exports.manifest = function(){return {id:"gemini-image",version:"1",modality:"image",` + tc.fields + `}};`
			m, err := rt.Manifest(t.Context(), "gemini-image", src)
			if tc.reject {
				if !errors.Is(err, domain.ErrPluginError) {
					t.Fatalf("invalid submit budget accepted: %+v, %v", m, err)
				}
			} else if err != nil || m.SubmitTimeoutSec != tc.budget {
				t.Fatalf("unexpected submit budget: %d, %v", m.SubmitTimeoutSec, err)
			}
		})
	}
	const custom = `module.exports.manifest = function(){return {id:"custom-image",version:"1",modality:"image",timeout_sec:120}};`
	if m, err := rt.Manifest(t.Context(), "custom-image", custom); err != nil || m.SubmitTimeoutSec != 0 {
		t.Fatalf("custom adapter defaults changed: %+v, %v", m, err)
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
		Model:         "gemini-3-pro-image-preview",
		UpstreamModel: "gemini-3-pro-image-preview",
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

func TestGeminiImageSerializesSquareSize(t *testing.T) {
	for _, model := range []string{"gemini-3-pro-image-preview", "gemini-3.1-flash-image-preview",
		"nano-banana-2.1", "nano-banana-3", "imagen-4.0-generate-001"} {
		t.Run(model, func(t *testing.T) {
			result, req := captureGeminiImageRequest(t, model, map[string]any{"prompt": "fixture", "size": "1024x1024"})
			if result.Status != "completed" {
				t.Fatalf("unexpected adapter result: %s / %s", result.Status, result.ErrorCode)
			}
			if strings.HasPrefix(model, "imagen-") {
				if !strings.HasSuffix(req.path, ":predict") || req.Parameters["aspectRatio"] != "1:1" || req.Parameters["sampleImageSize"] != "1K" {
					t.Fatalf("unexpected Imagen size parameters: %v", req.Parameters)
				}
			} else if !strings.HasSuffix(req.path, ":generateContent") ||
				!reflect.DeepEqual(req.ImageConfig, map[string]any{"aspectRatio": "1:1", "imageSize": "1K"}) {
				t.Fatalf("unexpected serialized imageConfig: %v", req.ImageConfig)
			}
			dimensions, _ := result.Result["image_dimensions"].(map[string]any)
			if dimensions["guarantee"] != "exact_pixels" || dimensions["width"] != float64(1024) || dimensions["height"] != float64(1024) {
				t.Fatalf("unexpected square dimensions contract: %v", dimensions)
			}
		})
	}
}

func TestGeminiImageSizeContract(t *testing.T) {
	const gemini = "gemini-3.1-flash-image-preview"
	const imagen = "imagen-4.0-generate-001"
	for _, tc := range []struct {
		name, model, ratio, tier, guarantee string
		request                             map[string]any
	}{
		{"portrait", gemini, "2:3", "1K", "aspect_ratio", map[string]any{"size": "1024x1536"}},
		{"landscape", gemini, "3:2", "1K", "aspect_ratio", map[string]any{"size": "1536x1024"}},
		{"wide", gemini, "16:9", "1K", "aspect_ratio", map[string]any{"size": "1344x768"}},
		{"tall", gemini, "9:16", "1K", "aspect_ratio", map[string]any{"size": "768x1344"}},
		{"none", gemini, "", "", "observed", nil},
		{"auto", gemini, "", "", "observed", map[string]any{"size": "auto"}},
		{"native ratio", gemini, "4:5", "", "aspect_ratio", map[string]any{"aspect_ratio": "4:5"}},
		{"native tier", gemini, "", "2K", "observed", map[string]any{"image_size": "2k"}},
		{"native both", gemini, "1:8", "512", "aspect_ratio", map[string]any{"aspect_ratio": "1:8", "image_size": "512"}},
		{"matching native", gemini, "1:1", "2K", "exact_pixels", map[string]any{"size": "2048x2048", "aspect_ratio": "1:1", "image_size": "2K"}},
		{"4K square", "gemini-3-pro-image-preview", "1:1", "4K", "exact_pixels", map[string]any{"size": "4096x4096"}},
		{"fixed tier", "gemini-2.5-flash-image", "1:1", "", "exact_pixels", map[string]any{"size": "1024x1024"}},
		{"canonical Nano Banana 3 tier", "models/gemini-nano-banana-3", "1:1", "8K", "exact_pixels", map[string]any{"size": "8192x8192"}},
		{"Nano Banana 2.1 native ratio", "gemini-nano-banana-2.1", "1:8", "1K", "aspect_ratio", map[string]any{"aspect_ratio": "1:8", "image_size": "1K"}},
		{"Nano Banana 2.1 unsupported tier", "nano-banana-2.1", "", "", "", map[string]any{"image_size": "512"}},
		{"conflicting ratio", gemini, "", "", "", map[string]any{"size": "1024x1024", "aspect_ratio": "16:9"}},
		{"conflicting tier", gemini, "", "", "", map[string]any{"size": "1024x1024", "image_size": "2K"}},
		{"unsupported pixels", gemini, "", "", "", map[string]any{"size": "1000x1200"}},
		{"null size", gemini, "", "", "", map[string]any{"size": nil}},
		{"empty native ratio", gemini, "", "", "", map[string]any{"aspect_ratio": ""}},
		{"unsupported pro tier", "gemini-3-pro-image-preview", "", "", "", map[string]any{"image_size": "512"}},
		{"Imagen no size", imagen, "", "", "observed", nil},
		{"Imagen wide", imagen, "16:9", "1K", "aspect_ratio", map[string]any{"size": "1344x768"}},
		{"Imagen native", imagen, "3:4", "2K", "aspect_ratio", map[string]any{"aspect_ratio": "3:4", "image_size": "2K"}},
		{"Imagen unsupported ratio", imagen, "", "", "", map[string]any{"size": "1024x1536"}},
		{"Imagen unsupported tier", imagen, "", "", "", map[string]any{"size": "4096x4096"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := map[string]any{"prompt": "fixture"}
			for k, v := range tc.request {
				request[k] = v
			}
			result, wire := captureGeminiImageRequest(t, tc.model, request)
			if tc.guarantee == "" {
				if result.Status != "failed" || result.ErrorCode != "invalid_image_request" || wire.path != "" {
					t.Fatalf("invalid request reached the upstream or was accepted: %s / %s, path %q", result.Status, result.ErrorCode, wire.path)
				}
				return
			}
			if result.Status != "completed" {
				t.Fatalf("valid request rejected: %s / %s", result.Status, result.ErrorCode)
			}
			params, tierKey := wire.ImageConfig, "imageSize"
			if tc.model == imagen {
				params, tierKey = wire.Parameters, "sampleImageSize"
				if _, exists := params["imageSize"]; exists {
					t.Fatal("Imagen received a generateContent key")
				}
			} else if tc.ratio == "" && tc.tier == "" && params != nil {
				t.Fatalf("imageConfig must be absent when unspecified: %v", params)
			}
			for key, want := range map[string]string{"aspectRatio": tc.ratio, tierKey: tc.tier} {
				value, exists := params[key]
				if (want == "" && exists) || (want != "" && value != want) {
					t.Fatalf("serialized %s = %v, want %q; payload %v", key, value, want, params)
				}
			}
			dimensions, _ := result.Result["image_dimensions"].(map[string]any)
			if dimensions["guarantee"] != tc.guarantee {
				t.Fatalf("unexpected dimensions contract: %v", dimensions)
			}
		})
	}
}

type geminiImageWireRequest struct {
	path             string
	ImageConfig      map[string]any `json:"-"`
	Parameters       map[string]any `json:"parameters"`
	GenerationConfig struct {
		ImageConfig map[string]any `json:"imageConfig"`
	} `json:"generationConfig"`
}

func captureGeminiImageRequest(t *testing.T, model string, request map[string]any) (SubmitResult, geminiImageWireRequest) {
	t.Helper()
	captured := make(chan geminiImageWireRequest, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := geminiImageWireRequest{path: r.URL.Path}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error("decode serialized upstream request", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req.ImageConfig = req.GenerationConfig.ImageConfig
		select {
		case captured <- req:
		default:
			t.Error("unexpected repeat outbound submission")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}],"` +
			`predictions":[{"bytesBase64Encoded":"iVBORw0KGgo=","mimeType":"image/png"}]}`))
	}))
	defer upstream.Close()
	rt := NewRuntime(egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	builtin := m14Builtin(t, "gemini-image")
	result, err := rt.Submit(t.Context(), builtin.ID, builtin.SourceJS, SubmitInput{
		UpstreamModel: model, Model: "image-test", Endpoint: "/v1/images/generations",
		Request: request, Provider: ProviderConfig{BaseURL: upstream.URL, APIKey: "fixture-image-key"},
	}, ExecutionContext{MediaStager: func(context.Context, StageMediaInput, egress.RequestOptions) (StageMediaOutput, error) {
		return StageMediaOutput{AssetID: "fixture", URL: "/v1/media/fixture", ContentType: "image/png"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-captured:
		return result, req
	default:
		return result, geminiImageWireRequest{}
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

func TestManagedVideoAndAceStepDurationUsageAnd720pMapping(t *testing.T) {
	ctx := t.Context()
	rt := NewRuntime(nil)
	builtin, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]plugins.BuiltinPlugin{}
	for _, b := range builtin {
		byID[b.ID] = b
	}

	// 1. ace-step-music emits audio_ms alongside calls for per-second audio billing.
	ace := byID["ace-step-music"]
	acePoll, err := rt.Poll(ctx, ace.ID, ace.SourceJS, PollInput{
		Provider:       ProviderConfig{BaseURL: "https://ace.example.test", APIKey: "wk.ws"},
		Model:          "ace-step-1.5",
		UpstreamTaskID: "ace_01",
	}, ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		return HTTPResponseOutput{Status: 200, Body: `{"id":"ace_01","status":"completed","audio_format":"mp3","duration_seconds":29.5,"observation":{"gpu_elapsed_sec":12.3}}`}, nil
	}})
	if err != nil || acePoll.Status != "completed" {
		t.Fatalf("ace-step poll failed: %+v err=%v", acePoll, err)
	}
	aceNorm, err := rt.NormalizeUsage(ctx, ace.ID, ace.SourceJS, UsageInput{
		RawUsage: acePoll.Usage, Result: acePoll.Result, Request: map[string]any{"duration": 30}, Modality: domain.ModalityAudio,
	})
	if err != nil || !reflect.DeepEqual(aceNorm, NormalizedUsage{"calls": 1, "audio_ms": 29500}) {
		t.Fatalf("ace-step usage = %+v err=%v", aceNorm, err)
	}

	// 2. managed-video maps 720p -> 768p for minimax-h3* only, leaving flashvsr-video untouched.
	mv := byID["managed-video"]
	for _, tc := range []struct {
		upstream string
		wantRes  string
	}{
		{"minimax-h3", "768p"},
		{"minimax-h3-lite", "768p"},
		{"flashvsr-video", "720p"},
	} {
		var sent map[string]any
		sub, err := rt.Submit(ctx, mv.ID, mv.SourceJS, SubmitInput{
			Provider:      ProviderConfig{BaseURL: "https://vid.example.test", APIKey: "wk.ws"},
			Model:         tc.upstream,
			UpstreamModel: tc.upstream,
			Endpoint:      "/v1/videos",
			Request:       map[string]any{"prompt": "ocean", "seconds": 10, "resolution": "720p"},
		}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			_ = json.Unmarshal([]byte(in.Body), &sent)
			return HTTPResponseOutput{Status: 202, Body: `{"id":"vid_01","status":"queued"}`}, nil
		}})
		if err != nil || sub.Status != "in_progress" {
			t.Fatalf("%s submit failed: %+v err=%v", tc.upstream, sub, err)
		}
		if sent["resolution"] != tc.wantRes {
			t.Fatalf("%s sent resolution=%v want %s", tc.upstream, sent["resolution"], tc.wantRes)
		}
	}

	// 3. managed-video emits output_video_ms alongside calls from poll and normalizeUsage.
	vidPoll, err := rt.Poll(ctx, mv.ID, mv.SourceJS, PollInput{
		Provider:       ProviderConfig{BaseURL: "https://vid.example.test", APIKey: "wk.ws"},
		Model:          "minimax-h3-lite",
		UpstreamTaskID: "vid_01",
	}, ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		return HTTPResponseOutput{Status: 200, Body: `{"id":"vid_01","status":"completed","seconds":"10","usage":{"duration_seconds":10}}`}, nil
	}})
	if err != nil || vidPoll.Status != "completed" {
		t.Fatalf("managed-video poll failed: %+v err=%v", vidPoll, err)
	}
	vidNorm, err := rt.NormalizeUsage(ctx, mv.ID, mv.SourceJS, UsageInput{
		RawUsage: vidPoll.Usage, Result: vidPoll.Result, Request: map[string]any{"seconds": 10}, Modality: domain.ModalityVideo,
	})
	if err != nil || !reflect.DeepEqual(vidNorm, NormalizedUsage{"calls": 1, "output_video_ms": 10000}) {
		t.Fatalf("managed-video usage = %+v err=%v", vidNorm, err)
	}

	// 4. Phase 3: managed-video compiles MiniMax-H3 character_swap and digital_human_base presets without touching M8 workers.
	var swapSent map[string]any
	swapSub, err := rt.Submit(ctx, mv.ID, mv.SourceJS, SubmitInput{
		Provider:      ProviderConfig{BaseURL: "https://vid.example.test", APIKey: "wk.ws"},
		Model:         "minimax-h3-highspeed",
		UpstreamModel: "minimax-h3-highspeed",
		Endpoint:      "/v1/videos",
		Request: map[string]any{
			"preset":               "character_swap",
			"prompt":               "Keep studio rim lighting.",
			"reference_image_urls": []string{"https://cdn.example.test/host.png"},
			"reference_video_urls": []string{"https://cdn.example.test/viral.mp4"},
			"seconds":              6,
		},
	}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		_ = json.Unmarshal([]byte(in.Body), &swapSent)
		return HTTPResponseOutput{Status: 202, Body: `{"id":"vid_swap","status":"queued"}`}, nil
	}})
	if err != nil || swapSub.Status != "in_progress" {
		t.Fatalf("character_swap submit failed: %+v err=%v", swapSub, err)
	}
	if _, leaked := swapSent["preset"]; leaked {
		t.Fatalf("preset must be stripped before upstream H3 dispatch: %+v", swapSent)
	}
	swapPrompt, _ := swapSent["prompt"].(string)
	for _, want := range []string{"subject_definitions:", "<Subject 1>", "<Picture 1>", "<Video 1>", "retention_analysis:", "Keep studio rim lighting."} {
		if !strings.Contains(swapPrompt, want) {
			t.Fatalf("character_swap prompt missing %q: %s", want, swapPrompt)
		}
	}
	if swapSent["prompt_expansion_mode"] != "disabled" {
		t.Fatalf("expected prompt_expansion_mode=disabled, got %v", swapSent["prompt_expansion_mode"])
	}

	var dhSent map[string]any
	dhSub, err := rt.Submit(ctx, mv.ID, mv.SourceJS, SubmitInput{
		Provider:      ProviderConfig{BaseURL: "https://vid.example.test", APIKey: "wk.ws"},
		Model:         "minimax-h3-lite",
		UpstreamModel: "minimax-h3-lite",
		Endpoint:      "/v1/videos",
		Request: map[string]any{
			"preset":          "digital_human_base",
			"first_frame_url": "https://cdn.example.test/portrait.png",
		},
	}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		_ = json.Unmarshal([]byte(in.Body), &dhSent)
		return HTTPResponseOutput{Status: 202, Body: `{"id":"vid_dh","status":"queued"}`}, nil
	}})
	if err != nil || dhSub.Status != "in_progress" {
		t.Fatalf("digital_human_base submit failed: %+v err=%v", dhSub, err)
	}
	dhPrompt, _ := dhSent["prompt"].(string)
	if !strings.Contains(dhPrompt, "at 0.00 seconds into the target video, <Picture 1>") || dhSent["generate_audio"] != false || dhSent["seconds"] != float64(8) {
		t.Fatalf("unexpected digital_human_base payload: %+v", dhSent)
	}

	// Missing reference_video_urls on character_swap must fail cleanly without calling upstream.
	badSwap, err := rt.Submit(ctx, mv.ID, mv.SourceJS, SubmitInput{
		Provider:      ProviderConfig{BaseURL: "https://vid.example.test", APIKey: "wk.ws"},
		Model:         "minimax-h3",
		UpstreamModel: "minimax-h3",
		Endpoint:      "/v1/videos",
		Request:       map[string]any{"preset": "character_swap", "reference_image_urls": []string{"https://cdn.example.test/host.png"}},
	}, ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		t.Fatal("invalid preset must not call upstream")
		return HTTPResponseOutput{}, nil
	}})
	if err != nil || badSwap.Status != "failed" || badSwap.ErrorCode != "invalid_character_swap_preset" {
		t.Fatalf("expected invalid_character_swap_preset failure, got %+v err=%v", badSwap, err)
	}
}
