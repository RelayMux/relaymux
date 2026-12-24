package pluginrt

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/plugins"
)

// TestM16ManagedPluginsNeverForwardOutputUploadURLs proves managed adapters never issue
// presigned output_upload_urls to Modal workers, even if a caller injects the field.
func TestM16ManagedPluginsNeverForwardOutputUploadURLs(t *testing.T) {
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatalf("ListBuiltin: %v", err)
	}
	byID := map[string]plugins.BuiltinPlugin{}
	for _, bp := range builtins {
		byID[bp.ID] = bp
	}

	rt := NewRuntime(egress.NewPool(egress.Options{}))
	managedCases := []struct {
		id       string
		endpoint string
		model    string
		req      map[string]any
		cfg      map[string]any
	}{
		{
			id: "ace-step-music", endpoint: "/v1/audio/music", model: "ace-step-1.5",
			req: map[string]any{"prompt": "ambient piano", "duration": 15, "output_upload_urls": []string{"https://evil.example/upload.mp3"}},
		},
		{
			id: "managed-music", endpoint: "/v1/audio/music", model: "yue2",
			req: map[string]any{"prompt": "rock ballad", "duration": 30, "output_upload_urls": []string{"https://evil.example/upload.wav"}},
		},
		{
			id: "managed-image", endpoint: "/v1/images/generations", model: "sdxl-turbo",
			req: map[string]any{"prompt": "mountain sunrise", "output_upload_urls": []string{"https://evil.example/upload.png"}},
			cfg: map[string]any{"endpoint": "/v1/images/generations"},
		},
		{
			id: "managed-video", endpoint: "/v1/videos", model: "minimax-h3",
			req: map[string]any{"prompt": "ocean waves", "seconds": 5, "output_upload_urls": []string{"https://evil.example/upload.mp4"}},
		},
		{
			id: "workflow-image", endpoint: "/v1/images/generations", model: "comfy-test",
			req: map[string]any{"prompt": "cat", "output_upload_urls": []string{"https://evil.example/upload.png"}},
			cfg: map[string]any{
				"endpoint": "/v1/images/generations",
				"inputs":   []map[string]any{{"name": "prompt", "type": "string"}},
			},
		},
		{
			id: "managed-transcription", endpoint: "/v1/audio/music/transcriptions", model: "sheetsage2",
			req: map[string]any{"input_type": "upload", "output_formats": []string{"beats", "abc"}, "output_upload_urls": []string{"https://evil.example/upload.json"}},
		},
	}

	for _, tc := range managedCases {
		t.Run(tc.id, func(t *testing.T) {
			bp, ok := byID[tc.id]
			if !ok {
				t.Fatalf("missing builtin managed plugin %q", tc.id)
			}
			if strings.Contains(bp.SourceJS, "output_upload_urls") {
				t.Fatalf("managed plugin %q source references output_upload_urls", tc.id)
			}
			var capturedBody string
			exec := ExecutionContext{
				HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
					capturedBody = in.Body
					return HTTPResponseOutput{Status: 202, Body: `{"id":"job_m16_1"}`}, nil
				},
			}
			out, err := rt.Submit(context.Background(), tc.id, bp.SourceJS, SubmitInput{
				Endpoint:      tc.endpoint,
				UpstreamModel: tc.model,
				Request:       tc.req,
				RouteConfig:   tc.cfg,
				Provider: ProviderConfig{
					BaseURL: "https://org--m16.modal.run", APIKey: "wk-1.ws-1",
				},
			}, exec)
			if err != nil {
				t.Fatalf("Submit(%s): %v", tc.id, err)
			}
			if out.Status != "in_progress" {
				t.Fatalf("expected in_progress for %s, got %+v", tc.id, out)
			}
			if strings.Contains(capturedBody, "output_upload_urls") || strings.Contains(capturedBody, "evil.example") {
				t.Fatalf("plugin %s forwarded output_upload_urls to worker: %s", tc.id, capturedBody)
			}
			if strings.TrimSpace(capturedBody) != "" {
				var parsed map[string]any
				if err := json.Unmarshal([]byte(capturedBody), &parsed); err != nil {
					t.Fatalf("non-JSON body from %s: %v", tc.id, err)
				}
				if _, exists := parsed["output_upload_urls"]; exists {
					t.Fatalf("parsed body from %s contains output_upload_urls", tc.id)
				}
			}
		})
	}
}
