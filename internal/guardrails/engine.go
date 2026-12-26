package guardrails

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
)

type Engine struct {
	store     *store.Store
	egress    *egress.Pool
	logger    *slog.Logger
	index     atomic.Pointer[compiledKeywordIndex]
	refreshMu sync.Mutex
	cache     verdictCache
	pool      endpointPool
	audit     auditQueue
}

func NewEngine(st *store.Store, pool *egress.Pool, logger *slog.Logger) *Engine {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	e := &Engine{store: st, egress: pool, logger: logger, pool: endpointPool{now: time.Now}}
	e.refreshRules(context.Background(), true)
	return e
}

func (e *Engine) Pre(ctx context.Context, req protocol.CanonicalRequest) (Verdict, error) {
	cfg, err := e.loadSettings(ctx)
	if err != nil {
		return Verdict{}, err
	}
	return e.pre(ctx, cfg, req)
}

func (e *Engine) pre(ctx context.Context, cfg domain.GuardrailsSettings, req protocol.CanonicalRequest) (Verdict, error) {
	v, _, err := e.evaluate(ctx, "pre", cfg, requestInput(req, cfg.CheckLatestUserOnly), true)
	return v, err
}

func (e *Engine) Post(ctx context.Context, resp protocol.CanonicalResponse) (Verdict, error) {
	cfg, err := e.loadSettings(ctx)
	if err != nil {
		return Verdict{}, err
	}
	return e.post(ctx, cfg, EvalContext{}, resp)
}

func (e *Engine) post(ctx context.Context, cfg domain.GuardrailsSettings, ec EvalContext, resp protocol.CanonicalResponse) (Verdict, error) {
	b := inputBuilder{}
	b.addParts(resp.Parts, false)
	input := b.input()
	v, _, err := e.evaluate(ctx, "post", cfg, input, cfg.ExternalStage == domain.GuardrailsPostSync)
	if err == nil && (v.Allowed || v.Shadow || cfg.Mode == domain.GuardrailsShadow) && cfg.ExternalStage == domain.GuardrailsPostAsync {
		e.enqueueAudit(cfg, ec, input)
	}
	return v, err
}

// CheckText evaluates the current keyword snapshot and optionally the configured moderator.
func (e *Engine) CheckText(ctx context.Context, stage string, cfg domain.GuardrailsSettings, text string, checkExternal bool) (Verdict, error) {
	v, _, err := e.evaluate(ctx, stage, cfg, moderationInput{Text: text}, checkExternal)
	return v, err
}

func (e *Engine) evaluate(ctx context.Context, stage string, cfg domain.GuardrailsSettings, input moderationInput, checkExternal bool) (Verdict, bool, error) {
	local := Verdict{Allowed: true}
	if strings.TrimSpace(input.Text) != "" {
		stageIndex := 0
		if stage == "post" {
			stageIndex = 1
		}
		var err error
		state := 0
		local, err = e.index.Load().match(stageIndex, input.Text, &state)
		if err != nil || (!local.Allowed && !local.Shadow) {
			return local, false, err
		}
	}
	if !checkExternal || (strings.TrimSpace(input.Text) == "" && len(input.Images) == 0) {
		return local, false, nil
	}
	endpoints := cfg.EffectiveExternalEndpoints()
	if len(endpoints) == 0 {
		return local, false, nil
	}
	v, hit, err := e.externalVerdict(ctx, cfg, endpoints, stage, input, false)
	if err == nil && v.Allowed && local.Shadow {
		local.EndpointID, local.EndpointName = v.EndpointID, v.EndpointName
		return local, hit, nil
	}
	return v, hit, err
}

type ModerationTestResult struct {
	EndpointID   string  `json:"endpoint_id,omitempty"`
	EndpointName string  `json:"endpoint_name,omitempty"`
	Verdict      string  `json:"verdict"`
	Source       string  `json:"source"`
	Category     string  `json:"category,omitempty"`
	Reason       string  `json:"reason,omitempty"`
	CacheHit     bool    `json:"cache_hit"`
	LatencyMs    float64 `json:"latency_ms"`
}

func (e *Engine) TestModeration(ctx context.Context, cfg domain.GuardrailsSettings, stage, text string, images []string, endpointID ...string) (ModerationTestResult, error) {
	started := time.Now()
	input := moderationInput{Text: text, Images: images}
	var v Verdict
	var hit bool
	var err error
	if len(endpointID) > 0 && endpointID[0] != "" {
		v, err = e.testEndpoint(ctx, cfg, endpointID[0], stage, input)
	} else {
		v, hit, err = e.evaluate(ctx, stage, cfg, input, true)
	}
	if err != nil {
		return ModerationTestResult{}, err
	}
	out := ModerationTestResult{Verdict: "allowed", Source: v.Source, Category: v.Category, Reason: v.Reason, CacheHit: hit, LatencyMs: float64(time.Since(started)) / float64(time.Millisecond)}
	out.EndpointID, out.EndpointName = v.EndpointID, v.EndpointName
	if out.Source == "" {
		out.Source = "keyword"
	}
	if v.Shadow {
		out.Verdict = "shadow"
	} else if !v.Allowed {
		out.Verdict = "blocked"
	}
	return out, nil
}

func (e *Engine) testEndpoint(ctx context.Context, cfg domain.GuardrailsSettings, id, stage string, input moderationInput) (Verdict, error) {
	for _, ep := range configuredEndpoints(cfg) {
		if ep.ID == id {
			v, _, err := e.externalVerdict(ctx, cfg, []domain.GuardrailsExternalEndpoint{ep.Normalized()}, stage, input, true)
			return v, err
		}
	}
	return Verdict{}, fmt.Errorf("%w: moderation endpoint does not exist", domain.ErrInvalidConfig)
}

func (e *Engine) loadSettings(ctx context.Context) (domain.GuardrailsSettings, error) {
	if e.store == nil {
		return domain.DefaultGuardrailsSettings(), nil
	}
	return e.store.GuardrailsSettingsWithSecret(ctx, true)
}

type inputBuilder struct {
	text   strings.Builder
	images []string
}

func (b *inputBuilder) write(s string) {
	if s != "" {
		b.text.WriteString(s)
		b.text.WriteByte('\n')
	}
}

func (b *inputBuilder) addParts(parts []protocol.CanonicalPart, argsOnly bool) {
	for _, part := range parts {
		b.write(part.Arguments)
		if argsOnly {
			continue
		}
		b.write(part.Text)
		switch {
		case part.ImageURL != "":
			b.images = append(b.images, part.ImageURL)
		case part.ImageBase64 != "":
			b.images = append(b.images, "data:"+part.MediaType+";base64,"+part.ImageBase64)
		case part.ImageFileID != "":
			// File identifiers require upstream authorization and cannot be sent as image URLs.
			b.images = append(b.images, "")
		}
		if len(part.ToolImages) > 0 {
			b.addParts(part.ToolImages, false)
		}
	}
}

func (b *inputBuilder) input() moderationInput {
	return moderationInput{Text: b.text.String(), Images: b.images}
}

func requestInput(req protocol.CanonicalRequest, latestOnly bool) moderationInput {
	b := inputBuilder{}
	if latestOnly {
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				b.addParts(req.Messages[i].Parts, false)
				for _, related := range req.Messages[i+1:] {
					switch related.Role {
					case "assistant":
						b.addParts(related.Parts, true)
					case "tool":
						b.addParts(related.Parts, false)
					}
				}
				break
			}
		}
	} else {
		b.write(req.System)
		for _, msg := range req.Messages {
			b.addParts(msg.Parts, false)
		}
	}
	return b.input()
}
