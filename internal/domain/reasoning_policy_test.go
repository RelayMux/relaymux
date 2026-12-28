package domain

import (
	"errors"
	"testing"
)

func TestReasoningPolicyNormalizeAndValidate(t *testing.T) {
	t.Run("valid_policies_and_coexistence", func(t *testing.T) {
		got, err := NormalizeCapabilitiesJSON(`{"reasoning":true,"reasoning_policy":{"mode":"passthrough","allow_nothinking_suffix":true}}`)
		if err != nil {
			t.Fatalf("NormalizeCapabilitiesJSON valid passthrough: %v", err)
		}
		rp, err := ParseReasoningPolicy(got)
		if err != nil || rp.EffectiveMode() != ReasoningModePassthrough || rp.AllowNoThinkingSuffix == nil || !*rp.AllowNoThinkingSuffix {
			t.Fatalf("ParseReasoningPolicy got %+v err=%v", rp, err)
		}

		// Empty mode normalizes to passthrough.
		got, err = NormalizeCapabilitiesJSON(`{"reasoning_policy":{}}`)
		if err != nil {
			t.Fatalf("NormalizeCapabilitiesJSON empty mode: %v", err)
		}
		rp, err = ParseReasoningPolicy(got)
		if err != nil || rp.Mode != ReasoningModePassthrough {
			t.Fatalf("expected normalized passthrough mode, got %+v err=%v", rp, err)
		}

		// Disabled mode is valid.
		got, err = NormalizeCapabilitiesJSON(`{"reasoning":false,"reasoning_policy":{"mode":"disabled"}}`)
		if err != nil {
			t.Fatalf("NormalizeCapabilitiesJSON disabled: %v", err)
		}
		rp, err = ParseReasoningPolicy(got)
		if err != nil || rp.Mode != ReasoningModeDisabled {
			t.Fatalf("expected disabled mode, got %+v err=%v", rp, err)
		}
	})

	t.Run("invalid_configs_rejected", func(t *testing.T) {
		badCases := []string{
			`{"reasoning":"true"}`,
			`{"reasoning":1}`,
			`{"reasoning_policy":{"mode":"fixed"}}`,
			`{"reasoning_policy":{"mode":"passthrough","max_effort":"low"}}`,
			`{"reasoning_policy":{"unknown_key":true}}`,
		}
		for _, raw := range badCases {
			if _, err := NormalizeCapabilitiesJSON(raw); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig for %s, got %v", raw, err)
			}
		}
	})
}

func TestModelAllowsNoThinkingSuffix(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"empty_caps", ``, false},
		{"non_reasoning_model", `{"reasoning":false}`, false},
		{"legacy_reasoning_model_default_on", `{"reasoning":true}`, true},
		{"passthrough_explicit_true_even_without_flag", `{"reasoning_policy":{"mode":"passthrough","allow_nothinking_suffix":true}}`, true},
		{"passthrough_explicit_false_overrides_reasoning", `{"reasoning":true,"reasoning_policy":{"mode":"passthrough","allow_nothinking_suffix":false}}`, false},
		{"disabled_always_false", `{"reasoning":true,"reasoning_policy":{"mode":"disabled","allow_nothinking_suffix":true}}`, false},
		{"invalid_json", `{bad`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ModelAllowsNoThinkingSuffix(tc.raw); got != tc.want {
				t.Fatalf("ModelAllowsNoThinkingSuffix(%s) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPublicModelCapabilitiesProjection(t *testing.T) {
	// Disabled policy strips reasoning_policy and forces reasoning=false.
	pub := PublicModelCapabilities(`{"reasoning":true,"reasoning_policy":{"mode":"disabled"},"vision":true}`)
	if _, leaked := pub["reasoning_policy"]; leaked {
		t.Fatalf("reasoning_policy leaked into public capabilities: %+v", pub)
	}
	if pub["reasoning"] != false {
		t.Fatalf("expected reasoning=false for disabled policy, got %+v", pub)
	}
	if pub["vision"] != true {
		t.Fatalf("expected unrelated capability preserved, got %+v", pub)
	}

	// Disabled policy with no explicit reasoning key still projects reasoning=false.
	pub = PublicModelCapabilities(`{"reasoning_policy":{"mode":"disabled"}}`)
	if len(pub) != 1 || pub["reasoning"] != false {
		t.Fatalf("expected only reasoning=false, got %+v", pub)
	}

	// Passthrough policy with only reasoning_policy returns nil after stripping.
	if pub = PublicModelCapabilities(`{"reasoning_policy":{"mode":"passthrough"}}`); pub != nil {
		t.Fatalf("expected nil capabilities when only passthrough policy exists, got %+v", pub)
	}

	// Passthrough with reasoning=true keeps reasoning=true and strips reasoning_policy.
	pub = PublicModelCapabilities(`{"reasoning":true,"reasoning_policy":{"mode":"passthrough","allow_nothinking_suffix":false}}`)
	if _, leaked := pub["reasoning_policy"]; leaked {
		t.Fatalf("reasoning_policy leaked: %+v", pub)
	}
	if pub["reasoning"] != true {
		t.Fatalf("expected reasoning=true preserved, got %+v", pub)
	}
}

func TestOutboundProfileReasoningDialectValidation(t *testing.T) {
	for _, d := range []ReasoningDialect{
		ReasoningDialectAuto,
		ReasoningDialectThinkingObject,
		ReasoningDialectEnableThinking,
		ReasoningDialectChatTemplate,
		ReasoningDialectOmit,
	} {
		p := OutboundProfile{ReasoningDialect: d}
		if err := p.Validate(); err != nil {
			t.Fatalf("expected dialect %q valid, got %v", d, err)
		}
	}
	bad := OutboundProfile{ReasoningDialect: ReasoningDialect("custom_vendor")}
	if err := bad.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unknown dialect, got %v", err)
	}
}
