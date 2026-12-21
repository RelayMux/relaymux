package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM102GuardrailsStore(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testM102GuardrailsStore(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { testM102GuardrailsStore(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func testM102GuardrailsStore(t *testing.T, st *Store) {
	ctx, actor := t.Context(), domain.Actor{UserID: "fixture"}
	read := func(secret bool) domain.GuardrailsSettings {
		t.Helper()
		cfg, err := st.GuardrailsSettingsWithSecret(ctx, secret)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	save := func(p domain.GuardrailsSettingsPatch) domain.GuardrailsSettings {
		t.Helper()
		snap, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{Guardrails: &p})
		if err != nil {
			t.Fatal(err)
		}
		return snap.Guardrails
	}
	if start := read(false); len(start.RuleCategories) != 0 || len(start.EffectiveExternalEndpoints()) != 0 {
		t.Fatal("new guardrails settings contain presets or endpoints")
	}
	categories := []string{"  风控　", "", " ", "风控", "Review", "review", strings.Repeat("测", 64)}
	if got := save(domain.GuardrailsSettingsPatch{RuleCategories: &categories}).RuleCategories; !slices.Equal(got, []string{"风控", "Review", "review", strings.Repeat("测", 64)}) {
		t.Fatalf("normalized categories = %q", got)
	}
	tooMany := make([]string, 65)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("category-%d", i)
	}
	for _, input := range [][]string{tooMany, {strings.Repeat("测", 65)}, {"x\x00y"}} {
		_, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{Guardrails: &domain.GuardrailsSettingsPatch{RuleCategories: &input}})
		if !errors.Is(err, domain.ErrInvalidConfig) || len(read(false).RuleCategories) != 4 {
			t.Fatalf("invalid categories changed stored settings: %v", err)
		}
	}
	rule, err := st.CreateGuardrailRule(ctx, actor, domain.GuardrailRule{Name: "Historical", Category: "风控", Kind: "keyword", Pattern: "review fixture", Scope: "both", Action: "enforce", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	categories = []string{}
	save(domain.GuardrailsSettingsPatch{RuleCategories: &categories})
	if got, err := st.ListGuardrailRules(ctx, true); err != nil || len(got) != 1 || got[0].ID != rule.ID || got[0].Category != "风控" {
		t.Fatalf("removing preset affected historical rule: %+v %v", got, err)
	}

	const key = "guardrails-fixture-write-only"
	secret := key
	endpoints := []domain.GuardrailsExternalEndpointPatch{{
		GuardrailsExternalEndpoint: domain.GuardrailsExternalEndpoint{
			Name: "Primary", URL: "https://guard.example.test/path", Provider: domain.GuardrailsOpenAIModeration, Enabled: true,
		},
		APIKey: &secret,
	}}
	patch := domain.GuardrailsSettingsPatch{ExternalEndpoints: &endpoints}
	ep := save(patch).ExternalEndpoints[0]
	if !strings.HasPrefix(ep.ID, "gep_") || ep.APIKey != "" || !ep.HasAPIKey || ep.TimeoutMs != 2000 || ep.Priority != 10 || ep.Weight != 100 || ep.EgressMode != domain.EgressDirect {
		t.Fatalf("invalid saved endpoint metadata, ID = %q", ep.ID)
	}
	var raw string
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key = 'guardrails'").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored storedGuardrailsSettings
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || len(stored.ExternalEndpoints) != 1 || stored.ExternalEndpoints[0].APIKeyEnc == "" || strings.Contains(raw, key) {
		t.Fatal("endpoint credential was not stored exclusively as ciphertext")
	}
	logs, err := st.ListAuditLogs(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := json.Marshal(logs)
	if err != nil || strings.Contains(string(audit), key) || strings.Contains(string(audit), "guard.example.test") || !strings.Contains(string(audit), "external_endpoint_count") {
		t.Fatal("guardrails audit requires redacted counts")
	}

	if got := read(false).ExternalEndpoints[0]; got.APIKey != "" || !got.HasAPIKey {
		t.Fatal("redacted read leaked or misreported the credential")
	}
	loaded := read(true)
	if loaded.ExternalEndpoints[0].APIKey != key {
		t.Fatal("could not load encrypted endpoint credential")
	}
	loaded.ExternalEndpoints[0].APIKey = "tampered"
	loaded.ExternalEndpoints[0].Name = "tampered"
	if got := read(true).ExternalEndpoints[0]; got.APIKey != key || got.Name != "Primary" {
		t.Fatal("endpoint slice aliases the hot config cache")
	}

	blank := " "
	endpoints[0].ID, endpoints[0].URL, endpoints[0].APIKey = ep.ID, "https://GUARD.example.test:443/new-path", &blank
	if saved := save(patch).ExternalEndpoints[0]; saved.APIKey != "" || !saved.HasAPIKey || read(true).ExternalEndpoints[0].APIKey != key {
		t.Fatal("same-origin update did not preserve the credential")
	}
	endpoints[0].URL = "https://other.example.test/new-path"
	if saved := save(patch).ExternalEndpoints[0]; saved.HasAPIKey || read(true).ExternalEndpoints[0].APIKey != "" {
		t.Fatal("cross-origin update retained the credential")
	}
	endpoints[0].APIKey = &secret
	save(patch)
	endpoints[0].ClearAPIKey = true
	if saved := save(patch).ExternalEndpoints[0]; saved.HasAPIKey || read(true).ExternalEndpoints[0].APIKey != "" {
		t.Fatal("explicit clear did not take precedence")
	}
	cfg := read(true)
	cfg.RuleCategories = []string{"  direct save  "}
	cfg.ExternalEndpoints[0].APIKey = key
	cfg.ExternalEndpoints[0].ID = ""
	if saved, err := st.SaveGuardrailsSettingsWithSecret(ctx, actor, cfg, false); err != nil || !slices.Equal(saved.RuleCategories, []string{"direct save"}) ||
		saved.ExternalEndpoints[0].ID == ep.ID || !saved.ExternalEndpoints[0].HasAPIKey || saved.ExternalEndpoints[0].APIKey != "" {
		t.Fatalf("standalone save did not normalize and redact: %v", err)
	}
	if got := read(true); got.ExternalEndpoints[0].APIKey != key {
		t.Fatal("standalone save did not persist the credential")
	}
	got := read(false)
	got.RuleCategories[0] = "tampered"
	if read(false).RuleCategories[0] != "direct save" {
		t.Fatal("category slice aliases the hot config cache")
	}
}
