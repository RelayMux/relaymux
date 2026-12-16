package guardrails

import (
	"context"
	"errors"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

type fakeHook struct {
	preVerdict  Verdict
	preErr      error
	postVerdict Verdict
	postErr     error
	preCalls    int
	postCalls   int
}

func (f *fakeHook) Pre(context.Context, protocol.CanonicalRequest) (Verdict, error) {
	f.preCalls++
	return f.preVerdict, f.preErr
}

func (f *fakeHook) Post(context.Context, protocol.CanonicalResponse) (Verdict, error) {
	f.postCalls++
	return f.postVerdict, f.postErr
}

func TestGuardrailsModesAndFailurePolicies(t *testing.T) {
	ctx := context.Background()
	h := &fakeHook{
		preVerdict:  Verdict{Allowed: false, Category: "abuse", Reason: "blocked"},
		postVerdict: Verdict{Allowed: false, Category: "abuse", Reason: "blocked"},
	}
	ev := NewEvaluator(h, nil)

	// Off mode never calls hook.
	if err := ev.CheckPre(ctx, domain.DefaultGuardrailsSettings(), protocol.CanonicalRequest{}); err != nil {
		t.Fatalf("off mode failed: %v", err)
	}
	if h.preCalls != 0 {
		t.Fatalf("expected 0 calls in off mode, got %d", h.preCalls)
	}

	// Shadow mode invokes hook and allows.
	shadow := domain.GuardrailsSettings{Mode: domain.GuardrailsShadow, FailurePolicy: domain.GuardrailsFailClosed}
	if err := ev.CheckPre(ctx, shadow, protocol.CanonicalRequest{}); err != nil {
		t.Fatalf("shadow mode must allow: %v", err)
	}
	if h.preCalls != 1 {
		t.Fatalf("expected 1 call in shadow mode, got %d", h.preCalls)
	}

	// Enforce mode blocks.
	enforceOpen := domain.GuardrailsSettings{Mode: domain.GuardrailsEnforce, FailurePolicy: domain.GuardrailsFailOpen}
	if err := ev.CheckPre(ctx, enforceOpen, protocol.CanonicalRequest{}); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("enforce mode must block Pre: %v", err)
	}
	if err := ev.CheckPost(ctx, enforceOpen, protocol.CanonicalResponse{}); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("enforce mode must block Post: %v", err)
	}

	// Failure policies on hook error.
	h.preErr = errors.New("moderator down")
	if err := ev.CheckPre(ctx, enforceOpen, protocol.CanonicalRequest{}); err != nil {
		t.Fatalf("fail_open must allow on hook error: %v", err)
	}
	enforceClosed := domain.GuardrailsSettings{Mode: domain.GuardrailsEnforce, FailurePolicy: domain.GuardrailsFailClosed}
	if err := ev.CheckPre(ctx, enforceClosed, protocol.CanonicalRequest{}); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("fail_closed must block on hook error: %v", err)
	}
}
