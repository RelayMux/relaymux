package pluginrt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
	for _, id := range []string{"ace-step-music", "openai-images", "openai-audio", "kling-video", "fal-video", "managed-image", "managed-video", "managed-music", "volcengine-image", "volcengine-video", "volcengine-audio"} {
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
