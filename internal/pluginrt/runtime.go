package pluginrt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/dop251/goja"
)

const defaultHookTimeout = 5 * time.Second

// Runtime executes multimodal adapter plugins inside isolated, CPU-bounded Goja sandboxes.
type Runtime struct {
	egress      *egress.Pool
	hookTimeout time.Duration

	mu       sync.RWMutex
	programs map[string]*goja.Program
}

// Option configures the Goja plugin runtime.
type Option func(*Runtime)

// WithHookTimeout overrides the default 5-second hard CPU interrupt timeout per hook.
func WithHookTimeout(d time.Duration) Option {
	return func(r *Runtime) {
		if d > 0 {
			r.hookTimeout = d
		}
	}
}

// NewRuntime creates a Goja plugin runtime wired to internal/egress.
func NewRuntime(pool *egress.Pool, opts ...Option) *Runtime {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	rt := &Runtime{
		egress:      pool,
		hookTimeout: defaultHookTimeout,
		programs:    make(map[string]*goja.Program),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(rt)
		}
	}
	return rt
}

// Compile caches compiled Goja bytecode keyed by source SHA-256.
func (r *Runtime) Compile(id, sourceJS string) (*goja.Program, string, error) {
	sum := sha256.Sum256([]byte(sourceJS))
	hashHex := hex.EncodeToString(sum[:])

	r.mu.RLock()
	if prog, ok := r.programs[hashHex]; ok {
		r.mu.RUnlock()
		return prog, hashHex, nil
	}
	r.mu.RUnlock()

	wrapped := "(function(module, exports){\n" + sourceJS + "\n;return module.exports;\n})"
	prog, err := goja.Compile(id+".js", wrapped, false)
	if err != nil {
		return nil, hashHex, fmt.Errorf("%w: compile plugin %q: %v", domain.ErrPluginError, id, err)
	}

	r.mu.Lock()
	if len(r.programs) >= 256 {
		r.programs = make(map[string]*goja.Program)
	}
	r.programs[hashHex] = prog
	r.mu.Unlock()
	return prog, hashHex, nil
}

// Manifest invokes the pure manifest() hook (with no network or media host calls permitted).
func (r *Runtime) Manifest(ctx context.Context, pluginID, sourceJS string) (Manifest, error) {
	raw, err := r.callHook(ctx, pluginID, sourceJS, "manifest", nil, ExecutionContext{})
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := remarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: invalid manifest output: %v", domain.ErrPluginError, err)
	}
	if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Version) == "" || m.Modality == "" {
		return Manifest{}, fmt.Errorf("%w: manifest must specify id, version, and modality", domain.ErrPluginError)
	}
	if m.PollIntervalMs <= 0 {
		m.PollIntervalMs = 2000
	}
	if m.TimeoutSec <= 0 {
		m.TimeoutSec = 600
	}
	if m.LongSubmit && !m.Async {
		return Manifest{}, fmt.Errorf("%w: long_submit requires an async manifest", domain.ErrPluginError)
	}
	fields, _ := raw.(map[string]any)
	_, explicitBudget := fields["submit_timeout_sec"]
	longSubmit := m.LongSubmit || len(m.LongSubmitEndpoints) > 0
	if explicitBudget || longSubmit {
		if m.SubmitTimeoutSec <= 0 || m.SubmitTimeoutSec > min(m.TimeoutSec, maxSubmitTimeoutSec) ||
			(longSubmit && m.SubmitTimeoutSec == m.TimeoutSec) {
			return Manifest{}, fmt.Errorf("%w: invalid submit timeout", domain.ErrPluginError)
		}
	} else {
		m.SubmitTimeoutSec = legacyImageSubmitBudget(pluginID, m)
	}
	for _, endpoint := range m.LongSubmitEndpoints {
		if endpoint == "" || !slices.Contains(m.Endpoints, endpoint) {
			return Manifest{}, fmt.Errorf("%w: long submit endpoint missing from manifest", domain.ErrPluginError)
		}
	}
	return m, nil
}

// Submit invokes plugin.submit(ctx) and validates output against upstream leakage.
func (r *Runtime) Submit(ctx context.Context, pluginID, sourceJS string, in SubmitInput, execCtx ExecutionContext) (SubmitResult, error) {
	execCtx.Provider = in.Provider
	raw, err := r.callHook(ctx, pluginID, sourceJS, "submit", in, execCtx)
	if err != nil {
		return SubmitResult{}, err
	}
	var out SubmitResult
	if err := remarshal(raw, &out); err != nil {
		return SubmitResult{}, fmt.Errorf("%w: invalid submit output: %v", domain.ErrPluginError, err)
	}
	switch out.Status {
	case "completed", "in_progress", "failed":
	default:
		return SubmitResult{}, fmt.Errorf("%w: submit returned invalid status %q", domain.ErrPluginError, out.Status)
	}
	if err := ValidateNoUpstreamLeak(out.Result, in.Provider); err != nil {
		return SubmitResult{}, err
	}
	out.ErrorMessage = egress.ScrubCredentials(out.ErrorMessage, in.Provider.APIKey)
	return out, nil
}

// Poll invokes plugin.poll(ctx) and validates output against upstream leakage.
func (r *Runtime) Poll(ctx context.Context, pluginID, sourceJS string, in PollInput, execCtx ExecutionContext) (PollResult, error) {
	execCtx.Provider = in.Provider
	raw, err := r.callHook(ctx, pluginID, sourceJS, "poll", in, execCtx)
	if err != nil {
		return PollResult{}, err
	}
	var out PollResult
	if err := remarshal(raw, &out); err != nil {
		return PollResult{}, fmt.Errorf("%w: invalid poll output: %v", domain.ErrPluginError, err)
	}
	switch out.Status {
	case "in_progress", "completed", "failed":
	default:
		return PollResult{}, fmt.Errorf("%w: poll returned invalid status %q", domain.ErrPluginError, out.Status)
	}
	if err := ValidateNoUpstreamLeak(out.Result, in.Provider); err != nil {
		return PollResult{}, err
	}
	out.ErrorMessage = egress.ScrubCredentials(out.ErrorMessage, in.Provider.APIKey)
	return out, nil
}

// Cancel invokes plugin.cancel(ctx).
func (r *Runtime) Cancel(ctx context.Context, pluginID, sourceJS string, in CancelInput, execCtx ExecutionContext) (CancelResult, error) {
	execCtx.Provider = in.Provider
	raw, err := r.callHook(ctx, pluginID, sourceJS, "cancel", in, execCtx)
	if err != nil {
		return CancelResult{}, err
	}
	var out CancelResult
	if err := remarshal(raw, &out); err != nil {
		return CancelResult{}, fmt.Errorf("%w: invalid cancel output: %v", domain.ErrPluginError, err)
	}
	out.Message = egress.ScrubCredentials(out.Message, in.Provider.APIKey)
	return out, nil
}

// NormalizeUsage invokes the pure normalizeUsage(ctx) hook and converts values to exact int64 counts.
func (r *Runtime) NormalizeUsage(ctx context.Context, pluginID, sourceJS string, in UsageInput) (NormalizedUsage, error) {
	raw, err := r.callHook(ctx, pluginID, sourceJS, "normalizeUsage", in, ExecutionContext{})
	if err != nil {
		return nil, err
	}
	out := NormalizedUsage{}
	m, ok := raw.(map[string]any)
	if !ok {
		return out, nil
	}
	for k, v := range m {
		switch n := v.(type) {
		case int64:
			if n >= 0 {
				out[k] = n
			}
		case float64:
			if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n < float64(math.MaxInt64) {
				out[k] = int64(math.Ceil(n))
			}
		case string:
			if i, err := strconv.ParseInt(n, 10, 64); err == nil && i >= 0 {
				out[k] = i
			}
		case json.Number:
			if i, err := n.Int64(); err == nil && i >= 0 {
				out[k] = i
			}
		}
	}
	return out, nil
}

// VerifyContract runs a plugin through all 5 hooks inside the real Goja sandbox using mock HTTP & media fixtures.
func (r *Runtime) VerifyContract(ctx context.Context, pluginID, sourceJS string, fixture ContractFixture) ContractReport {
	report := ContractReport{Checks: []string{}}
	fail := func(msg string) ContractReport {
		report.Passed = false
		report.Errors = append(report.Errors, msg)
		return report
	}

	manifest, err := r.Manifest(ctx, pluginID, sourceJS)
	if err != nil {
		return fail("manifest hook failed: " + err.Error())
	}
	report.Manifest = manifest
	report.Checks = append(report.Checks, "manifest:ok")

	var mediaAuthSeen string
	var (
		mu        sync.Mutex
		mockIdx   int
		stagedCnt int
	)
	httpExec := func(_ context.Context, req HTTPRequestInput, _ egress.RequestOptions) (HTTPResponseOutput, error) {
		mu.Lock()
		defer mu.Unlock()
		for i := mockIdx; i < len(fixture.MockResponses); i++ {
			cand := fixture.MockResponses[i]
			if cand.Method != "" && !strings.EqualFold(cand.Method, req.Method) {
				continue
			}
			if cand.URLContains != "" && !strings.Contains(req.URL, cand.URLContains) {
				continue
			}
			mockIdx = i + 1
			if req.Multipart != nil {
				if err := ValidateMultipart(req.Multipart); err != nil {
					return HTTPResponseOutput{}, err
				}
			}
			if cand.ExpectedMultipart != nil && !reflect.DeepEqual(cand.ExpectedMultipart, req.Multipart) {
				return HTTPResponseOutput{}, fmt.Errorf("contract multipart mismatch")
			}
			for key, value := range cand.ExpectedHeaders {
				if req.Headers[key] != value {
					return HTTPResponseOutput{}, fmt.Errorf("contract request header mismatch for %s", key)
				}
			}
			if req.PreserveJSONNumbers && cand.Status >= 200 && cand.Status < 300 {
				body, err := jsonNumbersAsStrings([]byte(cand.Body))
				if err != nil {
					return HTTPResponseOutput{}, err
				}
				cand.Body = string(body)
			}
			return HTTPResponseOutput{
				Status:     cand.Status,
				Headers:    cand.Headers,
				Body:       cand.Body,
				BodyBase64: cand.BodyBase64,
			}, nil
		}
		return HTTPResponseOutput{}, fmt.Errorf("no matching mock HTTP response for %s %s", req.Method, req.URL)
	}
	stager := func(ctx context.Context, input StageMediaInput, opts egress.RequestOptions) (StageMediaOutput, error) {
		stage := media.StageURLRequest{SourceURL: input.URL, PostJSON: input.PostJSON}
		if err := ConfigureMediaAuth(&stage, input.Provider, input.AuthMode, input.AuthHeaderName); err != nil {
			return StageMediaOutput{}, err
		}
		if input.AuthMode != "" && input.AuthMode != "none" {
			mediaAuthSeen = input.AuthMode
		}
		if input.PostJSON != "" {
			headers := map[string]string{}
			if stage.AuthHeaderName != "" {
				headers[stage.AuthHeaderName] = stage.AuthHeader
			}
			resp, err := httpExec(ctx, HTTPRequestInput{Method: "POST", URL: input.URL, Body: input.PostJSON, Headers: headers}, opts)
			if err != nil || resp.Status < 200 || resp.Status >= 300 {
				return StageMediaOutput{}, fmt.Errorf("mock audio staging response failed")
			}
		}
		mu.Lock()
		stagedCnt++
		id := fmt.Sprintf("med_contract_%d", stagedCnt)
		mu.Unlock()
		ct := input.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		return StageMediaOutput{
			AssetID:     id,
			URL:         fmt.Sprintf("/v1/media/%s?exp=4102444800&sig=contracttest", id),
			ContentType: ct,
			SizeBytes:   128,
			SHA256:      cryptoSHA256Hex(id),
		}, nil
	}

	provider := ProviderConfig{
		BaseURL: fixture.ProviderBaseURL,
		APIKey:  fixture.ProviderAPIKey,
	}
	if provider.BaseURL == "" {
		provider.BaseURL = "https://api.mock-vendor.test"
	}
	if provider.APIKey == "" {
		provider.APIKey = "sk-contract-test-secret"
	}
	execCtx := ExecutionContext{
		Provider: provider, HTTPExec: httpExec, MediaStager: stager,
		IOTimeout: time.Duration(manifest.SubmitTimeoutSec) * time.Second,
	}

	if err := r.verifyContractValidate(ctx, pluginID, sourceJS, fixture, &report); err != nil {
		return fail(err.Error())
	}

	subRes, err := r.Submit(ctx, pluginID, sourceJS, SubmitInput{
		Request:       fixture.Request,
		Model:         pluginID + "-model",
		UpstreamModel: fixture.UpstreamModel,
		Endpoint:      fixture.Endpoint,
		Provider:      provider,
		RouteConfig:   fixture.RouteConfig,
	}, execCtx)
	if err != nil {
		return fail("submit hook failed: " + err.Error())
	}
	report.SubmitStatus = subRes.Status
	report.Checks = append(report.Checks, "submit:"+subRes.Status)

	finalStatus := subRes.Status
	finalResult := subRes.Result
	finalUsageRaw := subRes.Usage
	pending := subRes.PendingMedia

	if subRes.Status == "in_progress" {
		for attempt := 1; attempt <= 5; attempt++ {
			pollRes, err := r.Poll(ctx, pluginID, sourceJS, PollInput{
				UpstreamTaskID: subRes.UpstreamTaskID,
				Model:          pluginID + "-model",
				UpstreamModel:  fixture.UpstreamModel,
				Endpoint:       fixture.Endpoint,
				Provider:       provider,
				RouteConfig:    fixture.RouteConfig,
				Attempts:       attempt,
			}, execCtx)
			if err != nil {
				return fail("poll hook failed: " + err.Error())
			}
			report.PollStatus = pollRes.Status
			finalStatus = pollRes.Status
			if pollRes.Status != "in_progress" {
				finalResult = pollRes.Result
				finalUsageRaw = pollRes.Usage
				pending = pollRes.PendingMedia
				break
			}
		}
		report.Checks = append(report.Checks, "poll:"+finalStatus)
	}

	for _, pm := range pending {
		staged, err := stager(ctx, StageMediaInput{URL: pm.URL, ContentType: pm.ContentType, FilenameHint: pm.FilenameHint, AuthMode: pm.AuthMode, AuthHeaderName: pm.AuthHeaderName, Provider: provider}, execCtx.EgressOpts)
		if err != nil {
			return fail("pending media staging failed: " + err.Error())
		}
		if finalResult == nil {
			finalResult = map[string]any{}
		}
		if err := AddPendingAsset(finalResult, pm, staged); err != nil {
			return fail("pending media projection failed: " + err.Error())
		}
	}
	if err := ValidateNoUpstreamLeak(finalResult, provider); err != nil {
		return fail("pending media firewall failed: " + err.Error())
	}

	if fixture.ExpectedStatus != "" && finalStatus != fixture.ExpectedStatus {
		return fail(fmt.Sprintf("expected final status %q, got %q", fixture.ExpectedStatus, finalStatus))
	}

	usage, err := r.NormalizeUsage(ctx, pluginID, sourceJS, UsageInput{
		RawUsage: finalUsageRaw,
		Request:  fixture.Request,
		Result:   finalResult,
		Modality: manifest.Modality,
	})
	if err != nil {
		return fail("normalizeUsage hook failed: " + err.Error())
	}
	report.Usage = usage
	for key, quantity := range fixture.ExpectedUsage {
		if usage[key] != quantity {
			return fail(fmt.Sprintf("unexpected normalized usage for %s", key))
		}
	}
	if fixture.ExpectedMediaAuth != "" && fixture.ExpectedMediaAuth != mediaAuthSeen {
		return fail("expected authenticated media staging")
	}
	if fixture.ExpectedUsageKey != "" && usage[fixture.ExpectedUsageKey] <= 0 {
		return fail(fmt.Sprintf("expected positive normalized usage key %q, got %+v", fixture.ExpectedUsageKey, usage))
	}
	report.Checks = append(report.Checks, "normalizeUsage:ok")

	if fixture.TestCancel {
		cancelRes, err := r.Cancel(ctx, pluginID, sourceJS, CancelInput{
			UpstreamTaskID: subRes.UpstreamTaskID,
			Model:          pluginID + "-model",
			UpstreamModel:  fixture.UpstreamModel,
			Provider:       provider,
			RouteConfig:    fixture.RouteConfig,
		}, execCtx)
		if err != nil {
			return fail("cancel hook failed: " + err.Error())
		}
		if !cancelRes.Cancelled {
			return fail("cancel was not acknowledged")
		}
		report.CancelOK = cancelRes.Cancelled
		report.Checks = append(report.Checks, "cancel:ok")
	}

	report.StagedAssets = stagedCnt
	report.Passed = true
	return report
}

func (r *Runtime) callHook(
	ctx context.Context,
	pluginID string,
	sourceJS string,
	hookName string,
	arg any,
	execCtx ExecutionContext,
) (value any, hookErr error) {
	prog, _, err := r.Compile(pluginID, sourceJS)
	if err != nil {
		return nil, err
	}

	// Fresh Goja VM per invocation: zero cross-request state leaks, zero ambient OS/Node globals.
	vm := goja.New()
	vm.SetMaxCallStackSize(256)

	ioLimit := execCtx.IOTimeout
	if ioLimit <= 0 || ioLimit > maxSubmitTimeoutSec*time.Second {
		ioLimit = defaultIOTimeout
	}
	ioCtx, cancel := context.WithTimeout(ctx, ioLimit)
	defer cancel()
	defer func() {
		if err := ioCtx.Err(); err != nil {
			value, hookErr = nil, errors.Join(hookErr, err)
		}
	}()
	stopInterrupt := context.AfterFunc(ioCtx, func() {
		vm.Interrupt("plugin hook deadline exceeded")
	})
	defer stopInterrupt()
	budget := hookBudget{vm: vm, remaining: r.hookTimeout}
	budget.resume()
	defer budget.pause()

	if err := r.bindHost(vm, ioCtx, &budget, hookName, observeHTTP(execCtx, r.egress)); err != nil {
		return nil, err
	}

	fnVal, err := vm.RunProgram(prog)
	if err != nil {
		return nil, classifyGojaError(err, execCtx.Provider)
	}
	loader, ok := goja.AssertFunction(fnVal)
	if !ok {
		return nil, fmt.Errorf("%w: plugin wrapper did not produce a function", domain.ErrPluginError)
	}

	modObj := vm.NewObject()
	exportsObj := vm.NewObject()
	_ = modObj.Set("exports", exportsObj)

	exportedVal, err := loader(goja.Undefined(), modObj, exportsObj)
	if err != nil {
		return nil, classifyGojaError(err, execCtx.Provider)
	}

	var hookVal goja.Value
	if obj := exportedVal.ToObject(vm); obj != nil {
		hookVal = obj.Get(hookName)
	}
	if hookVal == nil || goja.IsUndefined(hookVal) || goja.IsNull(hookVal) {
		hookVal = vm.Get(hookName)
	}
	hookFn, ok := goja.AssertFunction(hookVal)
	if !ok {
		return nil, fmt.Errorf("%w: %w: plugin %q missing required hook %q", domain.ErrPluginError, errMissingHook, pluginID, hookName)
	}

	var callArgs []goja.Value
	if arg != nil {
		// Round-trip through JSON so Goja receives plain JS objects matching JSON tags.
		rawArg, err := json.Marshal(arg)
		if err != nil {
			return nil, err
		}
		var plain any
		if err := json.Unmarshal(rawArg, &plain); err != nil {
			return nil, err
		}
		callArgs = append(callArgs, vm.ToValue(plain))
	}

	resVal, err := hookFn(goja.Undefined(), callArgs...)
	if err != nil {
		return nil, classifyGojaError(err, execCtx.Provider)
	}
	if resVal == nil || goja.IsUndefined(resVal) || goja.IsNull(resVal) {
		return nil, nil
	}
	return resVal.Export(), nil
}

func toPlainJSValue(vm *goja.Runtime, v any) goja.Value {
	b, err := json.Marshal(v)
	if err != nil {
		return vm.ToValue(v)
	}
	var m any
	if err := json.Unmarshal(b, &m); err != nil {
		return vm.ToValue(v)
	}
	return vm.ToValue(m)
}

func remarshal(src any, dst any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func classifyGojaError(err error, provider ProviderConfig) error {
	if err == nil {
		return nil
	}
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		return fmt.Errorf("%w: %s", domain.ErrPluginError, interrupted.String())
	}
	var blocked *egress.BlockedError
	if errors.As(err, &blocked) {
		return blocked
	}
	var stageErr *media.StageError
	if errors.As(err, &stageErr) {
		return stageErr
	}
	if errors.Is(err, domain.ErrMediaUnavailable) {
		return domain.ErrMediaUnavailable
	}
	msg := egress.ScrubCredentials(err.Error(), provider.APIKey)
	return fmt.Errorf("%w: %s", domain.ErrPluginError, msg)
}
