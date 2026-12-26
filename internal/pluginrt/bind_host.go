package pluginrt

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/dop251/goja"
)

func (r *Runtime) bindHost(vm *goja.Runtime, ctx context.Context, budget *hookBudget, hookName string, execCtx ExecutionContext) error {
	pureHook := hookName == "manifest" || hookName == "normalizeUsage" || hookName == "validate"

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
		if reqIn.TimeoutMs < 0 || reqIn.TimeoutMs > maxSubmitTimeoutSec*1000 {
			panic(vm.NewGoError(fmt.Errorf("%w: invalid host HTTP timeout", domain.ErrPluginError)))
		}
		ioCtx, resume := budget.hostIO(ctx, reqIn.TimeoutMs)
		resp, err := func() (HTTPResponseOutput, error) {
			defer resume()
			if err := ioCtx.Err(); err != nil {
				return HTTPResponseOutput{}, err
			}
			return httpExec(ioCtx, reqIn, egressOpts)
		}()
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
		stageIn.Provider = execCtx.Provider
		if stageIn.PostJSON != "" && hookName != "submit" {
			panic(vm.NewGoError(fmt.Errorf("%w: media POST is limited to submit", domain.ErrPluginError)))
		}
		ioCtx, resume := budget.hostIO(ctx, 0)
		staged, err := func() (StageMediaOutput, error) {
			defer resume()
			if err := ioCtx.Err(); err != nil {
				return StageMediaOutput{}, err
			}
			return execCtx.MediaStager(ioCtx, stageIn, egressOpts)
		}()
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
