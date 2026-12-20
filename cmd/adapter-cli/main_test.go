package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/RelayMux/relaymux/plugins"
)

func TestAdapterCLIVerifyAllBuiltinPlugins(t *testing.T) {
	pluginsRoot := filepath.Join("..", "..", "plugins")
	if err := runVerify([]string{pluginsRoot}); err != nil {
		t.Fatalf("adapter-cli verify plugins/ failed: %v", err)
	}
}

func TestAdapterCLIGenerateVerifyAndHotLoad(t *testing.T) {
	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "luma-video.md")
	spec := `# Luma Dream Video API
Base URL: https://api.lumalabs-vendor.test
Authorization: Bearer <token>
POST /v1/dream/video
GET /v1/dream/video/{id}
Async video generation endpoint returning mp4 outputs.
`
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	outDir := filepath.Join(tmp, "luma-video")
	if err := runGenerate([]string{"--spec", specPath, "--out", outDir}); err != nil {
		t.Fatalf("runGenerate: %v", err)
	}

	// Newly generated plugin must pass real Goja sandbox verification cleanly.
	report, err := VerifyPluginDir(context.Background(), outDir)
	if err != nil || !report.Passed {
		t.Fatalf("VerifyPluginDir failed: report=%+v err=%v", report, err)
	}

	// Verify it hot-loads cleanly into Store without errors.
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "cli-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	srcBytes, _ := os.ReadFile(filepath.Join(outDir, "plugin.js"))
	manBytes, _ := json.Marshal(report.Manifest)
	saved, err := st.UpsertPlugin(context.Background(), domain.Actor{UserID: "admin"}, domain.PluginBundle{
		ID:           report.Manifest.ID,
		Version:      report.Manifest.Version,
		Modality:     report.Manifest.Modality,
		ManifestJSON: string(manBytes),
		SourceJS:     string(srcBytes),
		Enabled:      true,
	})
	if err != nil || saved.ID != "luma-video" || saved.Modality != domain.ModalityVideo {
		t.Fatalf("hot-load generated plugin failed: saved=%+v err=%v", saved, err)
	}
}

func TestP1BuiltinPluginLoopbackMatrix(t *testing.T) {
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	prefixes := []string{"dashscope-", "minimax-", "kling-", "fal-", "vidu-", "runware-", "elevenlabs-", "gemini-", "openai-"}
	seen := map[string]bool{}
	for _, item := range builtins {
		family := ""
		for _, prefix := range prefixes {
			if strings.HasPrefix(item.ID, prefix) {
				family = prefix
				break
			}
		}
		if family == "" {
			continue
		}
		seen[family] = true
		t.Run(item.ID, func(t *testing.T) { checkPluginLoopback(t, item) })
	}
	for _, prefix := range prefixes {
		if !seen[prefix] {
			t.Errorf("missing adapter family %s", prefix)
		}
	}
}

func checkPluginLoopback(t *testing.T, item plugins.BuiltinPlugin) {
	t.Helper()
	var fixture pluginrt.ContractFixture
	if err := json.Unmarshal([]byte(item.FixtureJSON), &fixture); err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(fixture.ProviderBaseURL)
	if err != nil {
		t.Fatal(err)
	}
	var next atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(next.Add(1)) - 1
		if i >= len(fixture.MockResponses) {
			t.Errorf("unexpected upstream call %s %s", r.Method, r.URL)
			w.WriteHeader(400)
			return
		}
		expected := fixture.MockResponses[i]
		if expected.Method != r.Method || !strings.Contains(r.URL.String(), expected.URLContains) {
			t.Errorf("call %d: got %s %s, want %s including %s", i, r.Method, r.URL, expected.Method, expected.URLContains)
		}
		for name, v := range expected.ExpectedHeaders {
			if r.Header.Get(name) != v {
				t.Errorf("call %d: header %s differs", i, name)
			}
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		for name, v := range expected.Headers {
			w.Header().Set(name, v)
		}
		if len(expected.BodyBase64) == 0 {
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "application/json")
			}
			w.WriteHeader(expected.Status)
			_, _ = io.WriteString(w, expected.Body)
			return
		}
		data, err := base64.StdEncoding.DecodeString(expected.BodyBase64)
		if err != nil {
			t.Error(err)
		}
		w.WriteHeader(expected.Status)
		_, _ = w.Write(data)
	}))
	defer upstream.Close()
	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	rt := pluginrt.NewRuntime(pool)
	provider := pluginrt.ProviderConfig{BaseURL: upstream.URL + parsed.Path, APIKey: fixture.ProviderAPIKey}
	send := pluginrt.DefaultHTTPExecutor(pool)
	exec := pluginrt.ExecutionContext{HTTPExec: send,
		MediaStager: func(ctx context.Context, input pluginrt.StageMediaInput, opts egress.RequestOptions) (pluginrt.StageMediaOutput, error) {
			if input.PostJSON != "" {
				headers := map[string]string{}
				switch input.AuthMode {
				case "provider_bearer":
					headers["Authorization"] = "Bearer " + provider.APIKey
				case "xi-api-key":
					headers["xi-api-key"] = provider.APIKey
				}
				resp, err := send(ctx, pluginrt.HTTPRequestInput{Method: "POST", URL: input.URL, ContentType: "application/json", Headers: headers, Body: input.PostJSON}, opts)
				if err != nil {
					return pluginrt.StageMediaOutput{}, err
				}
				if resp.Status != 200 {
					return pluginrt.StageMediaOutput{}, fmt.Errorf("media POST status %d", resp.Status)
				}
			}
			return pluginrt.StageMediaOutput{AssetID: "hosted", URL: "/v1/media/hosted", ContentType: input.ContentType}, nil
		}}
	ctx := t.Context()
	submit, err := rt.Submit(ctx, item.ID, item.SourceJS, pluginrt.SubmitInput{Request: fixture.Request, Model: "public-model",
		UpstreamModel: fixture.UpstreamModel, Endpoint: fixture.Endpoint, Provider: provider, RouteConfig: fixture.RouteConfig}, exec)
	if err != nil {
		t.Fatal(err)
	}
	status, usage, res := submit.Status, submit.Usage, submit.Result
	for i := 0; status == "in_progress" && i < 5; i++ {
		poll, err := rt.Poll(ctx, item.ID, item.SourceJS, pluginrt.PollInput{UpstreamTaskID: submit.UpstreamTaskID,
			Model: "public-model", UpstreamModel: fixture.UpstreamModel, Endpoint: fixture.Endpoint, Provider: provider, RouteConfig: fixture.RouteConfig}, exec)
		if err != nil {
			t.Fatal(err)
		}
		status, usage, res = poll.Status, poll.Usage, poll.Result
	}
	if status != fixture.ExpectedStatus {
		t.Fatalf("unexpected loopback status %s", status)
	}
	normalized, err := rt.NormalizeUsage(ctx, item.ID, item.SourceJS, pluginrt.UsageInput{RawUsage: usage, Request: fixture.Request, Result: res, Modality: item.Modality})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range fixture.ExpectedUsage {
		if normalized[key] != want {
			t.Errorf("usage %s: got %d, want %d", key, normalized[key], want)
		}
	}
	if fixture.ExpectedUsageKey != "" && normalized[fixture.ExpectedUsageKey] <= 0 {
		t.Errorf("missing usage %s", fixture.ExpectedUsageKey)
	}
	if fixture.TestCancel {
		cancel, err := rt.Cancel(ctx, item.ID, item.SourceJS, pluginrt.CancelInput{UpstreamTaskID: submit.UpstreamTaskID, Model: "public-model",
			UpstreamModel: fixture.UpstreamModel, Provider: provider, RouteConfig: fixture.RouteConfig}, exec)
		if err != nil || !cancel.Cancelled {
			t.Fatalf("cancel: %+v %v", cancel, err)
		}
	}
	if int(next.Load()) != len(fixture.MockResponses) {
		t.Errorf("got %d requests, want %d", next.Load(), len(fixture.MockResponses))
	}
}

func TestP1RunwareCostExceedsJavaScriptSafeInteger(t *testing.T) {
	builtins, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range builtins {
		if item.ID != "runware-image" {
			continue
		}
		item.FixtureJSON = strings.Replace(item.FixtureJSON, "0.014199", "9876543210.123456", 1)
		item.FixtureJSON = strings.Replace(item.FixtureJSON, "14199", "9876543210123456", 1)
		checkPluginLoopback(t, item)
		return
	}
	t.Fatal("runware-image bundle missing")
}
