package guardrails

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	defaultExternalTimeoutMs = 2000
	maxModerationBodyBytes   = 1 << 20 // 1 MiB
)

// Engine implements the M3 RE2 keyword/regex rule engine + external OpenAI-compatible moderation engine.
type Engine struct {
	store  *store.Store
	egress *egress.Pool
	logger *slog.Logger
}

// NewEngine creates an L4 moderation engine backed by Store rules and isolated Egress.
func NewEngine(st *store.Store, pool *egress.Pool, logger *slog.Logger) *Engine {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{store: st, egress: pool, logger: logger}
}

func (e *Engine) Pre(ctx context.Context, req protocol.CanonicalRequest) (Verdict, error) {
	cfg, err := e.loadSettings(ctx)
	if err != nil {
		return Verdict{}, err
	}
	return e.CheckText(ctx, "pre", cfg, extractRequestText(req), true)
}

func (e *Engine) Post(ctx context.Context, resp protocol.CanonicalResponse) (Verdict, error) {
	cfg, err := e.loadSettings(ctx)
	if err != nil {
		return Verdict{}, err
	}
	return e.CheckText(ctx, "post", cfg, extractResponseText(resp), true)
}

// CheckText evaluates enabled RE2 keyword/regex rules followed by optional external moderation.
func (e *Engine) CheckText(ctx context.Context, stage string, cfg domain.GuardrailsSettings, text string, checkExternal bool) (Verdict, error) {
	if strings.TrimSpace(text) == "" {
		return Verdict{Allowed: true}, nil
	}

	// 1. Local RE2 keyword & regex rules (linear time, zero ReDoS).
	if e.store != nil {
		rules, err := e.store.ListGuardrailRules(ctx, true)
		if err != nil {
			return Verdict{}, fmt.Errorf("load guardrail rules: %w", err)
		}
		var shadowHit *Verdict
		lowerText := strings.ToLower(text)
		for _, rule := range rules {
			if rule.Scope != "both" && rule.Scope != stage {
				continue
			}
			matched := false
			switch rule.Kind {
			case "keyword":
				matched = strings.Contains(lowerText, strings.ToLower(rule.Pattern))
			case "regex":
				re, err := regexp.Compile(rule.Pattern)
				if err == nil {
					matched = re.MatchString(text)
				}
			}
			if !matched {
				continue
			}
			v := Verdict{
				Allowed:  false,
				Category: rule.Category,
				Reason:   "matched rule: " + rule.Name,
				Shadow:   rule.Action == "shadow",
			}
			if !v.Shadow {
				return v, nil
			}
			if shadowHit == nil {
				cp := v
				shadowHit = &cp
			}
		}
		if shadowHit != nil && (!checkExternal || strings.TrimSpace(cfg.ExternalURL) == "") {
			return *shadowHit, nil
		}
	}

	// 2. Optional external OpenAI-compatible moderation API via internal/egress (strict 2s default timeout).
	if checkExternal && strings.TrimSpace(cfg.ExternalURL) != "" {
		return e.checkExternalModeration(ctx, cfg, text)
	}
	return Verdict{Allowed: true}, nil
}

func (e *Engine) checkExternalModeration(ctx context.Context, cfg domain.GuardrailsSettings, text string) (Verdict, error) {
	timeoutMs := cfg.ExternalTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = defaultExternalTimeoutMs
	}
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()

	bodyObj := map[string]any{"input": text}
	if strings.TrimSpace(cfg.ExternalModel) != "" {
		bodyObj["model"] = strings.TrimSpace(cfg.ExternalModel)
	}
	rawBody, err := json.Marshal(bodyObj)
	if err != nil {
		return Verdict{}, err
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, strings.TrimSpace(cfg.ExternalURL), bytes.NewReader(rawBody))
	if err != nil {
		return Verdict{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(cfg.ExternalAPIKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.ExternalAPIKey))
	}

	resp, err := e.egress.Do(req, egress.RequestOptions{
		Mode:         domain.EgressDirect,
		ExtraSecrets: []string{cfg.ExternalAPIKey},
	})
	if err != nil {
		return Verdict{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Verdict{}, fmt.Errorf("external moderation returned status %d", resp.StatusCode)
	}
	rawResp, err := io.ReadAll(io.LimitReader(resp.Body, maxModerationBodyBytes))
	if err != nil {
		return Verdict{}, err
	}

	// Support OpenAI /v1/moderations shape AND flat {flagged, category, reason} shape.
	var parsed struct {
		Flagged  bool   `json:"flagged"`
		Category string `json:"category"`
		Reason   string `json:"reason"`
		Results  []struct {
			Flagged    bool            `json:"flagged"`
			Categories map[string]bool `json:"categories"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return Verdict{}, fmt.Errorf("decode external moderation response: %w", err)
	}
	if parsed.Flagged {
		cat := parsed.Category
		if cat == "" {
			cat = "external_moderation"
		}
		reason := parsed.Reason
		if reason == "" {
			reason = "flagged by external moderation service"
		}
		return Verdict{Allowed: false, Category: cat, Reason: reason}, nil
	}
	for _, res := range parsed.Results {
		if !res.Flagged {
			continue
		}
		cat := "external_moderation"
		for k, flagged := range res.Categories {
			if flagged {
				cat = k
				break
			}
		}
		return Verdict{Allowed: false, Category: cat, Reason: "flagged by external moderation service"}, nil
	}
	return Verdict{Allowed: true}, nil
}

func (e *Engine) loadSettings(ctx context.Context) (domain.GuardrailsSettings, error) {
	if e.store == nil {
		return domain.DefaultGuardrailsSettings(), nil
	}
	return e.store.GuardrailsSettingsWithSecret(ctx, true)
}

func extractRequestText(req protocol.CanonicalRequest) string {
	var b strings.Builder
	if req.System != "" {
		b.WriteString(req.System)
		b.WriteByte('\n')
	}
	for _, msg := range req.Messages {
		for _, p := range msg.Parts {
			if p.Text != "" {
				b.WriteString(p.Text)
				b.WriteByte('\n')
			}
			if p.Arguments != "" {
				b.WriteString(p.Arguments)
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

func extractResponseText(resp protocol.CanonicalResponse) string {
	var b strings.Builder
	for _, p := range resp.Parts {
		if p.Text != "" {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
		if p.Arguments != "" {
			b.WriteString(p.Arguments)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
