package domain

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	GuardrailsOff     = "off"
	GuardrailsShadow  = "shadow"
	GuardrailsEnforce = "enforce"

	GuardrailsFailOpen   = "fail_open"
	GuardrailsFailClosed = "fail_closed"

	GuardrailsOpenAIModeration = "openai_moderation"
	GuardrailsOpenAIChatGuard  = "openai_chat_guard"
	GuardrailsCustomClassifier = "custom_classifier"

	GuardrailsPreOnly   = "pre_only"
	GuardrailsPostAsync = "pre_and_post_async"
	GuardrailsPostSync  = "pre_and_post_sync"
)

type GuardrailsSettings struct {
	Revision               int64                        `json:"-"`
	RuleCategories         []string                     `json:"rule_categories,omitempty"`
	ExternalEndpoints      []GuardrailsExternalEndpoint `json:"external_endpoints,omitempty"`
	externalKeyFingerprint [32]byte
	Mode                   string   `json:"mode"`
	FailurePolicy          string   `json:"failure_policy"`
	ExternalURL            string   `json:"external_url,omitempty"`
	ExternalModel          string   `json:"external_model,omitempty"`
	ExternalAPIKey         string   `json:"-"`
	HasExternalAPIKey      bool     `json:"has_external_api_key,omitempty"`
	ExternalTimeoutMs      int      `json:"external_timeout_ms,omitempty"`
	ExternalProvider       string   `json:"external_provider"`
	ExternalStage          string   `json:"external_stage"`
	CheckLatestUserOnly    bool     `json:"check_latest_user_only"`
	CacheTTLSec            int      `json:"cache_ttl_sec"`
	BlockControversial     bool     `json:"block_controversial"`
	ExemptTiers            []string `json:"exempt_tiers,omitempty"`
	ExemptModels           []string `json:"exempt_models,omitempty"`
}

func DefaultGuardrailsSettings() GuardrailsSettings {
	return GuardrailsSettings{
		Mode:                GuardrailsOff,
		FailurePolicy:       GuardrailsFailOpen,
		ExternalTimeoutMs:   2000,
		ExternalProvider:    GuardrailsOpenAIModeration,
		ExternalStage:       GuardrailsPreOnly,
		CheckLatestUserOnly: true,
		CacheTTLSec:         300,
	}
}

func (g GuardrailsSettings) Validate() error {
	switch g.Mode {
	case GuardrailsOff, GuardrailsShadow, GuardrailsEnforce:
	default:
		return fmt.Errorf("%w: guardrails mode must be off, shadow, or enforce", ErrInvalidConfig)
	}
	switch g.FailurePolicy {
	case GuardrailsFailOpen, GuardrailsFailClosed:
	default:
		return fmt.Errorf("%w: guardrails failure_policy must be fail_open or fail_closed", ErrInvalidConfig)
	}
	if ep := strings.TrimSpace(g.ExternalURL); ep != "" {
		u, err := url.Parse(ep)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("%w: valid http/https external moderation url required", ErrInvalidConfig)
		}
	}
	if g.ExternalTimeoutMs < 0 || g.ExternalTimeoutMs > 10_000 {
		return fmt.Errorf("%w: external_timeout_ms must be between 0 and 10000", ErrInvalidConfig)
	}
	switch g.ExternalProvider {
	case "", GuardrailsOpenAIModeration, GuardrailsOpenAIChatGuard, GuardrailsCustomClassifier:
	default:
		return fmt.Errorf("%w: invalid guardrails external_provider", ErrInvalidConfig)
	}
	switch g.ExternalStage {
	case "", GuardrailsPreOnly, GuardrailsPostAsync, GuardrailsPostSync:
	default:
		return fmt.Errorf("%w: invalid guardrails external_stage", ErrInvalidConfig)
	}
	if g.CacheTTLSec < 0 || g.CacheTTLSec > 3600 {
		return fmt.Errorf("%w: cache_ttl_sec must be between 0 and 3600", ErrInvalidConfig)
	}
	if _, err := NormalizeGuardrailCategories(g.RuleCategories); err != nil {
		return err
	}
	return validateGuardrailsEndpoints(g.ExternalEndpoints)
}

type PaymuxSettings struct {
	CurrencyUnits map[Currency]int64 `json:"currency_units,omitempty"`
	Enabled       bool               `json:"enabled"`
	Endpoint      string             `json:"endpoint"`
	Secret        string             `json:"-"`
	HasSecret     bool               `json:"has_secret"`
}

func (p PaymuxSettings) Validate() error {
	for currency, unit := range p.CurrencyUnits {
		if !currency.Valid() || unit <= 0 || unit > 1000000 || 1000000%unit != 0 {
			return ErrInvalidConfig
		}
	}
	ep := strings.TrimSpace(p.Endpoint)
	if !p.Enabled && ep == "" {
		return nil
	}
	u, err := url.Parse(ep)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: valid http/https paymux endpoint required", ErrInvalidConfig)
	}
	if p.Enabled && strings.TrimSpace(p.Secret) == "" {
		return fmt.Errorf("%w: paymux webhook secret required when enabled", ErrInvalidConfig)
	}
	return nil
}

type PaymentOrder struct {
	ID           string     `json:"id"`
	UserID       string     `json:"user_id"`
	Kind         string     `json:"kind"`
	PlanID       *string    `json:"plan_id,omitempty"`
	PlanRevision *int64     `json:"plan_revision,omitempty"`
	AmountMicro  int64      `json:"amount_micro"`
	Currency     Currency   `json:"currency"`
	Status       string     `json:"status"`
	ProviderRef  *string    `json:"provider_ref,omitempty"`
	CheckoutURL  *string    `json:"checkout_url,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	PaidAt       *time.Time `json:"paid_at,omitempty"`
}

type PaymentWebhookPayload struct {
	EventID     string    `json:"event_id"`
	OrderID     string    `json:"order_id"`
	Status      string    `json:"status"`
	AmountMicro int64     `json:"amount_micro"`
	Currency    Currency  `json:"currency"`
	ProviderRef string    `json:"provider_ref"`
	PaidAt      time.Time `json:"paid_at"`
}
