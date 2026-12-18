package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/plugins"
)

// GenerateOptions describes build-time plugin generation inputs from public vendor docs.
type GenerateOptions struct {
	ID       string
	Modality string
	SpecText string
}

// GeneratedPlugin contains the 3 artifacts emitted by adapter-cli generate.
type GeneratedPlugin struct {
	Manifest    pluginrt.Manifest
	SourceJS    string
	FixtureJSON string
}

var (
	reURL      = regexp.MustCompile(`https?://[a-zA-Z0-9._:/-]+`)
	rePostPath = regexp.MustCompile(`POST\s+(/[a-zA-Z0-9._/{}-]+)`)
	reGetPath  = regexp.MustCompile(`GET\s+(/[a-zA-Z0-9._/{}-]+)`)
)

// GenerateFromSpec parses public vendor API documentation and synthesizes a clean-room
// 5-hook Goja plugin, manifest, and Golden contract fixture.
func GenerateFromSpec(opts GenerateOptions) (GeneratedPlugin, error) {
	id := sanitizeSlug(opts.ID)
	if id == "" {
		return GeneratedPlugin{}, fmt.Errorf("valid plugin id is required")
	}
	lower := strings.ToLower(opts.SpecText)

	modality := domain.Modality(strings.ToLower(strings.TrimSpace(opts.Modality)))
	if modality == "" {
		switch {
		case strings.Contains(lower, "video") || strings.Contains(lower, "text2video") || strings.Contains(lower, "mp4"):
			modality = domain.ModalityVideo
		case strings.Contains(lower, "audio") || strings.Contains(lower, "speech") || strings.Contains(lower, "transcri"):
			modality = domain.ModalityAudio
		default:
			modality = domain.ModalityImage
		}
	}

	async := modality == domain.ModalityVideo || strings.Contains(lower, "async") || strings.Contains(lower, "poll")
	baseURL := "https://api." + id + ".example.test"
	if m := reURL.FindString(opts.SpecText); m != "" {
		baseURL = strings.TrimRight(m, "/")
	}

	submitPath := "/v1/generations"
	if m := rePostPath.FindStringSubmatch(opts.SpecText); len(m) > 1 {
		submitPath = m[1]
	}
	pollPath := submitPath + "/{id}"
	if m := reGetPath.FindStringSubmatch(opts.SpecText); len(m) > 1 {
		pollPath = m[1]
	}

	authScheme := "Bearer"
	if strings.Contains(lower, "authorization: key") {
		authScheme = "Key"
	}

	endpoint := "/v1/images/generations"
	usageKey := "images"
	contentType := "image/png"
	if modality == domain.ModalityVideo {
		endpoint = "/v1/videos"
		usageKey = "seconds"
		contentType = "video/mp4"
	} else if modality == domain.ModalityAudio {
		endpoint = "/v1/audio/speech"
		usageKey = "characters"
		contentType = "audio/mpeg"
	}

	manifest := pluginrt.Manifest{
		ID:             id,
		Version:        "1.0.0",
		Modality:       modality,
		Endpoints:      []string{endpoint},
		Async:          async,
		PollIntervalMs: 3000,
		TimeoutSec:     600,
	}

	sourceJS := renderPluginJS(manifest, submitPath, pollPath, authScheme, contentType, usageKey)
	fixture := buildGoldenFixture(manifest, baseURL, submitPath, pollPath, contentType, usageKey)
	fixBytes, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		return GeneratedPlugin{}, err
	}
	return GeneratedPlugin{
		Manifest:    manifest,
		SourceJS:    sourceJS,
		FixtureJSON: string(fixBytes) + "\n",
	}, nil
}

// WriteGeneratedPlugin writes plugin.js, manifest.json, and contract_test.json into outDir.
func WriteGeneratedPlugin(outDir string, gen GeneratedPlugin) error {
	if err := os.MkdirAll(outDir, 0o750); err != nil {
		return err
	}
	manBytes, err := json.MarshalIndent(gen.Manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "manifest.json"), append(manBytes, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "plugin.js"), []byte(gen.SourceJS), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "contract_test.json"), []byte(gen.FixtureJSON), 0o644)
}

// VerifyPluginDir executes a plugin directory inside the real internal/pluginrt Goja sandbox.
func VerifyPluginDir(ctx context.Context, dir string) (pluginrt.ContractReport, error) {
	srcBytes, err := os.ReadFile(filepath.Join(dir, "plugin.js"))
	if err != nil {
		return pluginrt.ContractReport{}, fmt.Errorf("read plugin.js: %w", err)
	}
	manBytes, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return pluginrt.ContractReport{}, fmt.Errorf("read manifest.json: %w", err)
	}
	fixBytes, err := os.ReadFile(filepath.Join(dir, "contract_test.json"))
	if err != nil {
		return pluginrt.ContractReport{}, fmt.Errorf("read contract_test.json: %w", err)
	}

	var expectedManifest pluginrt.Manifest
	if err := json.Unmarshal(manBytes, &expectedManifest); err != nil {
		return pluginrt.ContractReport{}, fmt.Errorf("parse manifest.json: %w", err)
	}
	var fixture pluginrt.ContractFixture
	if err := json.Unmarshal(fixBytes, &fixture); err != nil {
		return pluginrt.ContractReport{}, fmt.Errorf("parse contract_test.json: %w", err)
	}

	rt := pluginrt.NewRuntime(egress.NewPool(egress.Options{}))
	report := rt.VerifyContract(ctx, expectedManifest.ID, plugins.AssembleSource(string(srcBytes)), fixture)
	if report.Passed && (report.Manifest.ID != expectedManifest.ID || report.Manifest.Version != expectedManifest.Version || report.Manifest.Modality != expectedManifest.Modality) {
		report.Passed = false
		report.Errors = append(report.Errors, "manifest.json does not match plugin manifest() hook")
	}
	return report, nil
}

func renderPluginJS(m pluginrt.Manifest, submitPath, pollPath, authScheme, contentType, usageKey string) string {
	epJSON, _ := json.Marshal(m.Endpoints)
	pollTemplate := strings.ReplaceAll(pollPath, "{id}", `" + ctx.upstream_task_id + "`)
	pollTemplate = strings.ReplaceAll(pollTemplate, "{task_id}", `" + ctx.upstream_task_id + "`)

	if m.Async {
		return fmt.Sprintf(`function manifest() {
  return {
    id: %q,
    version: %q,
    modality: %q,
    endpoints: %s,
    async: true,
    poll_interval_ms: %d,
    timeout_sec: %d
  };
}

function submit(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var req = ctx.request || {};
  var resp = host.http.request({
    method: "POST",
    url: base + %q,
    headers: {
      "Authorization": %q + " " + (ctx.provider.api_key || ""),
      "Content-Type": "application/json"
    },
    body: JSON.stringify({ model: ctx.upstream_model, prompt: req.prompt || "", duration: req.duration || 5 })
  });
  if (resp.status < 200 || resp.status >= 300) {
    return { status: "failed", error_code: "upstream_http_" + resp.status, error_message: "submission failed" };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var taskId = parsed.id || parsed.task_id || parsed.request_id;
  if (!taskId) {
    return { status: "failed", error_code: "invalid_upstream_response", error_message: "missing task id" };
  }
  return { status: "in_progress", upstream_task_id: String(taskId), poll_after_ms: %d };
}

function poll(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var resp = host.http.request({
    method: "GET",
    url: base + "%s",
    headers: { "Authorization": %q + " " + (ctx.provider.api_key || "") }
  });
  if (resp.status < 200 || resp.status >= 300) {
    return { status: "failed", error_code: "upstream_poll_" + resp.status, error_message: "poll failed" };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var st = String(parsed.status || "").toLowerCase();
  if (st === "queued" || st === "in_progress" || st === "processing") {
    return { status: "in_progress", poll_after_ms: %d };
  }
  if (st !== "completed" && st !== "succeeded") {
    return { status: "failed", error_code: "upstream_task_failed", error_message: String(parsed.error || "task failed") };
  }
  var mediaUrl = parsed.output_url || (parsed.output && parsed.output.url) || "";
  var staged = host.media.stage({ url: mediaUrl, content_type: %q });
  return {
    status: "completed",
    result: { model: ctx.model, media: { asset_id: staged.asset_id, url: staged.url, content_type: staged.content_type } },
    usage: { %s: Number(parsed.duration || 5) }
  };
}

function cancel() {
  return { cancelled: true, message: "cancelled" };
}

function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var v = Number(raw[%q] || 1);
  return { %s: v > 0 ? Math.ceil(v) : 1 };
}

module.exports = { manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage };
`, m.ID, m.Version, m.Modality, string(epJSON), m.PollIntervalMs, m.TimeoutSec,
			submitPath, authScheme, m.PollIntervalMs, pollTemplate, authScheme, m.PollIntervalMs, contentType, usageKey, usageKey, usageKey)
	}

	return fmt.Sprintf(`function manifest() {
  return {
    id: %q,
    version: %q,
    modality: %q,
    endpoints: %s,
    async: false,
    poll_interval_ms: %d,
    timeout_sec: %d
  };
}

function submit(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var req = ctx.request || {};
  var resp = host.http.request({
    method: "POST",
    url: base + %q,
    headers: {
      "Authorization": %q + " " + (ctx.provider.api_key || ""),
      "Content-Type": "application/json"
    },
    body: JSON.stringify({ model: ctx.upstream_model, prompt: req.prompt || req.input || "" })
  });
  if (resp.status < 200 || resp.status >= 300) {
    return { status: "failed", error_code: "upstream_http_" + resp.status, error_message: "generation failed" };
  }
  var parsed = JSON.parse(resp.body || "{}");
  var staged = host.media.stage({ url: parsed.output_url || "", content_type: %q });
  return {
    status: "completed",
    result: { model: ctx.model, data: [{ asset_id: staged.asset_id, url: staged.url, content_type: staged.content_type }] },
    usage: { %s: 1 }
  };
}

function poll() { return { status: "completed" }; }
function cancel() { return { cancelled: true, message: "sync adapter" }; }
function normalizeUsage(ctx) {
  var raw = (ctx && ctx.raw_usage) || {};
  var v = Number(raw[%q] || 1);
  return { %s: v > 0 ? Math.ceil(v) : 1 };
}

module.exports = { manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage };
`, m.ID, m.Version, m.Modality, string(epJSON), m.PollIntervalMs, m.TimeoutSec,
		submitPath, authScheme, contentType, usageKey, usageKey, usageKey)
}

func buildGoldenFixture(m pluginrt.Manifest, baseURL, submitPath, pollPath, contentType, usageKey string) pluginrt.ContractFixture {
	mocks := []pluginrt.MockHTTPResponse{}
	if m.Async {
		pollURL := strings.ReplaceAll(strings.ReplaceAll(pollPath, "{id}", "job_101"), "{task_id}", "job_101")
		mocks = append(mocks,
			pluginrt.MockHTTPResponse{
				Method:      "POST",
				URLContains: submitPath,
				Status:      200,
				Headers:     map[string]string{"content-type": "application/json"},
				Body:        `{"id":"job_101","status":"queued"}`,
			},
			pluginrt.MockHTTPResponse{
				Method:      "GET",
				URLContains: pollURL,
				Status:      200,
				Headers:     map[string]string{"content-type": "application/json"},
				Body:        fmt.Sprintf(`{"id":"job_101","status":"completed","duration":5,"output_url":"%s/raw/out.bin"}`, baseURL),
			},
		)
	} else {
		mocks = append(mocks, pluginrt.MockHTTPResponse{
			Method:      "POST",
			URLContains: submitPath,
			Status:      200,
			Headers:     map[string]string{"content-type": "application/json"},
			Body:        fmt.Sprintf(`{"output_url":"%s/raw/out.bin","content_type":%q}`, baseURL, contentType),
		})
	}
	return pluginrt.ContractFixture{
		ProviderBaseURL:  baseURL,
		ProviderAPIKey:   "sk-generated-secret",
		UpstreamModel:    m.ID + "-v1",
		Endpoint:         m.Endpoints[0],
		Request:          map[string]any{"prompt": "golden test sample", "duration": 5},
		MockResponses:    mocks,
		ExpectedStatus:   "completed",
		ExpectedUsageKey: usageKey,
		TestCancel:       true,
	}
}

func sanitizeSlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == '_' || r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
