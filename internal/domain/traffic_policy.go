package domain

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const (
	MaxTrafficQueueWaitMs   = 10_000
	MaxProviderQueueDepth   = 2000
	MaxModelRetryTimes      = 3
	MinModelRetryBackoffMs  = 50
	MaxModelRetryBackoffMs  = 2000
	DefaultRetryBackoffMs   = 250
	MaxTrafficTierOverrides = 32
)

// ModelTierTrafficLimit overrides per-model user quotas for a specific access tier slug.
type ModelTierTrafficLimit struct {
	UserMaxConcurrency int `json:"user_max_concurrency,omitempty"`
	UserRPMLimit       int `json:"user_rpm_limit,omitempty"`
	UserTPMLimit       int `json:"user_tpm_limit,omitempty"`
	UserQueueWaitMs    int `json:"user_queue_wait_ms,omitempty"`
}

// ModelTrafficPolicy configures model-scoped user rate/concurrency limits, bounded wait queues,
// and pre-first-byte retry settings.
type ModelTrafficPolicy struct {
	UserMaxConcurrency int                              `json:"user_max_concurrency,omitempty"`
	UserRPMLimit       int                              `json:"user_rpm_limit,omitempty"`
	UserTPMLimit       int                              `json:"user_tpm_limit,omitempty"`
	UserQueueWaitMs    int                              `json:"user_queue_wait_ms,omitempty"`
	RetryTimes         int                              `json:"retry_times,omitempty"`
	RetryBackoffMs     int                              `json:"retry_backoff_ms,omitempty"`
	TierOverrides      map[string]ModelTierTrafficLimit `json:"tier_overrides,omitempty"`
}

// ResolvedModelTrafficLimits holds the effective per-model policy values for one access tier.
type ResolvedModelTrafficLimits struct {
	UserMaxConcurrency int
	UserRPMLimit       int
	UserTPMLimit       int
	UserQueueWaitMs    int
	RetryTimes         int
	RetryBackoffMs     int
}

// TierTrafficCeiling represents the stable per-tier maximum across enabled models' traffic policies,
// used to compute a non-poisoning user global safety ceiling.
type TierTrafficCeiling struct {
	MaxConcurrency int
	RPMLimit       int
}

// ParseModelTrafficPolicy strictly decodes and validates a model's traffic_policy_json.
func ParseModelTrafficPolicy(raw string) (ModelTrafficPolicy, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return ModelTrafficPolicy{}, nil
	}
	var p ModelTrafficPolicy
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return ModelTrafficPolicy{}, fmt.Errorf("%w: invalid traffic_policy_json: %v", ErrInvalidConfig, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ModelTrafficPolicy{}, fmt.Errorf("%w: invalid traffic_policy_json trailing data", ErrInvalidConfig)
	}
	if err := validateModelTrafficLimits(p.UserMaxConcurrency, p.UserRPMLimit, p.UserTPMLimit, p.UserQueueWaitMs); err != nil {
		return ModelTrafficPolicy{}, err
	}
	if p.RetryTimes < 0 || p.RetryTimes > MaxModelRetryTimes {
		return ModelTrafficPolicy{}, fmt.Errorf("%w: retry_times must be between 0 and %d", ErrInvalidConfig, MaxModelRetryTimes)
	}
	if p.RetryBackoffMs < 0 || (p.RetryBackoffMs > 0 && (p.RetryBackoffMs < MinModelRetryBackoffMs || p.RetryBackoffMs > MaxModelRetryBackoffMs)) {
		return ModelTrafficPolicy{}, fmt.Errorf("%w: retry_backoff_ms must be 0 or between %d and %d", ErrInvalidConfig, MinModelRetryBackoffMs, MaxModelRetryBackoffMs)
	}
	if len(p.TierOverrides) > MaxTrafficTierOverrides {
		return ModelTrafficPolicy{}, fmt.Errorf("%w: tier_overrides supports at most %d entries", ErrInvalidConfig, MaxTrafficTierOverrides)
	}
	if len(p.TierOverrides) > 0 {
		normalized := make(map[string]ModelTierTrafficLimit, len(p.TierOverrides))
		for rawSlug, ov := range p.TierOverrides {
			slug := strings.ToLower(strings.TrimSpace(rawSlug))
			if slug == "" {
				return ModelTrafficPolicy{}, fmt.Errorf("%w: tier_overrides key must not be empty", ErrInvalidConfig)
			}
			if _, dup := normalized[slug]; dup {
				return ModelTrafficPolicy{}, fmt.Errorf("%w: duplicate tier_overrides key %q", ErrInvalidConfig, slug)
			}
			if err := validateModelTrafficLimits(ov.UserMaxConcurrency, ov.UserRPMLimit, ov.UserTPMLimit, ov.UserQueueWaitMs); err != nil {
				return ModelTrafficPolicy{}, fmt.Errorf("%w: tier_overrides[%q]: %v", ErrInvalidConfig, slug, err)
			}
			if ov.UserMaxConcurrency == 0 && ov.UserRPMLimit == 0 && ov.UserTPMLimit == 0 && ov.UserQueueWaitMs == 0 {
				continue
			}
			normalized[slug] = ov
		}
		if len(normalized) == 0 {
			p.TierOverrides = nil
		} else {
			p.TierOverrides = normalized
		}
	}
	return p, nil
}

// NormalizeTrafficPolicyJSON validates and returns canonical JSON for persistence.
func NormalizeTrafficPolicyJSON(raw string) (string, error) {
	p, err := ParseModelTrafficPolicy(raw)
	if err != nil {
		return "", err
	}
	if p.IsEmpty() {
		return "{}", nil
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// ParseModelTrafficPolicyLenient decodes traffic_policy_json on the hot path, returning zero policy on empty/corrupt input.
func ParseModelTrafficPolicyLenient(raw string) ModelTrafficPolicy {
	p, err := ParseModelTrafficPolicy(raw)
	if err != nil {
		return ModelTrafficPolicy{}
	}
	return p
}

// IsEmpty reports whether the policy configures no overrides, queues, or retries.
func (p ModelTrafficPolicy) IsEmpty() bool {
	return p.UserMaxConcurrency == 0 && p.UserRPMLimit == 0 && p.UserTPMLimit == 0 &&
		p.UserQueueWaitMs == 0 && p.RetryTimes == 0 && p.RetryBackoffMs == 0 && len(p.TierOverrides) == 0
}

// ResolveForTier merges top-level model policy with any matching tier_overrides entry.
func (p ModelTrafficPolicy) ResolveForTier(tierSlug string) ResolvedModelTrafficLimits {
	out := ResolvedModelTrafficLimits{
		UserMaxConcurrency: p.UserMaxConcurrency,
		UserRPMLimit:       p.UserRPMLimit,
		UserTPMLimit:       p.UserTPMLimit,
		UserQueueWaitMs:    p.UserQueueWaitMs,
		RetryTimes:         p.RetryTimes,
		RetryBackoffMs:     p.RetryBackoffMs,
	}
	if ov, ok := p.TierOverrides[strings.ToLower(strings.TrimSpace(tierSlug))]; ok {
		if ov.UserMaxConcurrency > 0 {
			out.UserMaxConcurrency = ov.UserMaxConcurrency
		}
		if ov.UserRPMLimit > 0 {
			out.UserRPMLimit = ov.UserRPMLimit
		}
		if ov.UserTPMLimit > 0 {
			out.UserTPMLimit = ov.UserTPMLimit
		}
		if ov.UserQueueWaitMs > 0 {
			out.UserQueueWaitMs = ov.UserQueueWaitMs
		}
	}
	if out.RetryTimes > 0 && out.RetryBackoffMs == 0 {
		out.RetryBackoffMs = DefaultRetryBackoffMs
	}
	return out
}

// ValidateProviderShaping checks provider proactive RPM/TPM and queue settings.
func ValidateProviderShaping(rpmLimit, tpmLimit, maxQueueWaitMs, maxQueueDepth int) error {
	if rpmLimit < 0 || tpmLimit < 0 {
		return fmt.Errorf("%w: provider rpm_limit and tpm_limit cannot be negative", ErrInvalidConfig)
	}
	if maxQueueWaitMs < 0 || maxQueueWaitMs > MaxTrafficQueueWaitMs {
		return fmt.Errorf("%w: provider max_queue_wait_ms must be between 0 and %d", ErrInvalidConfig, MaxTrafficQueueWaitMs)
	}
	if maxQueueDepth < 0 || maxQueueDepth > MaxProviderQueueDepth {
		return fmt.Errorf("%w: provider max_queue_depth must be between 0 and %d", ErrInvalidConfig, MaxProviderQueueDepth)
	}
	return nil
}

func validateModelTrafficLimits(conc, rpm, tpm, waitMs int) error {
	if conc < 0 || rpm < 0 || tpm < 0 {
		return fmt.Errorf("%w: concurrency, rpm, and tpm limits cannot be negative", ErrInvalidConfig)
	}
	if waitMs < 0 || waitMs > MaxTrafficQueueWaitMs {
		return fmt.Errorf("%w: user_queue_wait_ms must be between 0 and %d", ErrInvalidConfig, MaxTrafficQueueWaitMs)
	}
	return nil
}
