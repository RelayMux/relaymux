package protocol

import "github.com/RelayMux/relaymux/internal/domain"

// stripReasoningFields removes all potentially conflicting reasoning keys for the target wire protocol.
func stripReasoningFields(proto domain.ProtocolType, m map[string]any) {
	switch proto {
	case domain.ProtocolOpenAIChat:
		delete(m, "reasoning_effort")
		delete(m, "reasoning")
		delete(m, "thinking")
		delete(m, "enable_thinking")
		delete(m, "thinking_budget")
		if kwargs, ok := m["chat_template_kwargs"].(map[string]any); ok {
			delete(kwargs, "enable_thinking")
			delete(kwargs, "thinking_budget")
			if len(kwargs) == 0 {
				delete(m, "chat_template_kwargs")
			}
		}
	case domain.ProtocolOpenAIResponses:
		delete(m, "reasoning")
	case domain.ProtocolAnthropic:
		delete(m, "thinking")
		if oc, ok := m["output_config"].(map[string]any); ok {
			delete(oc, "effort")
			if len(oc) == 0 {
				delete(m, "output_config")
			}
		}
	case domain.ProtocolGemini:
		if gc, ok := m["generationConfig"].(map[string]any); ok {
			delete(gc, "thinkingConfig")
			if len(gc) == 0 {
				delete(m, "generationConfig")
			}
		}
	}
}

// applyForceDisableReasoning strips conflicting reasoning keys and emits the exact disable directive
// for the target protocol and provider dialect. When dialect is omit, fields are only stripped.
func applyForceDisableReasoning(proto domain.ProtocolType, dialect domain.ReasoningDialect, m map[string]any) {
	stripReasoningFields(proto, m)
	if dialect == domain.ReasoningDialectOmit {
		return
	}
	switch proto {
	case domain.ProtocolOpenAIChat:
		switch dialect {
		case domain.ReasoningDialectThinkingObject:
			m["thinking"] = map[string]any{"type": "disabled"}
		case domain.ReasoningDialectEnableThinking:
			m["enable_thinking"] = false
		case domain.ReasoningDialectChatTemplate:
			kwargs, _ := m["chat_template_kwargs"].(map[string]any)
			if kwargs == nil {
				kwargs = map[string]any{}
				m["chat_template_kwargs"] = kwargs
			}
			kwargs["enable_thinking"] = false
		default:
			m["reasoning_effort"] = "none"
		}
	case domain.ProtocolOpenAIResponses:
		m["reasoning"] = map[string]any{"effort": "none"}
	case domain.ProtocolAnthropic:
		m["thinking"] = map[string]any{"type": "disabled"}
	case domain.ProtocolGemini:
		gc, _ := m["generationConfig"].(map[string]any)
		if gc == nil {
			gc = map[string]any{}
			m["generationConfig"] = gc
		}
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
	}
}

func applyOpenAIChatReasoningWithDialect(payload map[string]any, req CanonicalRequest, dialect domain.ReasoningDialect) {
	if req.ForceDisableReasoning {
		applyForceDisableReasoning(domain.ProtocolOpenAIChat, dialect, payload)
		return
	}
	r, ok := resolveReasoning(domain.ProtocolOpenAIChat, req)
	if !ok {
		return
	}
	if r.mode == "disabled" {
		applyForceDisableReasoning(domain.ProtocolOpenAIChat, dialect, payload)
		return
	}
	payload["reasoning_effort"] = r.effort
}

func applyOpenAIResponsesReasoningWithDialect(payload map[string]any, req CanonicalRequest, dialect domain.ReasoningDialect) {
	if req.ForceDisableReasoning {
		applyForceDisableReasoning(domain.ProtocolOpenAIResponses, dialect, payload)
		return
	}
	if r, ok := resolveReasoning(domain.ProtocolOpenAIResponses, req); ok && r.mode == "disabled" {
		applyForceDisableReasoning(domain.ProtocolOpenAIResponses, dialect, payload)
		return
	}
	applyOpenAIResponsesReasoning(payload, req)
}

func applyAnthropicReasoningWithDialect(payload map[string]any, req CanonicalRequest, maxTok int64, dialect domain.ReasoningDialect) {
	if req.ForceDisableReasoning {
		applyForceDisableReasoning(domain.ProtocolAnthropic, dialect, payload)
		return
	}
	if r, ok := resolveReasoning(domain.ProtocolAnthropic, req); ok && r.mode == "disabled" {
		applyForceDisableReasoning(domain.ProtocolAnthropic, dialect, payload)
		return
	}
	applyAnthropicReasoning(payload, req, maxTok)
}

func applyGeminiReasoningWithDialect(payload, gc map[string]any, req CanonicalRequest, dialect domain.ReasoningDialect) {
	if req.ForceDisableReasoning {
		if dialect == domain.ReasoningDialectOmit {
			delete(gc, "thinkingConfig")
			return
		}
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		return
	}
	if r, ok := resolveReasoning(domain.ProtocolGemini, req); ok && r.mode == "disabled" {
		if dialect == domain.ReasoningDialectOmit {
			delete(gc, "thinkingConfig")
			return
		}
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		return
	}
	_ = payload
	applyGeminiReasoning(gc, req)
}
