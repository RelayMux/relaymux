package pluginrt

import (
	"context"
	"slices"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

// Manifest is returned by a plugin's manifest() hook.
type Manifest struct {
	ID                  string          `json:"id"`
	Version             string          `json:"version"`
	Modality            domain.Modality `json:"modality"`
	Endpoints           []string        `json:"endpoints"`
	Async               bool            `json:"async"`
	PollIntervalMs      int             `json:"poll_interval_ms"`
	TimeoutSec          int             `json:"timeout_sec"`
	LongSubmitEndpoints []string        `json:"long_submit_endpoints,omitempty"`
	LongSubmit          bool            `json:"long_submit,omitempty"`
	SubmitTimeoutSec    int             `json:"submit_timeout_sec,omitempty"`
}

func (m Manifest) LongSubmitFor(endpoint string) bool {
	return m.LongSubmit || slices.Contains(m.LongSubmitEndpoints, endpoint)
}

// ProviderConfig is passed into plugin hooks; secrets are scrubbed from errors and output.
type ProviderConfig struct {
	BaseURL      string            `json:"base_url"`
	APIKey       string            `json:"api_key"`
	ExtraHeaders map[string]string `json:"extra_headers"`
}

// ValidateInput is passed to the optional pure plugin.validate(ctx) hook prior to admission.
// It intentionally excludes provider credentials and endpoint secrets.
type ValidateInput struct {
	Request       map[string]any `json:"request"`
	Model         string         `json:"model"`
	UpstreamModel string         `json:"upstream_model"`
	Endpoint      string         `json:"endpoint"`
	RouteConfig   map[string]any `json:"route_config"`
}

// ValidateResult is returned by plugin.validate(ctx).
type ValidateResult struct {
	Valid        bool   `json:"valid"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
}

// SubmitInput is passed to plugin.submit(ctx).
type SubmitInput struct {
	RequestID     string         `json:"request_id,omitempty"`
	Request       map[string]any `json:"request"`
	Model         string         `json:"model"`
	UpstreamModel string         `json:"upstream_model"`
	Endpoint      string         `json:"endpoint"`
	Provider      ProviderConfig `json:"provider"`
	RouteConfig   map[string]any `json:"route_config"`
}

// PendingMediaItem declares an upstream media artifact that Go should stream into white-label
// custody outside the 5-second Goja hook interrupt window (supporting same-origin provider bearer auth).
type PendingMediaItem struct {
	ResultKey      string         `json:"result_key"`
	URL            string         `json:"url"`
	ContentType    string         `json:"content_type,omitempty"`
	FilenameHint   string         `json:"filename_hint,omitempty"`
	AuthMode       string         `json:"auth_mode,omitempty"` // "" | "none" | "provider_bearer"
	MaxBytes       int64          `json:"max_bytes,omitempty"`
	ArrayMode      bool           `json:"array_mode,omitempty"`
	URLOnly        bool           `json:"url_only,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	AuthHeaderName string         `json:"auth_header_name,omitempty"`
}

// SubmitResult is returned by plugin.submit(ctx).
type SubmitResult struct {
	Status         string             `json:"status"` // completed | in_progress | failed
	UpstreamTaskID string             `json:"upstream_task_id,omitempty"`
	Result         map[string]any     `json:"result,omitempty"`
	PendingMedia   []PendingMediaItem `json:"pending_media,omitempty"`
	Usage          map[string]any     `json:"usage,omitempty"`
	ErrorCode      string             `json:"error_code,omitempty"`
	ErrorMessage   string             `json:"error_message,omitempty"`
	PollAfterMs    int                `json:"poll_after_ms,omitempty"`
}

// PollInput is passed to plugin.poll(ctx).
type PollInput struct {
	UpstreamTaskID string         `json:"upstream_task_id"`
	Model          string         `json:"model"`
	UpstreamModel  string         `json:"upstream_model"`
	Endpoint       string         `json:"endpoint"`
	Provider       ProviderConfig `json:"provider"`
	RouteConfig    map[string]any `json:"route_config"`
	Attempts       int            `json:"attempts"`
}

// PollResult is returned by plugin.poll(ctx).
type PollResult struct {
	Status       string             `json:"status"` // in_progress | completed | failed
	Result       map[string]any     `json:"result,omitempty"`
	PendingMedia []PendingMediaItem `json:"pending_media,omitempty"`
	Usage        map[string]any     `json:"usage,omitempty"`
	ErrorCode    string             `json:"error_code,omitempty"`
	ErrorMessage string             `json:"error_message,omitempty"`
	PollAfterMs  int                `json:"poll_after_ms,omitempty"`
}

// CancelInput is passed to plugin.cancel(ctx).
type CancelInput struct {
	UpstreamTaskID string         `json:"upstream_task_id"`
	Model          string         `json:"model"`
	UpstreamModel  string         `json:"upstream_model"`
	Provider       ProviderConfig `json:"provider"`
	RouteConfig    map[string]any `json:"route_config"`
}

// CancelResult is returned by plugin.cancel(ctx).
type CancelResult struct {
	Cancelled bool   `json:"cancelled"`
	Message   string `json:"message,omitempty"`
}

// UsageInput is passed to plugin.normalizeUsage(ctx).
type UsageInput struct {
	RawUsage map[string]any  `json:"raw_usage"`
	Request  map[string]any  `json:"request"`
	Result   map[string]any  `json:"result"`
	Modality domain.Modality `json:"modality"`
}

// NormalizedUsage maps pricing metric keys (e.g. "images", "seconds", "characters", "units") to exact int64 quantities.
type NormalizedUsage map[string]int64

// StageMediaInput is the payload passed from JS host.media.stage(opts).
type StageMediaInput struct {
	DataHex        string         `json:"data_hex,omitempty"`
	URL            string         `json:"url,omitempty"`
	DataBase64     string         `json:"data_base64,omitempty"`
	ContentType    string         `json:"content_type,omitempty"`
	FilenameHint   string         `json:"filename_hint,omitempty"`
	AuthMode       string         `json:"auth_mode,omitempty"`
	AuthHeaderName string         `json:"auth_header_name,omitempty"`
	PostJSON       string         `json:"post_json,omitempty"`
	Provider       ProviderConfig `json:"-"`
}

// StageMediaOutput is returned back to JS host.media.stage(opts) with strictly white-label paths.
type StageMediaOutput struct {
	AssetID     string `json:"asset_id"`
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
}

// HTTPRequestInput is the payload passed from JS host.http(req).
type MultipartFile struct {
	FieldName   string `json:"field_name"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	DataBase64  string `json:"data_base64"`
}

type MultipartInput struct {
	Fields map[string][]string `json:"fields"`
	Files  []MultipartFile     `json:"files"`
}

type HTTPRequestInput struct {
	Multipart           *MultipartInput   `json:"multipart,omitempty"`
	PreserveJSONNumbers bool              `json:"preserve_json_numbers,omitempty"`
	Method              string            `json:"method"`
	URL                 string            `json:"url"`
	Headers             map[string]string `json:"headers,omitempty"`
	Body                string            `json:"body,omitempty"`
	BodyBase64          string            `json:"body_base64,omitempty"`
	ContentType         string            `json:"content_type,omitempty"`
	TimeoutMs           int               `json:"timeout_ms,omitempty"`
}

// HTTPResponseOutput is returned to JS from host.http(req).
type HTTPResponseOutput struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	BodyBase64 string            `json:"body_base64,omitempty"`
}

// HTTPExecutor executes a host HTTP call (backed by internal/egress in production, mockable in contract tests).
type HTTPExecutor func(ctx context.Context, req HTTPRequestInput, egressOpts egress.RequestOptions) (HTTPResponseOutput, error)

// MediaStager stages upstream URL or base64 bytes into white-label custody.
type MediaStager func(ctx context.Context, input StageMediaInput, egressOpts egress.RequestOptions) (StageMediaOutput, error)

// ExecutionContext wires isolated egress & media custody into a single plugin hook execution.
type ExecutionContext struct {
	EgressOpts  egress.RequestOptions
	Provider    ProviderConfig
	HTTPExec    HTTPExecutor
	MediaStager MediaStager
	IOTimeout   time.Duration
	ObserveHTTP func(time.Duration)
}

// ContractFixture defines a Golden mock fixture for verifying a plugin's 5 hooks.
type ContractFixture struct {
	ProviderBaseURL   string             `json:"provider_base_url"`
	ProviderAPIKey    string             `json:"provider_api_key"`
	UpstreamModel     string             `json:"upstream_model"`
	Endpoint          string             `json:"endpoint"`
	RouteConfig       map[string]any     `json:"route_config,omitempty"`
	Request           map[string]any     `json:"request"`
	MockResponses     []MockHTTPResponse `json:"mock_responses"`
	ExpectedStatus    string             `json:"expected_status"`
	ExpectedUsageKey  string             `json:"expected_usage_key,omitempty"`
	ExpectedUsage     NormalizedUsage    `json:"expected_usage,omitempty"`
	ExpectedMediaAuth string             `json:"expected_media_auth,omitempty"`
	TestCancel        bool               `json:"test_cancel,omitempty"`
}

// MockHTTPResponse matches an outbound host.http request during contract verification.
type MockHTTPResponse struct {
	ExpectedMultipart *MultipartInput   `json:"expected_multipart,omitempty"`
	ExpectedHeaders   map[string]string `json:"expected_headers,omitempty"`
	Method            string            `json:"method,omitempty"`
	URLContains       string            `json:"url_contains"`
	Status            int               `json:"status"`
	Headers           map[string]string `json:"headers,omitempty"`
	Body              string            `json:"body,omitempty"`
	BodyBase64        string            `json:"body_base64,omitempty"`
}

// ContractReport summarizes a sandboxed plugin verification run.
type ContractReport struct {
	Passed       bool            `json:"passed"`
	Manifest     Manifest        `json:"manifest"`
	SubmitStatus string          `json:"submit_status"`
	PollStatus   string          `json:"poll_status,omitempty"`
	CancelOK     bool            `json:"cancel_ok,omitempty"`
	Usage        NormalizedUsage `json:"usage,omitempty"`
	StagedAssets int             `json:"staged_assets"`
	Checks       []string        `json:"checks"`
	Errors       []string        `json:"errors,omitempty"`
}
