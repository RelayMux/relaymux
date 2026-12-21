package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

type storedGuardrailsEndpoint struct {
	domain.GuardrailsExternalEndpoint
	APIKeyEnc string `json:"api_key_enc,omitempty"`
}

type storedGuardrailsSettings struct {
	RuleCategories      []string                   `json:"rule_categories,omitempty"`
	ExternalEndpoints   []storedGuardrailsEndpoint `json:"external_endpoints,omitempty"`
	ExternalProvider    *string                    `json:"external_provider,omitempty"`
	ExternalStage       *string                    `json:"external_stage,omitempty"`
	CheckLatestUserOnly *bool                      `json:"check_latest_user_only,omitempty"`
	CacheTTLSec         *int                       `json:"cache_ttl_sec,omitempty"`
	BlockControversial  *bool                      `json:"block_controversial,omitempty"`
	Mode                string                     `json:"mode"`
	FailurePolicy       string                     `json:"failure_policy"`
	ExternalURL         string                     `json:"external_url,omitempty"`
	ExternalModel       string                     `json:"external_model,omitempty"`
	ExternalAPIKeyEnc   string                     `json:"external_api_key_enc,omitempty"`
	ExternalTimeoutMs   int                        `json:"external_timeout_ms,omitempty"`
	ExemptTiers         []string                   `json:"exempt_tiers,omitempty"`
	ExemptModels        []string                   `json:"exempt_models,omitempty"`
}

func (s *Store) GuardrailsSettingsWithSecret(ctx context.Context, includeSecret bool) (domain.GuardrailsSettings, error) {
	return readHotConfig(ctx, s.hot, hotGuardrails, hotKey{option: includeSecret}, cloneHotGuardrails, func() (domain.GuardrailsSettings, error) {
		return s.loadGuardrailsSettingFrom(ctx, s.db, includeSecret)
	})
}

func (s *Store) loadGuardrailsSettingFrom(ctx context.Context, db rowReader, includeSecret bool) (domain.GuardrailsSettings, error) {
	var raw string
	var revision int64
	err := db.QueryRowContext(ctx, `SELECT value_json, revision FROM settings WHERE key = 'guardrails'`).Scan(&raw, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultGuardrailsSettings(), nil
	}
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	var st storedGuardrailsSettings
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return domain.GuardrailsSettings{}, fmt.Errorf("decode guardrails settings: %w", err)
	}
	timeoutMs := st.ExternalTimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = 2000
	}
	out := domain.GuardrailsSettings{
		Revision:          revision,
		RuleCategories:    st.RuleCategories,
		Mode:              st.Mode,
		FailurePolicy:     st.FailurePolicy,
		ExternalURL:       strings.TrimSpace(st.ExternalURL),
		ExternalModel:     strings.TrimSpace(st.ExternalModel),
		HasExternalAPIKey: st.ExternalAPIKeyEnc != "",
		ExternalTimeoutMs: timeoutMs,
		ExemptTiers:       st.ExemptTiers,
		ExemptModels:      st.ExemptModels,
	}
	defaults := domain.DefaultGuardrailsSettings()
	out.ExternalProvider = defaults.ExternalProvider
	out.ExternalStage = defaults.ExternalStage
	out.CheckLatestUserOnly = defaults.CheckLatestUserOnly
	out.CacheTTLSec = defaults.CacheTTLSec
	copyPatch(&out.ExternalProvider, st.ExternalProvider)
	copyPatch(&out.ExternalStage, st.ExternalStage)
	copyPatch(&out.CheckLatestUserOnly, st.CheckLatestUserOnly)
	copyPatch(&out.CacheTTLSec, st.CacheTTLSec)
	copyPatch(&out.BlockControversial, st.BlockControversial)
	normalizeGuardrailsExternal(&out)
	if includeSecret && st.ExternalAPIKeyEnc != "" {
		plain, err := s.decryptSecret(st.ExternalAPIKeyEnc)
		if err != nil {
			return domain.GuardrailsSettings{}, err
		}
		out.ExternalAPIKey = plain
	}
	for _, stored := range st.ExternalEndpoints {
		ep := stored.GuardrailsExternalEndpoint.Normalized()
		ep.HasAPIKey = stored.APIKeyEnc != ""
		if includeSecret && ep.HasAPIKey {
			ep.APIKey, err = s.decryptSecret(stored.APIKeyEnc)
			if err != nil {
				return domain.GuardrailsSettings{}, err
			}
		}
		out.ExternalEndpoints = append(out.ExternalEndpoints, ep)
	}
	if err := out.Validate(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	return out, nil
}

func (s *Store) SaveGuardrailsSettingsWithSecret(ctx context.Context, actor domain.Actor, cfg domain.GuardrailsSettings, keepKey bool) (domain.GuardrailsSettings, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.lockGuardrailsSettingsTx(ctx, tx); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	existing, err := s.loadGuardrailsSettingFrom(ctx, tx, true)
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	cfg.Revision = existing.Revision
	cfg.ExternalURL = strings.TrimSpace(cfg.ExternalURL)
	cfg.ExternalModel = strings.TrimSpace(cfg.ExternalModel)
	if keepKey {
		cfg.ExternalAPIKey = ""
		if sameGuardrailsOrigin(existing.ExternalURL, cfg.ExternalURL) {
			cfg.ExternalAPIKey = existing.ExternalAPIKey
		}
	}
	cfg.ExternalEndpoints = slices.Clone(cfg.ExternalEndpoints)
	mergeGuardrailsEndpointKeys(cfg.ExternalEndpoints, existing.ExternalEndpoints, nil)
	if err := normalizeGuardrailsSettingForSave(&cfg); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if err := cfg.Validate(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if err := s.writeGuardrailsSettingTx(ctx, tx, actor, &cfg); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	s.invalidateHot(hotGuardrails)
	return cfg.WithoutAPIKeys(), nil
}

func sameGuardrailsOrigin(a, b string) bool {
	first, firstErr := url.Parse(a)
	second, secondErr := url.Parse(b)
	if firstErr != nil || secondErr != nil || first.Scheme != second.Scheme || !strings.EqualFold(first.Hostname(), second.Hostname()) {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		switch u.Scheme {
		case "https":
			return "443"
		case "http":
			return "80"
		}
		return ""
	}
	return port(first) == port(second)
}

func normalizeGuardrailsExternal(cfg *domain.GuardrailsSettings) {
	if cfg.ExternalProvider == "" {
		cfg.ExternalProvider = domain.GuardrailsOpenAIModeration
	}
	if cfg.ExternalStage == "" {
		cfg.ExternalStage = domain.GuardrailsPreOnly
	}
}

// Serialize read-merge-write even before the settings row exists on PostgreSQL.
// SQLite already serializes transactions on the store's single connection.
func (s *Store) lockGuardrailsSettingsTx(ctx context.Context, tx *sql.Tx) error {
	if s.driver != DriverPostgres {
		return nil
	}
	const guardrailsAdvisoryLockKey int64 = 0x524D313067756172
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, guardrailsAdvisoryLockKey)
	return err
}

func normalizeGuardrailsSettingForSave(cfg *domain.GuardrailsSettings) error {
	normalizeGuardrailsExternal(cfg)
	if cfg.ExternalTimeoutMs <= 0 {
		cfg.ExternalTimeoutMs = 2000
	}
	var err error
	cfg.RuleCategories, err = domain.NormalizeGuardrailCategories(cfg.RuleCategories)
	return err
}

func mergeGuardrailsEndpointKeys(next, existing []domain.GuardrailsExternalEndpoint, clearKeys []bool) {
	old := make(map[string]domain.GuardrailsExternalEndpoint, len(existing))
	ids := make(map[string]bool, len(existing)+len(next))
	for _, ep := range existing {
		old[ep.ID], ids[ep.ID] = ep, true
	}
	for i, ep := range next {
		next[i] = ep.Normalized()
		ids[next[i].ID] = true
	}
	for i, ep := range next {
		if ep.ID == "" {
			for ep.ID = newID("gep"); ids[ep.ID]; ep.ID = newID("gep") {
			}
		}
		ids[ep.ID] = true
		switch {
		case len(clearKeys) > 0 && clearKeys[i]:
			ep.APIKey = ""
		case ep.APIKey == "":
			if previous, ok := old[ep.ID]; ok && sameGuardrailsOrigin(previous.URL, ep.URL) {
				ep.APIKey = previous.APIKey
			}
		}
		ep.HasAPIKey = ep.APIKey != ""
		next[i] = ep
	}
}

func (s *Store) writeGuardrailsSettingTx(ctx context.Context, tx *sql.Tx, actor domain.Actor, cfg *domain.GuardrailsSettings) error {
	encKey, payload, err := s.guardrailsSettingPayload(*cfg)
	if err != nil {
		return err
	}
	cfg.HasExternalAPIKey = encKey != ""
	detail := map[string]any{
		"mode":                    cfg.Mode,
		"failure_policy":          cfg.FailurePolicy,
		"rule_category_count":     len(cfg.RuleCategories),
		"external_endpoint_count": len(cfg.ExternalEndpoints),
		"has_external_key":        cfg.HasExternalAPIKey,
	}
	if err := s.writeSimpleSettingTx(ctx, tx, actor, "guardrails", payload, "settings.guardrails.update", detail); err != nil {
		return err
	}
	cfg.Revision++
	return nil
}

func mergeGuardrailsPatch(cur domain.GuardrailsSettings, p *domain.GuardrailsSettingsPatch) (domain.GuardrailsSettings, error) {
	next := cur
	copyPatch(&next.Mode, p.Mode)
	copyPatch(&next.FailurePolicy, p.FailurePolicy)
	copyPatch(&next.ExternalURL, p.ExternalURL)
	copyPatch(&next.ExternalModel, p.ExternalModel)
	copyPatch(&next.ExternalAPIKey, p.ExternalAPIKey)
	copyPatch(&next.ExternalTimeoutMs, p.ExternalTimeoutMs)
	copyPatch(&next.ExternalProvider, p.ExternalProvider)
	copyPatch(&next.ExternalStage, p.ExternalStage)
	copyPatch(&next.CheckLatestUserOnly, p.CheckLatestUserOnly)
	copyPatch(&next.CacheTTLSec, p.CacheTTLSec)
	copyPatch(&next.BlockControversial, p.BlockControversial)
	copyPatch(&next.ExemptTiers, p.ExemptTiers)
	copyPatch(&next.ExemptModels, p.ExemptModels)
	next.ExternalURL = strings.TrimSpace(next.ExternalURL)
	next.ExternalModel = strings.TrimSpace(next.ExternalModel)
	if p.ExternalAPIKey == nil && !sameGuardrailsOrigin(cur.ExternalURL, next.ExternalURL) {
		next.ExternalAPIKey = ""
	}
	copyPatch(&next.RuleCategories, p.RuleCategories)
	if p.ExternalEndpoints != nil {
		patches := *p.ExternalEndpoints
		if len(patches) > 16 {
			return next, fmt.Errorf("%w: at most 16 external moderation endpoints are allowed", domain.ErrInvalidConfig)
		}
		next.ExternalEndpoints = make([]domain.GuardrailsExternalEndpoint, len(patches))
		clearKeys := make([]bool, len(patches))
		for i, patch := range patches {
			ep := patch.GuardrailsExternalEndpoint.Normalized()
			ep.Priority = 10
			copyPatch(&ep.TimeoutMs, patch.TimeoutMs)
			copyPatch(&ep.Priority, patch.Priority)
			copyPatch(&ep.Weight, patch.Weight)
			if err := ep.Validate(); err != nil {
				return next, err
			}
			ep.APIKey = ""
			copyPatch(&ep.APIKey, patch.APIKey)
			next.ExternalEndpoints[i], clearKeys[i] = ep, patch.ClearAPIKey
		}
		mergeGuardrailsEndpointKeys(next.ExternalEndpoints, cur.ExternalEndpoints, clearKeys)
	}
	err := normalizeGuardrailsSettingForSave(&next)
	return next, err
}

func (s *Store) guardrailsSettingPayload(cfg domain.GuardrailsSettings) (string, string, error) {
	encKey, err := s.encryptSecret(cfg.ExternalAPIKey)
	if err != nil {
		return "", "", err
	}
	var endpoints []storedGuardrailsEndpoint
	for _, ep := range cfg.ExternalEndpoints {
		encrypted, err := s.encryptSecret(ep.APIKey)
		if err != nil {
			return "", "", err
		}
		ep.APIKey, ep.HasAPIKey = "", false
		endpoints = append(endpoints, storedGuardrailsEndpoint{GuardrailsExternalEndpoint: ep, APIKeyEnc: encrypted})
	}
	payload, err := json.Marshal(storedGuardrailsSettings{
		RuleCategories:      cfg.RuleCategories,
		ExternalEndpoints:   endpoints,
		ExternalProvider:    &cfg.ExternalProvider,
		ExternalStage:       &cfg.ExternalStage,
		CheckLatestUserOnly: &cfg.CheckLatestUserOnly,
		CacheTTLSec:         &cfg.CacheTTLSec,
		BlockControversial:  &cfg.BlockControversial,
		Mode:                cfg.Mode,
		FailurePolicy:       cfg.FailurePolicy,
		ExternalURL:         cfg.ExternalURL,
		ExternalModel:       cfg.ExternalModel,
		ExternalAPIKeyEnc:   encKey,
		ExternalTimeoutMs:   cfg.ExternalTimeoutMs,
		ExemptTiers:         cfg.ExemptTiers,
		ExemptModels:        cfg.ExemptModels,
	})
	if err != nil {
		return "", "", err
	}
	return encKey, string(payload), nil
}
