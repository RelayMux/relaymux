package domain

import (
	"slices"
	"testing"
)

func TestM102EffectiveExternalEndpoints(t *testing.T) {
	cfg := DefaultGuardrailsSettings()
	cfg.ExternalURL, cfg.ExternalAPIKey = "https://moderation.example.test/check", "fixture"
	cfg.ExternalProvider, cfg.ExternalModel = GuardrailsOpenAIChatGuard, "fixture-model"
	cfg.ExternalTimeoutMs, cfg.BlockControversial = 750, true
	legacy := cfg.EffectiveExternalEndpoints()
	if len(legacy) != 1 || legacy[0].ID != LegacyGuardrailsEndpointID || legacy[0].URL != cfg.ExternalURL || legacy[0].APIKey != cfg.ExternalAPIKey ||
		legacy[0].Provider != cfg.ExternalProvider || legacy[0].Model != cfg.ExternalModel || legacy[0].TimeoutMs != 750 || !legacy[0].BlockControversial ||
		legacy[0].EgressMode != EgressDirect || legacy[0].Priority != 10 || legacy[0].Weight != 100 {
		t.Fatal("legacy endpoint did not inherit its settings")
	}
	cfg.ExternalEndpoints = []GuardrailsExternalEndpoint{
		{ID: "backup", Priority: 10, Enabled: true},
		{ID: "disabled", Priority: 0, Enabled: false},
		{ID: "primary-1", Priority: 0, Enabled: true},
		{ID: "primary-2", Priority: 0, Enabled: true},
	}
	var ids []string
	for _, ep := range cfg.EffectiveExternalEndpoints() {
		ids = append(ids, ep.ID)
	}
	if !slices.Equal(ids, []string{"primary-1", "primary-2", "backup"}) || cfg.ExternalEndpoints[0].ID != "backup" {
		t.Fatalf("effective endpoints are not stably ordered: %v", ids)
	}
	cfg.ExternalEndpoints = cfg.ExternalEndpoints[1:2]
	if len(cfg.EffectiveExternalEndpoints()) != 0 {
		t.Fatal("an explicitly disabled pool reactivated the legacy endpoint")
	}
}
