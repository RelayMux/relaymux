package domain

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const LegacyGuardrailsEndpointID = "legacy-default"

type GuardrailsExternalEndpoint struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Provider           string     `json:"provider"`
	URL                string     `json:"url"`
	Model              string     `json:"model,omitempty"`
	APIKey             string     `json:"-"`
	HasAPIKey          bool       `json:"has_api_key,omitempty"`
	TimeoutMs          int        `json:"timeout_ms,omitempty"`
	EgressMode         EgressMode `json:"egress_mode,omitempty"`
	ProxyID            string     `json:"proxy_id,omitempty"`
	Priority           int        `json:"priority"`
	Weight             int        `json:"weight"`
	BlockControversial bool       `json:"block_controversial,omitempty"`
	Enabled            bool       `json:"enabled"`
	keyFingerprint     [32]byte
}

// Pointer fields distinguish omitted values from explicit zeroes in a full pool replacement.
type GuardrailsExternalEndpointPatch struct {
	GuardrailsExternalEndpoint
	APIKey      *string `json:"api_key,omitempty"`
	ClearAPIKey bool    `json:"clear_api_key,omitempty"`
	TimeoutMs   *int    `json:"timeout_ms,omitempty"`
	Priority    *int    `json:"priority,omitempty"`
	Weight      *int    `json:"weight,omitempty"`
}

func NormalizeGuardrailCategories(categories []string) ([]string, error) {
	var out []string
	seen := make(map[string]struct{})
	for _, category := range categories {
		category = strings.TrimSpace(category)
		if category == "" {
			continue
		}
		if utf8.RuneCountInString(category) > 64 || strings.ContainsFunc(category, unicode.IsControl) {
			return nil, fmt.Errorf("%w: guardrail categories must be at most 64 characters and contain no control characters", ErrInvalidConfig)
		}
		if _, ok := seen[category]; ok {
			continue
		}
		if len(out) == 64 {
			return nil, fmt.Errorf("%w: at most 64 guardrail categories are allowed", ErrInvalidConfig)
		}
		seen[category] = struct{}{}
		out = append(out, category)
	}
	return out, nil
}

func (ep GuardrailsExternalEndpoint) Normalized() GuardrailsExternalEndpoint {
	ep.ID = strings.TrimSpace(ep.ID)
	ep.Name = strings.TrimSpace(ep.Name)
	ep.URL = strings.TrimSpace(ep.URL)
	ep.Model = strings.TrimSpace(ep.Model)
	ep.ProxyID = strings.TrimSpace(ep.ProxyID)
	ep.APIKey = strings.TrimSpace(ep.APIKey)
	if ep.TimeoutMs == 0 {
		ep.TimeoutMs = 2000
	}
	if ep.Weight == 0 {
		ep.Weight = 100
	}
	if ep.EgressMode == "" {
		ep.EgressMode = EgressDirect
	}
	return ep
}

func validateGuardrailsEndpoints(endpoints []GuardrailsExternalEndpoint) error {
	if len(endpoints) > 16 {
		return fmt.Errorf("%w: at most 16 external moderation endpoints are allowed", ErrInvalidConfig)
	}
	seen := make(map[string]bool, len(endpoints))
	for _, ep := range endpoints {
		if ep.ID == "" || seen[ep.ID] || strings.ContainsFunc(ep.ID, unicode.IsControl) {
			return fmt.Errorf("%w: external moderation endpoint IDs must be unique and contain no control characters", ErrInvalidConfig)
		}
		seen[ep.ID] = true
		if err := ep.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (ep GuardrailsExternalEndpoint) Validate() error {
	if ep.Name == "" || strings.ContainsFunc(ep.Name, unicode.IsControl) {
		return fmt.Errorf("%w: an external moderation endpoint name without control characters is required", ErrInvalidConfig)
	}
	u, err := url.Parse(ep.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.Contains(ep.URL, "#") {
		return fmt.Errorf("%w: a valid HTTP(S) external moderation URL without user info or fragment is required", ErrInvalidConfig)
	}
	switch ep.Provider {
	case GuardrailsOpenAIModeration, GuardrailsCustomClassifier:
	case GuardrailsOpenAIChatGuard:
		if ep.Model == "" {
			return fmt.Errorf("%w: an external chat guard model is required", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: invalid external moderation provider", ErrInvalidConfig)
	}
	switch ep.EgressMode {
	case EgressDirect:
	case EgressProxyRequired:
		if ep.ProxyID == "" {
			return fmt.Errorf("%w: proxy_id is required for a proxy_required moderation endpoint", ErrInvalidConfig)
		}
	default:
		return fmt.Errorf("%w: invalid external moderation egress mode", ErrInvalidConfig)
	}
	if ep.TimeoutMs < 200 || ep.TimeoutMs > 15000 || ep.Priority < 0 || ep.Priority > 1000 || ep.Weight < 1 || ep.Weight > 1000 {
		return fmt.Errorf("%w: moderation timeout_ms must be 200–15000, priority 0–1000, and weight 1–1000", ErrInvalidConfig)
	}
	return nil
}

func (g GuardrailsSettings) EffectiveExternalEndpoints() []GuardrailsExternalEndpoint {
	if len(g.ExternalEndpoints) > 0 {
		var endpoints []GuardrailsExternalEndpoint
		for _, ep := range g.ExternalEndpoints {
			if ep.Enabled {
				endpoints = append(endpoints, ep.Normalized())
			}
		}
		slices.SortStableFunc(endpoints, func(a, b GuardrailsExternalEndpoint) int { return a.Priority - b.Priority })
		return endpoints
	}
	if strings.TrimSpace(g.ExternalURL) == "" {
		return nil
	}
	provider := g.ExternalProvider
	if provider == "" {
		provider = GuardrailsOpenAIModeration
	}
	ep := GuardrailsExternalEndpoint{
		ID: LegacyGuardrailsEndpointID, Name: "Legacy default", Enabled: true,
		URL: g.ExternalURL, Provider: provider, Model: g.ExternalModel, APIKey: g.ExternalAPIKey,
		HasAPIKey: g.HasExternalAPIKey, TimeoutMs: max(0, g.ExternalTimeoutMs), Priority: 10,
		BlockControversial: g.BlockControversial, keyFingerprint: g.externalKeyFingerprint,
	}
	return []GuardrailsExternalEndpoint{ep.Normalized()}
}

// WithoutAPIKey keeps an internal identity for detecting credential changes in saved settings.
func (ep GuardrailsExternalEndpoint) WithoutAPIKey() GuardrailsExternalEndpoint {
	if ep.APIKey != "" {
		ep.keyFingerprint = sha256.Sum256([]byte(ep.APIKey))
		ep.HasAPIKey = true
	}
	ep.APIKey = ""
	return ep
}

func (g GuardrailsSettings) WithoutAPIKeys() GuardrailsSettings {
	if key := strings.TrimSpace(g.ExternalAPIKey); key != "" {
		g.externalKeyFingerprint = sha256.Sum256([]byte(key))
	}
	g.ExternalAPIKey = ""
	g.ExternalEndpoints = slices.Clone(g.ExternalEndpoints)
	for i, ep := range g.ExternalEndpoints {
		g.ExternalEndpoints[i] = ep.WithoutAPIKey()
	}
	return g
}
