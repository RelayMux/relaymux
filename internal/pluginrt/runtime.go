package pluginrt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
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
			if !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 {
				out[k] = int64(math.Ceil(n))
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
			return HTTPResponseOutput{
				Status:     cand.Status,
				Headers:    cand.Headers,
				Body:       cand.Body,
				BodyBase64: cand.BodyBase64,
			}, nil
		}
		return HTTPResponseOutput{}, fmt.Errorf("no matching mock HTTP response for %s %s", req.Method, req.URL)
	}
	stager := func(_ context.Context, input StageMediaInput, _ egress.RequestOptions) (StageMediaOutput, error) {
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
	execCtx := ExecutionContext{Provider: provider, HTTPExec: httpExec, MediaStager: stager}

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
				for _, pm := range pollRes.PendingMedia {
					staged, sErr := stager(ctx, StageMediaInput{
						URL:          pm.URL,
						ContentType:  pm.ContentType,
						FilenameHint: pm.FilenameHint,
						AuthMode:     pm.AuthMode,
					}, execCtx.EgressOpts)
					if sErr != nil {
						return fail("pending_media stage failed: " + sErr.Error())
					}
					if finalResult == nil {
						finalResult = map[string]any{}
					}
					key := strings.TrimSpace(pm.ResultKey)
					if key == "" {
						key = "media"
					}
					finalResult[key] = map[string]any{
						"asset_id":     staged.AssetID,
						"url":          staged.URL,
						"content_type": staged.ContentType,
						"size_bytes":   staged.SizeBytes,
					}
				}
				break
			}
		}
		report.Checks = append(report.Checks, "poll:"+finalStatus)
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
) (any, error) {
	prog, _, err := r.Compile(pluginID, sourceJS)
	if err != nil {
		return nil, err
	}

	// Fresh Goja VM per invocation: zero cross-request state leaks, zero ambient OS/Node globals.
	vm := goja.New()
	vm.SetMaxCallStackSize(256)

	hookCtx, cancel := context.WithTimeout(ctx, r.hookTimeout)
	defer cancel()

	// Hard CPU interrupt guard when hookTimeout expires or parent ctx cancels.
	stopInterrupt := context.AfterFunc(hookCtx, func() {
		vm.Interrupt("plugin hook cpu timeout exceeded")
	})
	defer stopInterrupt()

	if err := r.bindHost(vm, hookCtx, hookName, execCtx); err != nil {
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
		return nil, fmt.Errorf("%w: plugin %q missing required hook %q", domain.ErrPluginError, pluginID, hookName)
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

func (r *Runtime) bindHost(vm *goja.Runtime, ctx context.Context, hookName string, execCtx ExecutionContext) error {
	pureHook := hookName == "manifest" || hookName == "normalizeUsage"

	httpExec := execCtx.HTTPExec
	if httpExec == nil {
		httpExec = DefaultHTTPExecutor(r.egress)
	}
	egressOpts := execCtx.EgressOpts
	if execCtx.Provider.APIKey != "" {
		egressOpts.ExtraSecrets = append(egressOpts.ExtraSecrets, execCtx.Provider.APIKey)
	}

	doHTTP := func(call goja.FunctionCall) goja.Value {
		if pureHook {
			panic(vm.NewGoError(fmt.Errorf("%w: host.http is forbidden in pure hook %s", domain.ErrPluginError, hookName)))
		}
		if len(call.Arguments) < 1 {
			panic(vm.NewGoError(fmt.Errorf("%w: host.http requires request object", domain.ErrPluginError)))
		}
		var reqIn HTTPRequestInput
		if err := remarshal(call.Arguments[0].Export(), &reqIn); err != nil {
			panic(vm.NewGoError(fmt.Errorf("%w: invalid host.http arguments: %v", domain.ErrPluginError, err)))
		}
		resp, err := httpExec(ctx, reqIn, egressOpts)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return toPlainJSValue(vm, resp)
	}

	httpObj := vm.NewObject()
	_ = httpObj.Set("request", doHTTP)

	cryptoObj := vm.NewObject()
	_ = cryptoObj.Set("sha256Hex", func(s string) string { return cryptoSHA256Hex(s) })
	_ = cryptoObj.Set("hmacSha256Hex", func(key, data string) string { return cryptoHMACSHA256Hex(key, data) })
	_ = cryptoObj.Set("base64Encode", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })
	_ = cryptoObj.Set("base64Decode", func(s string) string {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return string(b)
	})
	_ = cryptoObj.Set("jwtHS256", func(secret string, header map[string]any, payload map[string]any) string {
		tok, err := cryptoJWTHS256(secret, header, payload)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return tok
	})

	mediaObj := vm.NewObject()
	_ = mediaObj.Set("stage", func(call goja.FunctionCall) goja.Value {
		if pureHook {
			panic(vm.NewGoError(fmt.Errorf("%w: host.media.stage is forbidden in pure hook %s", domain.ErrPluginError, hookName)))
		}
		if execCtx.MediaStager == nil {
			panic(vm.NewGoError(domain.ErrMediaUnavailable))
		}
		if len(call.Arguments) < 1 {
			panic(vm.NewGoError(fmt.Errorf("%w: host.media.stage requires options object", domain.ErrPluginError)))
		}
		var stageIn StageMediaInput
		if err := remarshal(call.Arguments[0].Export(), &stageIn); err != nil {
			panic(vm.NewGoError(fmt.Errorf("%w: invalid host.media.stage arguments", domain.ErrPluginError)))
		}
		staged, err := execCtx.MediaStager(ctx, stageIn, egressOpts)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return toPlainJSValue(vm, staged)
	})

	hostObj := vm.NewObject()
	_ = hostObj.Set("http", httpObj)
	_ = hostObj.Set("crypto", cryptoObj)
	_ = hostObj.Set("media", mediaObj)
	return vm.Set("host", hostObj)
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
	if errors.Is(err, domain.ErrMediaUnavailable) {
		return domain.ErrMediaUnavailable
	}
	msg := egress.ScrubCredentials(err.Error(), provider.APIKey)
	return fmt.Errorf("%w: %s", domain.ErrPluginError, msg)
}
