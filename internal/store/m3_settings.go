package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
