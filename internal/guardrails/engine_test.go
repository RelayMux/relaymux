package guardrails

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestEngineRE2RulesExemptionsAndStreamRollingWindow(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "gr-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}

	// Invalid RE2 regex must be rejected on save.
	if _, err := st.CreateGuardrailRule(ctx, actor, domain.GuardrailRule{
		Name:    "Bad Regex",
		Kind:    "regex",
		Pattern: "[unclosed(",
		Scope:   "both",
		Action:  "enforce",
		Enabled: true,
	}); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for bad regex, got %v", err)
	}

	// Valid keyword + regex rules.
	if _, err := st.CreateGuardrailRule(ctx, actor, domain.GuardrailRule{
		Name:     "Block Secret Phrase",
		Kind:     "keyword",
		Pattern:  "forbidden_phrase",
		Category: "policy",
		Scope:    "both",
		Action:   "enforce",
		Enabled:  true,
	}); err != nil {
		t.Fatalf("create keyword rule: %v", err)
	}
	if _, err := st.CreateGuardrailRule(ctx, actor, domain.GuardrailRule{
		Name:     "Shadow Credit Card",
		Kind:     "regex",
		Pattern:  `\b4[0-9]{12}(?:[0-9]{3})?\b`,
		Category: "pii",
		Scope:    "pre",
		Action:   "shadow",
		Enabled:  true,
	}); err != nil {
		t.Fatalf("create regex rule: %v", err)
	}

	ev := NewEvaluator(NewEngine(st, egress.NewPool(egress.Options{}), nil), nil)
	enforceCfg := domain.GuardrailsSettings{
		Mode:          domain.GuardrailsEnforce,
		FailurePolicy: domain.GuardrailsFailOpen,
		ExemptTiers:   []string{"enterprise-trusted"},
		ExemptModels:  []string{"internal-eval"},
	}

	// 1. Pre keyword violation blocked in enforce mode.
	badReq := protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{{Type: "text", Text: "please echo FORBIDDEN_PHRASE"}}}},
	}
	if err := ev.CheckPreWithContext(ctx, enforceCfg, EvalContext{TierSlug: "standard", ModelID: "gpt-4o"}, badReq); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("expected ErrContentBlocked for keyword match, got %v", err)
	}

	// 2. Exempt tier & exempt model bypass checks cleanly.
	if err := ev.CheckPreWithContext(ctx, enforceCfg, EvalContext{TierSlug: "enterprise-trusted", ModelID: "gpt-4o"}, badReq); err != nil {
		t.Fatalf("expected exempt tier to bypass guardrails, got %v", err)
	}
	if err := ev.CheckPreWithContext(ctx, enforceCfg, EvalContext{TierSlug: "standard", ModelID: "internal-eval"}, badReq); err != nil {
		t.Fatalf("expected exempt model to bypass guardrails, got %v", err)
	}

	// 3. Rule-level shadow action logs without blocking even when global mode is enforce.
	shadowReq := protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{{Type: "text", Text: "card 4111111111111111"}}}},
	}
	if err := ev.CheckPreWithContext(ctx, enforceCfg, EvalContext{TierSlug: "standard", ModelID: "gpt-4o"}, shadowReq); err != nil {
		t.Fatalf("shadow-action rule should not block: %v", err)
	}

	// 4. Streaming rolling-window Post guard catches phrase split across chunks!
	streamGuard := ev.NewStreamGuard(ctx, enforceCfg, EvalContext{TierSlug: "standard", ModelID: "gpt-4o"})
	if streamGuard == nil {
		t.Fatal("expected non-nil stream guard")
	}
	if err := streamGuard("hello "); err != nil {
		t.Fatalf("clean chunk 1 blocked: %v", err)
	}
	if err := streamGuard("forbid"); err != nil {
		t.Fatalf("clean chunk 2 blocked: %v", err)
	}
	if err := streamGuard("den_phrase!"); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("expected split forbidden phrase to be caught across chunks, got %v", err)
	}
}

func TestExternalModerationFailOpenAndFailClosed(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "gr-ext"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	var mode atomic.Int32 // 0=flagged, 1=500 error, 2=slow timeout
	modSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-mod-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[{"flagged":true,"categories":{"violence":true}}]}`))
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
		case 2:
			time.Sleep(300 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer modSrv.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	ev := NewEvaluator(NewEngine(st, pool, nil), nil)
	req := protocol.CanonicalRequest{
		Model:    "gpt-4o",
		Messages: []protocol.CanonicalMessage{{Role: "user", Parts: []protocol.CanonicalPart{{Type: "text", Text: "check external"}}}},
	}

	baseCfg := domain.GuardrailsSettings{
		Mode:              domain.GuardrailsEnforce,
		FailurePolicy:     domain.GuardrailsFailOpen,
		ExternalURL:       modSrv.URL + "/v1/moderations",
		ExternalModel:     "omni-moderation-latest",
		ExternalAPIKey:    "sk-mod-secret",
		ExternalTimeoutMs: 100,
	}

	// Flagged -> blocked in enforce, allowed in shadow.
	if err := ev.CheckPre(ctx, baseCfg, req); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("expected external moderation block, got %v", err)
	}
	shadowCfg := baseCfg
	shadowCfg.Mode = domain.GuardrailsShadow
	if err := ev.CheckPre(ctx, shadowCfg, req); err != nil {
		t.Fatalf("expected shadow mode to allow flagged external moderation, got %v", err)
	}

	// External 500 -> fail_open allows, fail_closed blocks.
	mode.Store(1)
	if err := ev.CheckPre(ctx, baseCfg, req); err != nil {
		t.Fatalf("expected fail_open to allow on 500, got %v", err)
	}
	closedCfg := baseCfg
	closedCfg.FailurePolicy = domain.GuardrailsFailClosed
	if err := ev.CheckPre(ctx, closedCfg, req); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("expected fail_closed to block on 500, got %v", err)
	}

	// External timeout -> fail_closed blocks cleanly.
	mode.Store(2)
	if err := ev.CheckPre(ctx, closedCfg, req); !errors.Is(err, domain.ErrContentBlocked) {
		t.Fatalf("expected fail_closed to block on timeout, got %v", err)
	}
}
