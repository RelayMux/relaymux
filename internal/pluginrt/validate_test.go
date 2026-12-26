package pluginrt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestValidateHookBlocksHostIO(t *testing.T) {
	rt := NewRuntime(nil)
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{
			name: "blocks host.http.request",
			src: `module.exports = {
				validate: function() {
					host.http.request({method: "GET", url: "https://example.test"});
					return {valid: true};
				}
			};`,
			want: "host.http is forbidden in pure hook validate",
		},
		{
			name: "blocks host.media.stage",
			src: `module.exports = {
				validate: function() {
					host.media.stage({url: "https://example.test/a.mp3"});
					return {valid: true};
				}
			};`,
			want: "host.media.stage is forbidden in pure hook validate",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rt.Validate(context.Background(), tc.name, tc.src, ValidateInput{
				Endpoint: "/v1/audio/generations",
				Request:  map[string]any{"content": []any{map[string]any{"type": "text", "text": "hi"}}},
			})
			if !errors.Is(err, domain.ErrPluginError) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected pure hook rejection containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestValidateHookFormatsAndLegacyCompatibility(t *testing.T) {
	rt := NewRuntime(nil)
	for _, tc := range []struct {
		name        string
		src         string
		wantValid   bool
		wantCode    string
		wantMessage string
	}{
		{
			name:      "legacy plugin without validate passes",
			src:       `module.exports = { manifest: function(){ return {id:"legacy",version:"1.0.0",modality:"audio"}; } };`,
			wantValid: true,
		},
		{
			name:      "valid false object",
			src:       `module.exports = { validate: function(){ return {valid:false, error_code:"invalid_audio_request", error_message:"content required"}; } };`,
			wantValid: false, wantCode: "invalid_audio_request", wantMessage: "content required",
		},
		{
			name:      "status failed object",
			src:       `module.exports = { validate: function(){ return {status:"failed", error_code:"invalid_speech_request", error_message:"voice missing"}; } };`,
			wantValid: false, wantCode: "invalid_speech_request", wantMessage: "voice missing",
		},
		{
			name:      "valid true object",
			src:       `module.exports = { validate: function(){ return {valid:true}; } };`,
			wantValid: true,
		},
		{
			name:      "null return treated as valid",
			src:       `module.exports = { validate: function(){ return null; } };`,
			wantValid: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := rt.Validate(context.Background(), tc.name, tc.src, ValidateInput{
				Model:         "audio-test",
				UpstreamModel: "up-audio",
				Endpoint:      "/v1/audio/generations",
				Request:       map[string]any{},
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Valid != tc.wantValid || res.ErrorCode != tc.wantCode || res.ErrorMessage != tc.wantMessage {
				t.Fatalf("got %+v, want valid=%t code=%q msg=%q", res, tc.wantValid, tc.wantCode, tc.wantMessage)
			}
		})
	}
}

func TestVolcengineAudioV110ValidateAndCompatibility(t *testing.T) {
	rt := NewRuntime(egress.NewPool(egress.Options{}))
	volc := m14Builtin(t, "volcengine-audio")
	if volc.Version != "1.1.0" {
		t.Fatalf("volcengine-audio version = %q, want 1.1.0", volc.Version)
	}
	var fixture ContractFixture
	if err := json.Unmarshal([]byte(volc.FixtureJSON), &fixture); err != nil {
		t.Fatal(err)
	}
	report := rt.VerifyContract(context.Background(), volc.ID, volc.SourceJS, fixture)
	if !report.Passed {
		t.Fatalf("volcengine-audio contract failed: %v", report.Errors)
	}
	foundValidate := false
	for _, c := range report.Checks {
		if c == "validate:ok" {
			foundValidate = true
		}
	}
	if !foundValidate {
		t.Fatalf("expected validate:ok in contract checks, got %v", report.Checks)
	}

	for _, tc := range []struct {
		name string
		req  map[string]any
		ok   bool
		want string
	}{
		{"missing content", map[string]any{}, false, "content"},
		{"empty content", map[string]any{"content": []any{}}, false, "non-empty array"},
		{"content not array", map[string]any{"content": "hello"}, false, "non-empty array"},
		{"text item missing text", map[string]any{"content": []any{map[string]any{"type": "text"}}}, false, "text"},
		{"audio_url item missing url", map[string]any{"content": []any{map[string]any{"type": "audio_url"}}}, false, "audio_url.url"},
		{"video_url item missing url", map[string]any{"content": []any{map[string]any{"type": "video_url"}}}, false, "video_url.url"},
		{"invalid output_format", map[string]any{"content": []any{map[string]any{"type": "text", "text": "rain"}}, "output_format": "flac"}, false, "mp3"},
		{"valid mp3", map[string]any{"content": []any{map[string]any{"type": "text", "text": "rain"}}, "output_format": "mp3"}, true, ""},
		{"valid wav", map[string]any{"content": []any{map[string]any{"type": "text", "text": "rain"}}, "output_format": "wav"}, true, ""},
		{"valid pcm", map[string]any{"content": []any{map[string]any{"type": "text", "text": "rain"}}, "output_format": "pcm"}, true, ""},
		{"valid ogg_opus", map[string]any{"content": []any{map[string]any{"type": "text", "text": "rain"}}, "output_format": "ogg_opus"}, true, ""},
		{"valid multimodal items", map[string]any{"content": []any{
			map[string]any{"type": "text", "text": "dub"},
			map[string]any{"type": "video_url", "video_url": map[string]any{"url": "https://203.0.113.1/a.mp4"}},
			map[string]any{"type": "audio_url", "audio_url": map[string]any{"url": "https://203.0.113.1/a.wav"}},
		}}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := rt.Validate(context.Background(), volc.ID, volc.SourceJS, ValidateInput{
				Request:  tc.req,
				Model:    "audio-model",
				Endpoint: "/v1/audio/generations",
			})
			if err != nil {
				t.Fatalf("Validate error: %v", err)
			}
			if res.Valid != tc.ok {
				t.Fatalf("valid=%t, want %t (res=%+v)", res.Valid, tc.ok, res)
			}
			if !tc.ok {
				if res.ErrorCode != "invalid_audio_request" || !strings.Contains(res.ErrorMessage, tc.want) {
					t.Fatalf("unexpected rejection: %+v (want %q)", res, tc.want)
				}
				lower := strings.ToLower(res.ErrorMessage)
				for _, vendor := range []string{"volcengine", "bytedance", "doubao", "ark", "seed"} {
					if strings.Contains(lower, vendor) {
						t.Fatalf("white-label leak %q in error_message: %q", vendor, res.ErrorMessage)
					}
				}
				// submit() must return the same readable white-label error_message when called directly.
				sub, subErr := rt.Submit(context.Background(), volc.ID, volc.SourceJS, SubmitInput{
					Request:  tc.req,
					Model:    "audio-model",
					Endpoint: "/v1/audio/generations",
					Provider: ProviderConfig{BaseURL: "https://unused.example.test", APIKey: "sk-unused"},
				}, ExecutionContext{})
				if subErr != nil || sub.Status != "failed" || sub.ErrorCode != "invalid_audio_request" || sub.ErrorMessage != res.ErrorMessage {
					t.Fatalf("submit mismatch: sub=%+v err=%v", sub, subErr)
				}
			}
		})
	}

	// Compatible audio plugins without validate() must stay skipped/valid.
	for _, id := range []string{"fal-audio", "elevenlabs-audio"} {
		bp := m14Builtin(t, id)
		var f ContractFixture
		if err := json.Unmarshal([]byte(bp.FixtureJSON), &f); err != nil {
			t.Fatal(err)
		}
		rep := rt.VerifyContract(context.Background(), bp.ID, bp.SourceJS, f)
		if !rep.Passed {
			t.Fatalf("%s contract failed: %v", id, rep.Errors)
		}
		skipped := false
		for _, c := range rep.Checks {
			if c == "validate:skipped" {
				skipped = true
			}
		}
		if !skipped {
			t.Fatalf("expected validate:skipped for %s, got %v", id, rep.Checks)
		}
	}
}
