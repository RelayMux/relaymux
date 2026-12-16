package guardrails

import (
	"context"
	"log/slog"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

// Verdict is returned by a Pre or Post content safety hook.
type Verdict struct {
	Allowed  bool
	Category string
	Reason   string
}

// Hook defines the L4 Pre/Post content safety contract.
// Concrete keyword/external engines are implemented in M3; M2 wires the hook interface and noop default.
type Hook interface {
	Pre(ctx context.Context, req protocol.CanonicalRequest) (Verdict, error)
	Post(ctx context.Context, resp protocol.CanonicalResponse) (Verdict, error)
}

// NoopHook allows all requests and responses with zero overhead.
type NoopHook struct{}

func (NoopHook) Pre(context.Context, protocol.CanonicalRequest) (Verdict, error) {
	return Verdict{Allowed: true}, nil
}

func (NoopHook) Post(context.Context, protocol.CanonicalResponse) (Verdict, error) {
	return Verdict{Allowed: true}, nil
}

// Evaluator applies mode (off/shadow/enforce) and failure policy (fail_open/fail_closed) to a Hook.
type Evaluator struct {
	hook   Hook
	logger *slog.Logger
}

func NewEvaluator(hook Hook, logger *slog.Logger) *Evaluator {
	if hook == nil {
		hook = NoopHook{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Evaluator{hook: hook, logger: logger}
}

func (e *Evaluator) CheckPre(ctx context.Context, cfg domain.GuardrailsSettings, req protocol.CanonicalRequest) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff {
		return nil
	}
	v, err := e.hook.Pre(ctx, req)
	return e.apply("pre", cfg, v, err)
}

func (e *Evaluator) CheckPost(ctx context.Context, cfg domain.GuardrailsSettings, resp protocol.CanonicalResponse) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff {
		return nil
	}
	v, err := e.hook.Post(ctx, resp)
	return e.apply("post", cfg, v, err)
}

func (e *Evaluator) apply(stage string, cfg domain.GuardrailsSettings, v Verdict, err error) error {
	if err != nil {
		e.logger.Warn("guardrails hook error", "stage", stage, "mode", cfg.Mode, "policy", cfg.FailurePolicy, "error", err)
		if cfg.Mode == domain.GuardrailsEnforce && cfg.FailurePolicy == domain.GuardrailsFailClosed {
			return domain.ErrContentBlocked
		}
		return nil
	}
	if v.Allowed {
		return nil
	}
	if cfg.Mode == domain.GuardrailsShadow {
		e.logger.Warn("guardrails shadow violation", "stage", stage, "category", v.Category, "reason", v.Reason)
		return nil
	}
	if cfg.Mode == domain.GuardrailsEnforce {
		e.logger.Warn("guardrails enforced block", "stage", stage, "category", v.Category, "reason", v.Reason)
		return domain.ErrContentBlocked
	}
	return nil
}
