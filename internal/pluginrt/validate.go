package pluginrt

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

var errMissingHook = errors.New("plugin hook missing")

// Validate invokes the optional pure plugin.validate(ctx) hook inside an isolated Goja VM
// with host.http and host.media.stage blocked. Plugins that do not export validate default to valid.
func (r *Runtime) Validate(ctx context.Context, pluginID, sourceJS string, in ValidateInput) (ValidateResult, error) {
	res, _, err := r.validateWithPresence(ctx, pluginID, sourceJS, in)
	return res, err
}

func (r *Runtime) validateWithPresence(ctx context.Context, pluginID, sourceJS string, in ValidateInput) (ValidateResult, bool, error) {
	raw, err := r.callHook(ctx, pluginID, sourceJS, "validate", in, ExecutionContext{})
	if err != nil {
		if errors.Is(err, errMissingHook) {
			return ValidateResult{Valid: true}, false, nil
		}
		return ValidateResult{}, true, err
	}
	res, err := parseValidateOutput(raw)
	return res, true, err
}

func parseValidateOutput(raw any) (ValidateResult, error) {
	if raw == nil {
		return ValidateResult{Valid: true}, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return ValidateResult{}, fmt.Errorf("%w: validate hook must return an object", domain.ErrPluginError)
	}
	if validVal, hasValid := obj["valid"]; hasValid {
		valid, ok := validVal.(bool)
		if !ok {
			return ValidateResult{}, fmt.Errorf("%w: validate hook field 'valid' must be boolean", domain.ErrPluginError)
		}
		if valid {
			return ValidateResult{Valid: true}, nil
		}
		return invalidValidateResult(obj), nil
	}
	if statusVal, hasStatus := obj["status"]; hasStatus {
		status, ok := statusVal.(string)
		if !ok {
			return ValidateResult{}, fmt.Errorf("%w: validate hook field 'status' must be string", domain.ErrPluginError)
		}
		switch strings.ToLower(strings.TrimSpace(status)) {
		case "failed", "invalid":
			return invalidValidateResult(obj), nil
		case "ok", "valid", "completed", "":
			return ValidateResult{Valid: true}, nil
		default:
			return ValidateResult{}, fmt.Errorf("%w: validate returned invalid status %q", domain.ErrPluginError, status)
		}
	}
	return ValidateResult{Valid: true}, nil
}

func invalidValidateResult(obj map[string]any) ValidateResult {
	code, _ := obj["error_code"].(string)
	code = strings.TrimSpace(code)
	if code == "" {
		code = "invalid_request"
	}
	msg, _ := obj["error_message"].(string)
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "invalid request payload"
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return ValidateResult{Valid: false, ErrorCode: code, ErrorMessage: msg}
}

func (r *Runtime) verifyContractValidate(ctx context.Context, pluginID, sourceJS string, fixture ContractFixture, report *ContractReport) error {
	valRes, present, err := r.validateWithPresence(ctx, pluginID, sourceJS, ValidateInput{
		Request:       fixture.Request,
		Model:         pluginID + "-model",
		UpstreamModel: fixture.UpstreamModel,
		Endpoint:      fixture.Endpoint,
		RouteConfig:   fixture.RouteConfig,
	})
	if err != nil {
		return fmt.Errorf("validate hook failed: %s", err.Error())
	}
	if !valRes.Valid {
		return fmt.Errorf("validate hook rejected contract fixture: %s: %s", valRes.ErrorCode, valRes.ErrorMessage)
	}
	if present {
		report.Checks = append(report.Checks, "validate:ok")
	} else {
		report.Checks = append(report.Checks, "validate:skipped")
	}
	return nil
}
