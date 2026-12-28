package protocol

import (
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

const defaultReasoningConvergenceMinMaxTokens int64 = 16384

// ModelSupportsReasoning reports whether models.capabilities_json declares `"reasoning": true`.
func ModelSupportsReasoning(capabilitiesJSON string) bool {
	caps := domain.ParseModelCapabilities(capabilitiesJSON)
	if len(caps) == 0 {
		return false
	}
	return boolField(caps["reasoning"])
}

func normalizeReasoningEffort(raw string) (effort string, disabled bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "none", "off", "disabled":
		return "", true
	case "minimal", "low":
		return "low", false
	case "medium", "med", "default":
		return "medium", false
	case "high", "xhigh", "max":
		return "high", false
	default:
		return "", false
	}
}

func effortFromBudget(budget int64) string {
	switch {
	case budget <= 2048:
		return "low"
	case budget <= 8192:
		return "medium"
	default:
		return "high"
	}
}

func budgetFromEffort(effort string) int64 {
	switch effort {
	case "low":
		return 2048
	case "high":
		return 16384
	default:
		return 8192
	}
}

func decodeThinkingObject(raw any) *ReasoningConfig {
	thinking, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	var cfg ReasoningConfig
	tType := strings.ToLower(strings.TrimSpace(strField(thinking["type"])))
	rawBudget, hasBudget := thinking["budget_tokens"]
	budget := int64Field(rawBudget)
	switch tType {
	case "disabled":
		cfg.Mode = "disabled"
	case "adaptive":
		cfg.Mode = "adaptive"
	case "enabled":
		if hasBudget && rawBudget != nil && budget <= 0 {
			cfg.Mode = "disabled"
		} else {
			cfg.Mode = "enabled"
			if budget > 0 {
				cfg.BudgetTokens = budget
			}
		}
	default:
		if hasBudget && rawBudget != nil {
			if budget <= 0 {
				cfg.Mode = "disabled"
			} else {
				cfg.Mode = "enabled"
				cfg.BudgetTokens = budget
			}
		}
	}
	if cfg.Mode == "" && cfg.BudgetTokens == 0 {
		return nil
	}
	return &cfg
}

func decodeOpenAIChatReasoning(m map[string]any) *ReasoningConfig {
	if raw := strField(m["reasoning_effort"]); raw != "" {
		eff, dis := normalizeReasoningEffort(raw)
		if dis {
			return &ReasoningConfig{Mode: "disabled"}
		}
		if eff != "" {
			return &ReasoningConfig{Mode: "enabled", Effort: eff}
		}
	}
	if cfg := decodeThinkingObject(m["thinking"]); cfg != nil {
		return cfg
	}
	if enabled, ok := m["enable_thinking"].(bool); ok {
		if !enabled {
			return &ReasoningConfig{Mode: "disabled"}
		}
		return &ReasoningConfig{Mode: "enabled", BudgetTokens: firstPosInt64(m["thinking_budget"])}
	}
	if kwargs, ok := m["chat_template_kwargs"].(map[string]any); ok {
		if enabled, ok := kwargs["enable_thinking"].(bool); ok {
			if !enabled {
				return &ReasoningConfig{Mode: "disabled"}
			}
			return &ReasoningConfig{Mode: "enabled", BudgetTokens: firstPosInt64(m["thinking_budget"], kwargs["thinking_budget"])}
		}
	}
	return nil
}

func decodeOpenAIResponsesReasoning(m map[string]any) *ReasoningConfig {
	obj, ok := m["reasoning"].(map[string]any)
	if !ok {
		return nil
	}
	raw := strField(obj["effort"])
	if raw == "" {
		return nil
	}
	eff, dis := normalizeReasoningEffort(raw)
	if dis {
		return &ReasoningConfig{Mode: "disabled"}
	}
	if eff == "" {
		return nil
	}
	return &ReasoningConfig{Mode: "enabled", Effort: eff}
}

func decodeAnthropicReasoning(m map[string]any) *ReasoningConfig {
	var cfg ReasoningConfig
	if parsed := decodeThinkingObject(m["thinking"]); parsed != nil {
		cfg = *parsed
	}
	if oc, ok := m["output_config"].(map[string]any); ok {
		if raw := strField(oc["effort"]); raw != "" {
			eff, dis := normalizeReasoningEffort(raw)
			if dis {
				if cfg.Mode == "" {
					cfg.Mode = "disabled"
				}
			} else if eff != "" {
				cfg.Effort = eff
				if cfg.Mode == "" {
					cfg.Mode = "adaptive"
				}
			}
		}
	}
	if cfg.Mode == "" && cfg.Effort == "" && cfg.BudgetTokens == 0 {
		return nil
	}
	return &cfg
}

func decodeGeminiReasoning(gc map[string]any) *ReasoningConfig {
	tc, ok := gc["thinkingConfig"].(map[string]any)
	if !ok {
		return nil
	}
	var cfg ReasoningConfig
	if rawBudget, hasBudget := tc["thinkingBudget"]; hasBudget && rawBudget != nil {
		budget := int64Field(rawBudget)
		switch {
		case budget == 0:
			cfg.Mode = "disabled"
		case budget < 0:
			cfg.Mode = "adaptive"
		default:
			cfg.Mode = "enabled"
			cfg.BudgetTokens = budget
		}
	}
	if raw := strField(tc["thinkingLevel"]); raw != "" {
		eff, dis := normalizeReasoningEffort(raw)
		if dis {
			if cfg.Mode == "" {
				cfg.Mode = "disabled"
			}
		} else if eff != "" {
			cfg.Effort = eff
			if cfg.Mode == "" {
				cfg.Mode = "enabled"
			}
		}
	}
	if cfg.Mode == "" && cfg.Effort == "" && cfg.BudgetTokens == 0 {
		return nil
	}
	return &cfg
}

type resolvedReasoning struct {
	mode           string
	effort         string
	budget         int64
	explicitBudget bool
}

func resolveReasoning(target domain.ProtocolType, req CanonicalRequest) (resolvedReasoning, bool) {
	if req.Reasoning != nil {
		rc := *req.Reasoning
		mode := strings.ToLower(strings.TrimSpace(rc.Mode))
		eff, dis := normalizeReasoningEffort(rc.Effort)
		if mode == "disabled" || (mode == "" && dis) {
			return resolvedReasoning{mode: "disabled"}, true
		}
		if mode != "" || eff != "" || rc.BudgetTokens > 0 {
			if mode == "" {
				mode = "enabled"
			}
			if eff == "" {
				if rc.BudgetTokens > 0 {
					eff = effortFromBudget(rc.BudgetTokens)
				} else {
					eff = "medium"
				}
			}
			budget := rc.BudgetTokens
			explicitBudget := budget > 0
			if budget <= 0 {
				budget = budgetFromEffort(eff)
			}
			return resolvedReasoning{
				mode:           mode,
				effort:         eff,
				budget:         budget,
				explicitBudget: explicitBudget,
			}, true
		}
	}
	if req.ModelSupportsReasoning && req.SourceProtocol != target && req.MaxTokens >= defaultReasoningConvergenceMinMaxTokens {
		return resolvedReasoning{
			mode:   "adaptive",
			effort: "medium",
			budget: budgetFromEffort("medium"),
		}, true
	}
	return resolvedReasoning{}, false
}

func applyOpenAIChatReasoning(payload map[string]any, req CanonicalRequest) {
	r, ok := resolveReasoning(domain.ProtocolOpenAIChat, req)
	if !ok {
		return
	}
	if r.mode == "disabled" {
		payload["reasoning_effort"] = "none"
		return
	}
	payload["reasoning_effort"] = r.effort
}

func applyOpenAIResponsesReasoning(payload map[string]any, req CanonicalRequest) {
	r, ok := resolveReasoning(domain.ProtocolOpenAIResponses, req)
	if !ok {
		return
	}
	if r.mode == "disabled" {
		payload["reasoning"] = map[string]any{"effort": "none"}
		return
	}
	payload["reasoning"] = map[string]any{"effort": r.effort}
}

func applyAnthropicReasoning(payload map[string]any, req CanonicalRequest, maxTok int64) {
	r, ok := resolveReasoning(domain.ProtocolAnthropic, req)
	if !ok {
		return
	}
	if r.mode == "disabled" {
		payload["thinking"] = map[string]any{"type": "disabled"}
		return
	}
	if r.explicitBudget && r.mode != "adaptive" {
		budget := r.budget
		if maxTok > 0 && budget >= maxTok {
			if req.MaxTokens <= 0 {
				payload["max_tokens"] = budget + 4096
			} else if maxTok > 1024 {
				budget = maxTok - 1
			}
		}
		payload["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
		if req.Reasoning != nil && req.Reasoning.Effort != "" {
			payload["output_config"] = map[string]any{"effort": r.effort}
		}
		return
	}
	payload["thinking"] = map[string]any{"type": "adaptive"}
	payload["output_config"] = map[string]any{"effort": r.effort}
}

func applyGeminiReasoning(gc map[string]any, req CanonicalRequest) {
	r, ok := resolveReasoning(domain.ProtocolGemini, req)
	if !ok {
		return
	}
	if r.mode == "disabled" {
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		return
	}
	gc["thinkingConfig"] = map[string]any{"thinkingBudget": r.budget}
}
