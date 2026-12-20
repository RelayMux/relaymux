package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) ConsoleConfig(ctx context.Context) (domain.ConsoleConfig, error) {
	return loadConsoleConfig(ctx, s.db)
}

func loadConsoleConfig(ctx context.Context, db rowReader) (domain.ConsoleConfig, error) {
	cfg := domain.DefaultConsoleConfig()
	var raw string
	err := db.QueryRowContext(ctx, "SELECT value_json FROM settings WHERE key = 'console_config'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return domain.ConsoleConfig{}, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return domain.ConsoleConfig{}, fmt.Errorf("decode console_config settings: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return domain.ConsoleConfig{}, err
	}
	return cfg, nil
}

func copyPatch[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

func mergeCommercePatch(cur domain.CommerceSettings, p *domain.CommerceSettingsPatch) domain.CommerceSettings {
	next := cur
	copyPatch(&next.BaseCurrency, p.BaseCurrency)
	copyPatch(&next.MarginFloorBPS, p.MarginFloorBPS)
	copyPatch(&next.SyncFX, p.SyncFX)
	return next
}

func mergeGuardrailsPatch(cur domain.GuardrailsSettings, p *domain.GuardrailsSettingsPatch) domain.GuardrailsSettings {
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
	normalizeGuardrailsExternal(&next)
	if next.ExternalTimeoutMs <= 0 {
		next.ExternalTimeoutMs = 2000
	}
	return next
}

func mergePaymuxPatch(cur domain.PaymuxSettings, p *domain.PaymuxSettingsPatch) domain.PaymuxSettings {
	next := cur
	copyPatch(&next.Enabled, p.Enabled)
	copyPatch(&next.Endpoint, p.Endpoint)
	copyPatch(&next.Secret, p.Secret)
	next.Endpoint = strings.TrimRight(strings.TrimSpace(next.Endpoint), "/")
	return next
}

func mergeS3Patch(cur domain.S3Config, p *domain.S3SettingsPatch) domain.S3Config {
	next := cur
	copyPatch(&next.Enabled, p.Enabled)
	copyPatch(&next.Endpoint, p.Endpoint)
	copyPatch(&next.Region, p.Region)
	copyPatch(&next.Bucket, p.Bucket)
	copyPatch(&next.Prefix, p.Prefix)
	copyPatch(&next.AccessKeyID, p.AccessKeyID)
	copyPatch(&next.SecretAccessKey, p.SecretAccessKey)
	copyPatch(&next.ForcePathStyle, p.ForcePathStyle)
	copyPatch(&next.SignedURLTTLSec, p.SignedURLTTLSec)
	copyPatch(&next.RetentionDays, p.RetentionDays)
	copyPatch(&next.MaxStageBytes, p.MaxStageBytes)
	copyPatch(&next.ScheduleHours, p.ScheduleHours)
	return next.Normalized()
}

func mergeConsolePatch(cur domain.ConsoleConfig, p *domain.ConsoleConfigPatch) domain.ConsoleConfig {
	next := cur
	copyPatch(&next.RegistrationEnabled, p.RegistrationEnabled)
	if p.PortalModules != nil {
		pm := p.PortalModules
		copyPatch(&next.PortalModules.Overview, pm.Overview)
		copyPatch(&next.PortalModules.Models, pm.Models)
		copyPatch(&next.PortalModules.Keys, pm.Keys)
		copyPatch(&next.PortalModules.Usage, pm.Usage)
		copyPatch(&next.PortalModules.Tasks, pm.Tasks)
		copyPatch(&next.PortalModules.Billing, pm.Billing)
		copyPatch(&next.PortalModules.Playground, pm.Playground)
	}
	if p.FAQItems != nil {
		items := normalizeConsoleFAQItems(*p.FAQItems)
		next.FAQItems = &items
	}
	if p.GatewayEndpoints != nil {
		endpoints := normalizeConsoleGatewayEndpoints(*p.GatewayEndpoints)
		next.GatewayEndpoints = &endpoints
	}
	return next
}

func (s *Store) SaveSettingsAtomic(ctx context.Context, actor domain.Actor, patch domain.SettingsAtomicPatch) (domain.SettingsSnapshot, error) {
	var snap domain.SettingsSnapshot
	if patch.IsEmpty() {
		return snap, domain.ErrInvalidConfig
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return snap, err
	}
	defer func() { _ = tx.Rollback() }()
	if patch.ConsoleConfig != nil {
		if err := s.lockConsoleConfigTx(ctx, tx); err != nil {
			return snap, err
		}
	}

	oldCommerce, err := loadCommerce(ctx, tx)
	if err != nil {
		return snap, err
	}
	oldGuardrails, err := s.loadGuardrailsSettingFrom(ctx, tx, true)
	if err != nil {
		return snap, err
	}
	oldPaymux, err := s.loadPaymuxSettingFrom(ctx, tx, true)
	if err != nil {
		return snap, err
	}
	oldMediaS3, err := s.loadS3SettingFrom(ctx, tx, "media_s3", true)
	if err != nil {
		return snap, err
	}
	oldBackupS3, err := s.loadS3SettingFrom(ctx, tx, "backup_s3", true)
	if err != nil {
		return snap, err
	}
	oldConsole, err := loadConsoleConfig(ctx, tx)
	if err != nil {
		return snap, err
	}

	nextCommerce, nextGuardrails, nextPaymux := oldCommerce, oldGuardrails, oldPaymux
	nextMediaS3, nextBackupS3, nextConsole := oldMediaS3, oldBackupS3, oldConsole
	if patch.Commerce != nil {
		nextCommerce = mergeCommercePatch(oldCommerce, patch.Commerce)
	}
	if patch.Guardrails != nil {
		nextGuardrails = mergeGuardrailsPatch(oldGuardrails, patch.Guardrails)
	}
	if patch.Paymux != nil {
		nextPaymux = mergePaymuxPatch(oldPaymux, patch.Paymux)
	}
	if patch.MediaS3 != nil {
		nextMediaS3 = mergeS3Patch(oldMediaS3, patch.MediaS3)
	}
	if patch.BackupS3 != nil {
		nextBackupS3 = mergeS3Patch(oldBackupS3, patch.BackupS3)
	}
	if patch.ConsoleConfig != nil {
		nextConsole = mergeConsolePatch(oldConsole, patch.ConsoleConfig)
	}

	// Phase A: validate every requested section before issuing any write.
	if patch.Commerce != nil {
		if err := nextCommerce.Validate(); err != nil {
			return snap, err
		}
		if patch.Commerce.Revision == nil || *patch.Commerce.Revision != oldCommerce.Revision {
			return snap, domain.ErrConflict
		}
		if oldCommerce.Revision > 0 && nextCommerce.BaseCurrency != oldCommerce.BaseCurrency {
			// Serialize a denomination change with the first ledger write on PostgreSQL.
			if s.driver == DriverPostgres {
				if _, err := tx.ExecContext(ctx, "LOCK TABLE ledger_entries, users, payment_orders IN SHARE ROW EXCLUSIVE MODE"); err != nil {
					return snap, err
				}
			}
			var locked bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_entries)
   OR EXISTS(SELECT 1 FROM users WHERE balance_micro <> 0 OR held_micro <> 0)
   OR EXISTS(SELECT 1 FROM payment_orders)`).Scan(&locked)
			if err != nil {
				return snap, err
			}
			if locked {
				return snap, fmt.Errorf("%w: ledger denomination is locked", domain.ErrConflict)
			}
		}
	}
	if patch.Guardrails != nil {
		if err := nextGuardrails.Validate(); err != nil {
			return snap, err
		}
	}
	if patch.Paymux != nil {
		if err := nextPaymux.Validate(); err != nil {
			return snap, err
		}
	}
	if patch.MediaS3 != nil {
		if err := nextMediaS3.Validate(); err != nil {
			return snap, err
		}
	}
	if patch.BackupS3 != nil {
		if err := nextBackupS3.Validate(); err != nil {
			return snap, err
		}
	}
	if patch.ConsoleConfig != nil {
		if err := nextConsole.Validate(); err != nil {
			return snap, err
		}
	}

	// Phase B: persist every requested section inside the same transaction.
	if patch.Commerce != nil {
		nextCommerce.Revision = oldCommerce.Revision + 1
		if err := s.writeCommerceTx(ctx, tx, actor, oldCommerce, nextCommerce); err != nil {
			return snap, err
		}
	}
	if patch.Guardrails != nil {
		encKey, payload, err := s.guardrailsSettingPayload(nextGuardrails)
		if err != nil {
			return snap, err
		}
		nextGuardrails.HasExternalAPIKey = encKey != ""
		if err := s.writeSimpleSettingTx(ctx, tx, actor, "guardrails", payload, "settings.guardrails.update", map[string]any{
			"mode":                   nextGuardrails.Mode,
			"failure_policy":         nextGuardrails.FailurePolicy,
			"external_url":           nextGuardrails.ExternalURL,
			"external_model":         nextGuardrails.ExternalModel,
			"has_external_key":       encKey != "",
			"external_timeout_ms":    nextGuardrails.ExternalTimeoutMs,
			"external_provider":      nextGuardrails.ExternalProvider,
			"external_stage":         nextGuardrails.ExternalStage,
			"check_latest_user_only": nextGuardrails.CheckLatestUserOnly,
			"cache_ttl_sec":          nextGuardrails.CacheTTLSec,
			"block_controversial":    nextGuardrails.BlockControversial,
			"exempt_tiers":           nextGuardrails.ExemptTiers,
			"exempt_models":          nextGuardrails.ExemptModels,
		}); err != nil {
			return snap, err
		}
	}
	if patch.Paymux != nil {
		enc, payload, err := s.paymuxSettingPayload(nextPaymux)
		if err != nil {
			return snap, err
		}
		nextPaymux.HasSecret = enc != ""
		if err := s.writeSimpleSettingTx(ctx, tx, actor, "paymux", payload, "settings.paymux.update", map[string]any{
			"enabled":    nextPaymux.Enabled,
			"endpoint":   nextPaymux.Endpoint,
			"has_secret": enc != "",
		}); err != nil {
			return snap, err
		}
	}
	if patch.MediaS3 != nil {
		enc, payload, err := s.s3SettingPayload(nextMediaS3)
		if err != nil {
			return snap, err
		}
		nextMediaS3.HasSecret = enc != ""
		if err := s.writeSimpleSettingTx(ctx, tx, actor, "media_s3", payload, "settings.media_s3.update", map[string]any{
			"enabled":    nextMediaS3.Enabled,
			"endpoint":   nextMediaS3.Endpoint,
			"bucket":     nextMediaS3.Bucket,
			"prefix":     nextMediaS3.Prefix,
			"has_secret": enc != "",
		}); err != nil {
			return snap, err
		}
	}
	if patch.BackupS3 != nil {
		enc, payload, err := s.s3SettingPayload(nextBackupS3)
		if err != nil {
			return snap, err
		}
		nextBackupS3.HasSecret = enc != ""
		if err := s.writeSimpleSettingTx(ctx, tx, actor, "backup_s3", payload, "settings.backup_s3.update", map[string]any{
			"enabled":    nextBackupS3.Enabled,
			"endpoint":   nextBackupS3.Endpoint,
			"bucket":     nextBackupS3.Bucket,
			"prefix":     nextBackupS3.Prefix,
			"has_secret": enc != "",
		}); err != nil {
			return snap, err
		}
	}
	if patch.ConsoleConfig != nil {
		payload, err := json.Marshal(nextConsole)
		if err != nil {
			return snap, err
		}
		if err := s.writeSimpleSettingTx(ctx, tx, actor, "console_config", string(payload), "settings.console_config.update", map[string]any{
			"registration_enabled": nextConsole.RegistrationEnabled,
			"portal_modules":       nextConsole.PortalModules,
		}); err != nil {
			return snap, err
		}
	}

	snap = domain.SettingsSnapshot{
		Settings:      nextCommerce,
		Guardrails:    nextGuardrails,
		Paymux:        nextPaymux,
		MediaS3:       nextMediaS3,
		BackupS3:      nextBackupS3,
		ConsoleConfig: nextConsole,
	}
	snap.Guardrails.ExternalAPIKey = ""
	snap.Paymux.Secret = ""
	snap.MediaS3.SecretAccessKey = ""
	snap.BackupS3.SecretAccessKey = ""
	if err := tx.Commit(); err != nil {
		return domain.SettingsSnapshot{}, err
	}
	if patch.Commerce != nil {
		s.invalidateHot(hotCommerce)
	}
	if patch.Guardrails != nil {
		s.invalidateHot(hotGuardrails)
	}
	return snap, nil
}

func (s *Store) writeSimpleSettingTx(ctx context.Context, tx *sql.Tx, actor domain.Actor, key, valueJSON, action string, detail map[string]any) error {
	_, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO settings (key, value_json, revision, updated_by, updated_at)
		VALUES (?, ?, 1, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value_json = excluded.value_json,
			revision = settings.revision + 1,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`), key, valueJSON, actor.UserID, s.nowParam(time.Now().UTC()))
	if err != nil {
		return err
	}
	return s.audit(ctx, tx, actor, action, key, detail)
}

func (s *Store) writeCommerceTx(ctx context.Context, tx *sql.Tx, actor domain.Actor, old, next domain.CommerceSettings) error {
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, s.rebind(`
   INSERT INTO settings (key,value_json,revision,updated_by,updated_at) VALUES ('commerce',?,?,?,?)
   ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,revision=excluded.revision,
    updated_by=excluded.updated_by,updated_at=excluded.updated_at WHERE settings.revision=?`),
		string(data), next.Revision, actor.UserID, s.nowParam(time.Now().UTC()), old.Revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return s.audit(ctx, tx, actor, "settings.update", "commerce", map[string]domain.CommerceSettings{"before": old, "after": next})
}

func (s *Store) guardrailsSettingPayload(cfg domain.GuardrailsSettings) (string, string, error) {
	encKey, err := s.encryptSecret(cfg.ExternalAPIKey)
	if err != nil {
		return "", "", err
	}
	payload, err := json.Marshal(storedGuardrailsSettings{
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

func (s *Store) paymuxSettingPayload(cfg domain.PaymuxSettings) (string, string, error) {
	enc, err := s.encryptSecret(cfg.Secret)
	if err != nil {
		return "", "", err
	}
	payload, err := json.Marshal(storedPaymuxSettings{Enabled: cfg.Enabled, Endpoint: cfg.Endpoint, SecretEnc: enc})
	if err != nil {
		return "", "", err
	}
	return enc, string(payload), nil
}

func (s *Store) s3SettingPayload(cfg domain.S3Config) (string, string, error) {
	enc, err := s.encryptSecret(cfg.SecretAccessKey)
	if err != nil {
		return "", "", err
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
		return "", "", err
	}
	return enc, string(payload), nil
}
