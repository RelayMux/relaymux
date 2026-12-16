package guardrails

import (
	"context"
	"log/slog"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

// Verdict is returned by a Pre or Post content safety hook.
type Verdict struct {
	Allowed  bool
	Category string
	Reason   string
	Shadow   bool // Rule-level shadow action logs without blocking even in global enforce mode.
}

// EvalContext supplies optional tier/model metadata for exemption checks.
type EvalContext struct {
	TierSlug string
	ModelID  string
}

// Hook defines the L4 Pre/Post content safety contract.
type Hook interface {
	Pre(ctx context.Context, req protocol.CanonicalRequest) (Verdict, error)
	Post(ctx context.Context, resp protocol.CanonicalResponse) (Verdict, error)
}

// TextHook is an optional extension implemented by M3 Engine for config-aware & streaming evaluation.
type TextHook interface {
	Hook
	CheckText(ctx context.Context, stage string, cfg domain.GuardrailsSettings, text string, checkExternal bool) (Verdict, error)
}

// NoopHook allows all requests and responses with zero overhead.
type NoopHook struct{}

func (NoopHook) Pre(context.Context, protocol.CanonicalRequest) (Verdict, error) {
	return Verdict{Allowed: true}, nil
}

func (NoopHook) Post(context.Context, protocol.CanonicalResponse) (Verdict, error) {
	return Verdict{Allowed: true}, nil
}

// Evaluator applies mode (off/shadow/enforce), exemptions, and failure policy (fail_open/fail_closed) to a Hook.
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
	return e.CheckPreWithContext(ctx, cfg, EvalContext{ModelID: req.Model}, req)
}

func (e *Evaluator) CheckPreWithContext(ctx context.Context, cfg domain.GuardrailsSettings, ec EvalContext, req protocol.CanonicalRequest) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff || isExempt(cfg, ec) {
		return nil
	}
	if th, ok := e.hook.(TextHook); ok {
		v, err := th.CheckText(ctx, "pre", cfg, extractRequestText(req), true)
		return e.apply("pre", cfg, v, err)
	}
	v, err := e.hook.Pre(ctx, req)
	return e.apply("pre", cfg, v, err)
}

func (e *Evaluator) CheckPost(ctx context.Context, cfg domain.GuardrailsSettings, resp protocol.CanonicalResponse) error {
	return e.CheckPostWithContext(ctx, cfg, EvalContext{}, resp)
}

func (e *Evaluator) CheckPostWithContext(ctx context.Context, cfg domain.GuardrailsSettings, ec EvalContext, resp protocol.CanonicalResponse) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff || isExempt(cfg, ec) {
		return nil
	}
	if th, ok := e.hook.(TextHook); ok {
		v, err := th.CheckText(ctx, "post", cfg, extractResponseText(resp), true)
		return e.apply("post", cfg, v, err)
	}
	v, err := e.hook.Post(ctx, resp)
	return e.apply("post", cfg, v, err)
}

// NewStreamGuard returns a stateful SSE rolling-window Post delta inspector (nil if off or exempt).
func (e *Evaluator) NewStreamGuard(ctx context.Context, cfg domain.GuardrailsSettings, ec EvalContext) func(delta string) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff || isExempt(cfg, ec) {
		return nil
	}
	const (
		maxWindowRunes    = 2048
		externalStepChars = 256
	)
	var (
		window       strings.Builder
		sinceExtCall int
	)
	return func(delta string) error {
		if delta == "" {
			return nil
		}
		window.WriteString(delta)
		sinceExtCall += len(delta)
		text := window.String()
		if len(text) > maxWindowRunes*4 {
			runes := []rune(text)
			if len(runes) > maxWindowRunes {
				text = string(runes[len(runes)-maxWindowRunes:])
				window.Reset()
				window.WriteString(text)
			}
		}

		checkExt := cfg.ExternalURL != "" && sinceExtCall >= externalStepChars
		if checkExt {
			sinceExtCall = 0
		}

		if th, ok := e.hook.(TextHook); ok {
			v, err := th.CheckText(ctx, "post", cfg, text, checkExt)
			return e.apply("post_stream", cfg, v, err)
		}
		v, err := e.hook.Post(ctx, protocol.CanonicalResponse{
			Parts: []protocol.CanonicalPart{{Type: "text", Text: text}},
		})
		return e.apply("post_stream", cfg, v, err)
	}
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
	if cfg.Mode == domain.GuardrailsShadow || v.Shadow {
		e.logger.Warn("guardrails shadow violation", "stage", stage, "category", v.Category, "reason", v.Reason)
		return nil
	}
	if cfg.Mode == domain.GuardrailsEnforce {
		e.logger.Warn("guardrails enforced block", "stage", stage, "category", v.Category, "reason", v.Reason)
		return domain.ErrContentBlocked
	}
	return nil
}

func isExempt(cfg domain.GuardrailsSettings, ec EvalContext) bool {
	if tier := strings.TrimSpace(ec.TierSlug); tier != "" {
		for _, ex := range cfg.ExemptTiers {
			if strings.EqualFold(strings.TrimSpace(ex), tier) {
				return true
			}
		}
	}
	if model := strings.TrimSpace(ec.ModelID); model != "" {
		for _, ex := range cfg.ExemptModels {
			if strings.EqualFold(strings.TrimSpace(ex), model) {
				return true
			}
		}
	}
	return false
}
