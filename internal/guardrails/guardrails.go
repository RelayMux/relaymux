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
	EndpointID   string
	EndpointName string
	Allowed      bool
	Category     string
	Reason       string
	Shadow       bool // Rule-level shadow action logs without blocking even in global enforce mode.
	Source       string
}

// EvalContext supplies optional tier/model metadata for exemption checks.
type EvalContext struct {
	TierSlug  string
	ModelID   string
	RequestID string
}

// Hook defines the L4 Pre/Post content safety contract.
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
	if engine, ok := e.hook.(*Engine); ok {
		v, err := engine.pre(ctx, cfg, req)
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
	if engine, ok := e.hook.(*Engine); ok {
		v, err := engine.post(ctx, cfg, ec, resp)
		return e.apply("post", cfg, v, err)
	}
	v, err := e.hook.Post(ctx, resp)
	return e.apply("post", cfg, v, err)
}

// NewStreamGuard carries the keyword automaton state across deltas.
func (e *Evaluator) NewStreamGuard(_ context.Context, cfg domain.GuardrailsSettings, ec EvalContext) func(delta string) error {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff || isExempt(cfg, ec) {
		return nil
	}
	engine, ok := e.hook.(*Engine)
	if !ok {
		return nil
	}
	var index *compiledKeywordIndex
	state := 0
	return func(delta string) error {
		if delta == "" {
			return nil
		}
		latest := engine.index.Load()
		if index != latest {
			index, state = latest, 0
		}
		v, err := index.match(1, delta, &state)
		return e.apply("post_stream", cfg, v, err)
	}
}

// AuditStreamOutput submits completed SSE content to the optional external auditor.
func (e *Evaluator) AuditStreamOutput(cfg domain.GuardrailsSettings, ec EvalContext, text, toolArgs string) {
	if cfg.Mode == "" || cfg.Mode == domain.GuardrailsOff || isExempt(cfg, ec) ||
		len(cfg.EffectiveExternalEndpoints()) == 0 ||
		(cfg.ExternalStage != domain.GuardrailsPostAsync && cfg.ExternalStage != domain.GuardrailsPostSync) {
		return
	}
	if engine, ok := e.hook.(*Engine); ok {
		if toolArgs != "" {
			if len(text)+len(toolArgs)+1 > auditItemLimit {
				engine.audit.dropped.Add(1)
				return
			}
			text += "\n" + toolArgs
		}
		engine.enqueueAudit(cfg, ec, moderationInput{Text: text})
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
	details := []any{"stage", stage, "source", v.Source}
	if v.Source == "keyword" {
		details = append(details, "category", v.Category, "reason", v.Reason)
	}
	if cfg.Mode == domain.GuardrailsShadow || v.Shadow {
		e.logger.Warn("guardrails shadow violation", details...)
		return nil
	}
	if cfg.Mode == domain.GuardrailsEnforce {
		e.logger.Warn("guardrails enforced block", details...)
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
