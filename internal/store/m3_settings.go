package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type storedS3Config struct {
	Enabled         bool   `json:"enabled"`
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessEnc string `json:"secret_access_key_enc"`
	ForcePathStyle  bool   `json:"force_path_style"`
	SignedURLTTLSec int    `json:"signed_url_ttl_sec,omitempty"`
	RetentionDays   int    `json:"retention_days,omitempty"`
	MaxStageBytes   int64  `json:"max_stage_bytes,omitempty"`
	ScheduleHours   int    `json:"schedule_hours,omitempty"`
}

func (s *Store) loadS3Setting(ctx context.Context, key string, includeSecret bool) (domain.S3Config, error) {
	return s.loadS3SettingFrom(ctx, s.db, key, includeSecret)
}

func (s *Store) loadS3SettingFrom(ctx context.Context, db rowReader, key string, includeSecret bool) (domain.S3Config, error) {
	var raw string
	err := db.QueryRowContext(ctx, s.rebind(`SELECT value_json FROM settings WHERE key = ?`), key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.S3Config{ForcePathStyle: true}.Normalized(), nil
	}
	if err != nil {
		return domain.S3Config{}, err
	}
	var st storedS3Config
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return domain.S3Config{}, fmt.Errorf("decode %s settings: %w", key, err)
	}
	out := domain.S3Config{
		Enabled:         st.Enabled,
		Endpoint:        st.Endpoint,
		Region:          st.Region,
		Bucket:          st.Bucket,
		Prefix:          st.Prefix,
		AccessKeyID:     st.AccessKeyID,
		HasSecret:       st.SecretAccessEnc != "",
		ForcePathStyle:  st.ForcePathStyle,
		SignedURLTTLSec: st.SignedURLTTLSec,
		RetentionDays:   st.RetentionDays,
		MaxStageBytes:   st.MaxStageBytes,
		ScheduleHours:   st.ScheduleHours,
	}.Normalized()
	if includeSecret && st.SecretAccessEnc != "" {
		plain, err := s.decryptSecret(st.SecretAccessEnc)
		if err != nil {
			return domain.S3Config{}, err
		}
		out.SecretAccessKey = plain
	}
	return out, nil
}

func (s *Store) saveS3Setting(ctx context.Context, key string, actor domain.Actor, cfg domain.S3Config, keepSecret bool) (domain.S3Config, error) {
	existing, err := s.loadS3Setting(ctx, key, true)
	if err != nil {
		return domain.S3Config{}, err
	}
	cfg = cfg.Normalized()
	if keepSecret {
		cfg.SecretAccessKey = existing.SecretAccessKey
	}
	if err := cfg.Validate(); err != nil {
		return domain.S3Config{}, err
	}
	enc, err := s.encryptSecret(cfg.SecretAccessKey)
	if err != nil {
		return domain.S3Config{}, err
	}
	payload, err := json.Marshal(storedS3Config{
		Enabled:         cfg.Enabled,
		Endpoint:        cfg.Endpoint,
		Region:          cfg.Region,
		Bucket:          cfg.Bucket,
		Prefix:          cfg.Prefix,
		AccessKeyID:     cfg.AccessKeyID,
		SecretAccessEnc: enc,
		ForcePathStyle:  cfg.ForcePathStyle,
		SignedURLTTLSec: cfg.SignedURLTTLSec,
		RetentionDays:   cfg.RetentionDays,
		MaxStageBytes:   cfg.MaxStageBytes,
		ScheduleHours:   cfg.ScheduleHours,
	})
	if err != nil {
		return domain.S3Config{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.S3Config{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO settings (key, value_json, revision, updated_by, updated_at)
		VALUES (?, ?, 1, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value_json = excluded.value_json,
			revision = settings.revision + 1,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`), key, string(payload), actor.UserID, now); err != nil {
		return domain.S3Config{}, err
	}
	if err := s.audit(ctx, tx, actor, "settings."+key+".update", key, map[string]any{
		"enabled":    cfg.Enabled,
		"endpoint":   cfg.Endpoint,
		"bucket":     cfg.Bucket,
		"prefix":     cfg.Prefix,
		"has_secret": enc != "",
	}); err != nil {
		return domain.S3Config{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.S3Config{}, err
	}
	return s.loadS3Setting(ctx, key, false)
}

func (s *Store) MediaS3Settings(ctx context.Context, includeSecret bool) (domain.S3Config, error) {
	return s.loadS3Setting(ctx, "media_s3", includeSecret)
}

func (s *Store) SaveMediaS3Settings(ctx context.Context, actor domain.Actor, cfg domain.S3Config, keepSecret bool) (domain.S3Config, error) {
	return s.saveS3Setting(ctx, "media_s3", actor, cfg, keepSecret)
}

func (s *Store) BackupS3Settings(ctx context.Context, includeSecret bool) (domain.S3Config, error) {
	return s.loadS3Setting(ctx, "backup_s3", includeSecret)
}

func (s *Store) SaveBackupS3Settings(ctx context.Context, actor domain.Actor, cfg domain.S3Config, keepSecret bool) (domain.S3Config, error) {
	return s.saveS3Setting(ctx, "backup_s3", actor, cfg, keepSecret)
}

type storedGuardrailsSettings struct {
	ExternalProvider    *string  `json:"external_provider,omitempty"`
	ExternalStage       *string  `json:"external_stage,omitempty"`
	CheckLatestUserOnly *bool    `json:"check_latest_user_only,omitempty"`
	CacheTTLSec         *int     `json:"cache_ttl_sec,omitempty"`
	BlockControversial  *bool    `json:"block_controversial,omitempty"`
	Mode                string   `json:"mode"`
	FailurePolicy       string   `json:"failure_policy"`
	ExternalURL         string   `json:"external_url,omitempty"`
	ExternalModel       string   `json:"external_model,omitempty"`
	ExternalAPIKeyEnc   string   `json:"external_api_key_enc,omitempty"`
	ExternalTimeoutMs   int      `json:"external_timeout_ms,omitempty"`
	ExemptTiers         []string `json:"exempt_tiers,omitempty"`
	ExemptModels        []string `json:"exempt_models,omitempty"`
}

func (s *Store) GuardrailsSettingsWithSecret(ctx context.Context, includeSecret bool) (domain.GuardrailsSettings, error) {
	return readHotConfig(ctx, s.hot, hotGuardrails, hotKey{option: includeSecret}, cloneHotGuardrails, func() (domain.GuardrailsSettings, error) {
		return s.loadGuardrailsSettingFrom(ctx, s.db, includeSecret)
	})
}

func (s *Store) loadGuardrailsSettingFrom(ctx context.Context, db rowReader, includeSecret bool) (domain.GuardrailsSettings, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = 'guardrails'`).Scan(&raw)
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
	if err := out.Validate(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	return out, nil
}

func (s *Store) SaveGuardrailsSettingsWithSecret(ctx context.Context, actor domain.Actor, cfg domain.GuardrailsSettings, keepKey bool) (domain.GuardrailsSettings, error) {
	existing, err := s.loadGuardrailsSettingFrom(ctx, s.db, true)
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if cfg.ExternalTimeoutMs <= 0 {
		cfg.ExternalTimeoutMs = 2000
	}
	cfg.ExternalURL = strings.TrimSpace(cfg.ExternalURL)
	cfg.ExternalModel = strings.TrimSpace(cfg.ExternalModel)
	if keepKey {
		cfg.ExternalAPIKey = ""
		if sameGuardrailsOrigin(existing.ExternalURL, cfg.ExternalURL) {
			cfg.ExternalAPIKey = existing.ExternalAPIKey
		}
	}
	normalizeGuardrailsExternal(&cfg)
	if err := cfg.Validate(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	encKey, payload, err := s.guardrailsSettingPayload(cfg)
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.GuardrailsSettings{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO settings (key, value_json, revision, updated_by, updated_at)
		VALUES ('guardrails', ?, 1, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value_json = excluded.value_json,
			revision = settings.revision + 1,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`), payload, actor.UserID, now); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if err := s.audit(ctx, tx, actor, "settings.guardrails.update", "guardrails", map[string]any{
		"mode":                   cfg.Mode,
		"failure_policy":         cfg.FailurePolicy,
		"external_url":           cfg.ExternalURL,
		"external_model":         cfg.ExternalModel,
		"has_external_key":       encKey != "",
		"external_timeout_ms":    cfg.ExternalTimeoutMs,
		"external_provider":      cfg.ExternalProvider,
		"external_stage":         cfg.ExternalStage,
		"check_latest_user_only": cfg.CheckLatestUserOnly,
		"cache_ttl_sec":          cfg.CacheTTLSec,
		"block_controversial":    cfg.BlockControversial,
		"exempt_tiers":           cfg.ExemptTiers,
		"exempt_models":          cfg.ExemptModels,
	}); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.GuardrailsSettings{}, err
	}
	s.invalidateHot(hotGuardrails)
	return s.GuardrailsSettingsWithSecret(ctx, false)
}

func sameGuardrailsOrigin(a, b string) bool {
	first, firstErr := url.Parse(a)
	second, secondErr := url.Parse(b)
	return firstErr == nil && secondErr == nil && first.Scheme == second.Scheme && strings.EqualFold(first.Host, second.Host)
}

func normalizeGuardrailsExternal(cfg *domain.GuardrailsSettings) {
	if cfg.ExternalProvider == "" {
		cfg.ExternalProvider = domain.GuardrailsOpenAIModeration
	}
	if cfg.ExternalStage == "" {
		cfg.ExternalStage = domain.GuardrailsPreOnly
	}
}
