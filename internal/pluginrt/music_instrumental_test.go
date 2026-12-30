package pluginrt

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/plugins"
)

func TestMusicPluginsInstrumentalAndAliasNormalization(t *testing.T) {
	ctx := t.Context()
	rt := NewRuntime(egress.NewPool(egress.Options{}))
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatalf("ListBuiltin: %v", err)
	}
	byID := map[string]plugins.BuiltinPlugin{}
	for _, bp := range builtins {
		byID[bp.ID] = bp
	}

	t.Run("managed-music maps is_instrumental to canonical instrumental", func(t *testing.T) {
		bp := byID["managed-music"]
		for _, tc := range []struct {
			name     string
			req      map[string]any
			wantInst *bool
			wantFail string
		}{
			{name: "canonical true", req: map[string]any{"prompt": "piano", "instrumental": true}, wantInst: ptrBool(true)},
			{name: "alias true", req: map[string]any{"prompt": "piano", "is_instrumental": true}, wantInst: ptrBool(true)},
			{name: "alias false", req: map[string]any{"prompt": "piano", "is_instrumental": false}, wantInst: ptrBool(false)},
			{name: "matching both", req: map[string]any{"prompt": "piano", "instrumental": true, "is_instrumental": true}, wantInst: ptrBool(true)},
			{name: "conflicting flags", req: map[string]any{"prompt": "piano", "instrumental": true, "is_instrumental": false}, wantFail: "invalid_audio_request"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var captured map[string]any
				called := false
				out, err := rt.Submit(ctx, bp.ID, bp.SourceJS, SubmitInput{
					Endpoint:      "/v1/audio/music",
					Model:         "yue2",
					UpstreamModel: "yue2",
					Request:       tc.req,
					Provider:      ProviderConfig{BaseURL: "https://worker.example.test", APIKey: "wk.ws"},
				}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
					called = true
					if err := json.Unmarshal([]byte(in.Body), &captured); err != nil {
						t.Fatalf("unmarshal upstream body: %v", err)
					}
					return HTTPResponseOutput{Status: 202, Body: `{"id":"yue2_job_1"}`}, nil
				}})
				if err != nil {
					t.Fatalf("Submit: %v", err)
				}
				if tc.wantFail != "" {
					if called || out.Status != "failed" || out.ErrorCode != tc.wantFail {
						t.Fatalf("expected failure %q without HTTP call, got called=%v out=%+v", tc.wantFail, called, out)
					}
					return
				}
				if !called || out.Status != "in_progress" {
					t.Fatalf("expected in_progress with HTTP call, got called=%v out=%+v", called, out)
				}
				if _, leaked := captured["is_instrumental"]; leaked {
					t.Fatalf("managed-music leaked is_instrumental upstream: %v", captured)
				}
				if got, ok := captured["instrumental"].(bool); !ok || got != *tc.wantInst {
					t.Fatalf("upstream instrumental = %#v, want %v", captured["instrumental"], *tc.wantInst)
				}
			})
		}
	})

	t.Run("ace-step-music normalizes is_instrumental, duration aliases, and response_format", func(t *testing.T) {
		bp := byID["ace-step-music"]
		var captured map[string]any
		out, err := rt.Submit(ctx, bp.ID, bp.SourceJS, SubmitInput{
			Endpoint:      "/v1/audio/music",
			Model:         "ace-step-1.5",
			UpstreamModel: "ace-step-1.5",
			Request: map[string]any{
				"prompt":           "upbeat wooden percussion",
				"is_instrumental":  true,
				"duration_seconds": 85,
				"response_format":  "flac",
			},
			Provider: ProviderConfig{BaseURL: "https://ace.example.test", APIKey: "wk.ws"},
		}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			if err := json.Unmarshal([]byte(in.Body), &captured); err != nil {
				t.Fatalf("unmarshal upstream body: %v", err)
			}
			return HTTPResponseOutput{Status: 202, Body: `{"id":"ace_job_1"}`}, nil
		}})
		if err != nil || out.Status != "in_progress" {
			t.Fatalf("ace-step submit failed: %+v err=%v", out, err)
		}
		if captured["instrumental"] != true || captured["duration"] != float64(85) || captured["audio_format"] != "flac" {
			t.Fatalf("unexpected ace-step upstream payload: %+v", captured)
		}
		if _, leaked := captured["is_instrumental"]; leaked {
			t.Fatalf("ace-step-music leaked is_instrumental upstream: %v", captured)
		}

		// Conflicting instrumental flags fail before HTTP call.
		called := false
		conflictOut, err := rt.Submit(ctx, bp.ID, bp.SourceJS, SubmitInput{
			Endpoint:      "/v1/audio/music",
			Model:         "ace-step-1.5",
			UpstreamModel: "ace-step-1.5",
			Request:       map[string]any{"prompt": "piano", "instrumental": false, "is_instrumental": true},
			Provider:      ProviderConfig{BaseURL: "https://ace.example.test", APIKey: "wk.ws"},
		}, ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			called = true
			return HTTPResponseOutput{Status: 202, Body: `{"id":"nope"}`}, nil
		}})
		if err != nil || called || conflictOut.Status != "failed" || conflictOut.ErrorCode != "invalid_audio_request" {
			t.Fatalf("expected conflict rejection, got called=%v out=%+v err=%v", called, conflictOut, err)
		}
	})

	t.Run("minimax-audio maps canonical instrumental and audio_format", func(t *testing.T) {
		bp := byID["minimax-audio"]
		var captured map[string]any
		out, err := rt.Submit(ctx, bp.ID, bp.SourceJS, SubmitInput{
			Endpoint:      "/v1/audio/music",
			Model:         "minimax-music",
			UpstreamModel: "music-2.0",
			Request: map[string]any{
				"prompt":       "calm strings",
				"instrumental": true,
				"audio_format": "wav",
			},
			Provider: ProviderConfig{BaseURL: "https://minimax.example.test", APIKey: "sk-mm"},
		}, ExecutionContext{HTTPExec: func(_ context.Context, in HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			if err := json.Unmarshal([]byte(in.Body), &captured); err != nil {
				t.Fatalf("unmarshal upstream body: %v", err)
			}
			return HTTPResponseOutput{Status: 200, Body: `{"base_resp":{"status_code":0},"data":{"audio":"https://cdn.example.test/song.wav"},"extra_info":{"audio_length":15000}}`}, nil
		}})
		if err != nil || out.Status != "completed" {
			t.Fatalf("minimax-audio submit failed: %+v err=%v", out, err)
		}
		if captured["is_instrumental"] != true {
			t.Fatalf("minimax-audio did not map instrumental -> is_instrumental: %+v", captured)
		}
		audioSetting, _ := captured["audio_setting"].(map[string]any)
		if audioSetting["format"] != "wav" {
			t.Fatalf("minimax-audio did not map audio_format -> audio_setting.format: %+v", captured)
		}

		// Conflicting flags rejected.
		called := false
		conflictOut, err := rt.Submit(ctx, bp.ID, bp.SourceJS, SubmitInput{
			Endpoint:      "/v1/audio/music",
			Model:         "minimax-music",
			UpstreamModel: "music-2.0",
			Request:       map[string]any{"prompt": "calm strings", "instrumental": true, "is_instrumental": false},
			Provider:      ProviderConfig{BaseURL: "https://minimax.example.test", APIKey: "sk-mm"},
		}, ExecutionContext{HTTPExec: func(_ context.Context, _ HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
			called = true
			return HTTPResponseOutput{Status: 200, Body: `{}`}, nil
		}})
		if err != nil || called || conflictOut.Status != "failed" || conflictOut.ErrorCode != "invalid_audio_request" {
			t.Fatalf("expected minimax conflict rejection, got called=%v out=%+v err=%v", called, conflictOut, err)
		}
	})
}

func ptrBool(v bool) *bool { return &v }
