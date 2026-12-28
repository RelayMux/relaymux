package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ReasoningPolicyMode controls whether a model forwards reasoning intent or forces thinking off.
type ReasoningPolicyMode string

const (
	ReasoningModePassthrough ReasoningPolicyMode = "passthrough"
	ReasoningModeDisabled    ReasoningPolicyMode = "disabled"
)

// ReasoningPolicy stores model-level thinking switch policy inside models.capabilities_json.
type ReasoningPolicy struct {
	Mode                  ReasoningPolicyMode `json:"mode,omitempty"`
	AllowNoThinkingSuffix *bool               `json:"allow_nothinking_suffix,omitempty"`
}

// EffectiveMode returns the normalized policy mode, defaulting empty to passthrough.
func (p ReasoningPolicy) EffectiveMode() ReasoningPolicyMode {
	if p.Mode == "" {
		return ReasoningModePassthrough
	}
	return p.Mode
}

// Validate checks that a ReasoningPolicy uses a known mode.
func (p ReasoningPolicy) Validate() error {
	switch p.Mode {
	case "", ReasoningModePassthrough, ReasoningModeDisabled:
		return nil
	default:
		return fmt.Errorf("%w: invalid reasoning_policy.mode %q", ErrInvalidConfig, p.Mode)
	}
}

func decodeStrictReasoningPolicy(raw json.RawMessage) (ReasoningPolicy, error) {
	var rp ReasoningPolicy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rp); err != nil {
		return ReasoningPolicy{}, fmt.Errorf("%w: invalid reasoning_policy capability: %v", ErrInvalidConfig, err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return ReasoningPolicy{}, fmt.Errorf("%w: invalid reasoning_policy trailing JSON", ErrInvalidConfig)
	}
	if err := rp.Validate(); err != nil {
		return ReasoningPolicy{}, err
	}
	rp.Mode = rp.EffectiveMode()
	return rp, nil
}

// ParseReasoningPolicy extracts models.capabilities_json.reasoning_policy, defaulting to passthrough.
func ParseReasoningPolicy(raw string) (ReasoningPolicy, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return ReasoningPolicy{Mode: ReasoningModePassthrough}, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return ReasoningPolicy{}, fmt.Errorf("%w: invalid model capabilities_json", ErrInvalidConfig)
	}
	rpRaw, ok := obj["reasoning_policy"]
	if !ok || strings.TrimSpace(string(rpRaw)) == "null" {
		return ReasoningPolicy{Mode: ReasoningModePassthrough}, nil
	}
	return decodeStrictReasoningPolicy(rpRaw)
}

// ModelAllowsNoThinkingSuffix reports whether a model accepts the -nothinking virtual suffix.
func ModelAllowsNoThinkingSuffix(raw string) bool {
	caps := ParseModelCapabilities(raw)
	policy, err := ParseReasoningPolicy(raw)
	if err != nil {
		return false
	}
	if policy.EffectiveMode() == ReasoningModeDisabled {
		return false
	}
	if policy.AllowNoThinkingSuffix != nil {
		return *policy.AllowNoThinkingSuffix
	}
	supportsReasoning, _ := caps["reasoning"].(bool)
	return supportsReasoning
}

// PublicModelCapabilities projects models.capabilities_json for public and customer endpoints.
// Internal reasoning_policy configuration is stripped, and disabled models project reasoning=false.
func PublicModelCapabilities(raw string) map[string]any {
	caps := ParseModelCapabilities(raw)
	if len(caps) == 0 {
		return nil
	}
	policy, err := ParseReasoningPolicy(raw)
	delete(caps, "reasoning_policy")
	if err == nil && policy.EffectiveMode() == ReasoningModeDisabled {
		caps["reasoning"] = false
	}
	if len(caps) == 0 {
		return nil
	}
	return caps
}
