package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// HashPluginSource computes the canonical lowercase SHA-256 hex digest of plugin JS source.
func HashPluginSource(sourceJS string) string {
	sum := sha256.Sum256([]byte(sourceJS))
	return hex.EncodeToString(sum[:])
}

func (s *Store) UpsertPlugin(ctx context.Context, actor domain.Actor, p domain.PluginBundle) (domain.PluginBundle, error) {
	p.ID = strings.TrimSpace(p.ID)
	p.Version = strings.TrimSpace(p.Version)
	p.SourceJS = strings.TrimSpace(p.SourceJS)
	if p.ID == "" || p.Version == "" || p.SourceJS == "" {
		return domain.PluginBundle{}, fmt.Errorf("%w: plugin id, version, and source_js are required", domain.ErrInvalidConfig)
	}
	if p.Modality == "" {
		p.Modality = domain.ModalityImage
	}
	if strings.TrimSpace(p.ManifestJSON) == "" {
		p.ManifestJSON = "{}"
	}
	if !json.Valid([]byte(p.ManifestJSON)) {
		return domain.PluginBundle{}, fmt.Errorf("%w: manifest_json must be valid JSON", domain.ErrInvalidConfig)
	}
	p.SHA256 = HashPluginSource(p.SourceJS)

	existing, err := s.GetPlugin(ctx, p.ID)
	if err == nil {
		// Immutable SHA-256 per version: changing source_js requires bumping version.
		if existing.Version == p.Version && existing.SHA256 != p.SHA256 {
			return domain.PluginBundle{}, fmt.Errorf("%w: plugin version %q is immutable; bump version to modify source_js", domain.ErrConflict, p.Version)
		}
	} else if err != domain.ErrNotFound {
		return domain.PluginBundle{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.PluginBundle{}, err
	}
	defer func() { _ = tx.Rollback() }()

	now := s.nowParam(time.Now().UTC())
	q := s.rebind(`
		INSERT INTO plugin_bundles (
			id, version, modality, manifest_json, source_js, sha256, enabled, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			version = excluded.version,
			modality = excluded.modality,
			manifest_json = excluded.manifest_json,
			source_js = excluded.source_js,
			sha256 = excluded.sha256,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at
	`)
	if _, err := tx.ExecContext(ctx, q,
		p.ID, p.Version, string(p.Modality), p.ManifestJSON, p.SourceJS, p.SHA256, p.Enabled, now, now,
	); err != nil {
		return domain.PluginBundle{}, classifyDBErr(err)
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "plugin.upsert", p.ID, map[string]any{
			"version":  p.Version,
			"modality": p.Modality,
			"sha256":   p.SHA256,
			"enabled":  p.Enabled,
		}); err != nil {
			return domain.PluginBundle{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.PluginBundle{}, err
	}
	return s.GetPlugin(ctx, p.ID)
}

func (s *Store) GetPlugin(ctx context.Context, id string) (domain.PluginBundle, error) {
	q := s.rebind(`
		SELECT id, version, modality, manifest_json, source_js, sha256, enabled, created_at, updated_at
		FROM plugin_bundles WHERE id = ?
	`)
	return scanPluginBundle(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListPlugins(ctx context.Context, enabledOnly bool) ([]domain.PluginBundle, error) {
	q := `
		SELECT id, version, modality, manifest_json, source_js, sha256, enabled, created_at, updated_at
		FROM plugin_bundles
	`
	if enabledOnly {
		if s.driver == DriverPostgres {
			q += ` WHERE enabled = TRUE`
		} else {
			q += ` WHERE enabled = 1`
		}
	}
	q += ` ORDER BY id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.PluginBundle{}
	for rows.Next() {
		p, err := scanPluginBundle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeletePlugin(ctx context.Context, actor domain.Actor, id string) error {
	id = strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM plugin_bundles WHERE id = ?`), id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "plugin.delete", id, map[string]any{"id": id}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanPluginBundle(sc rowScanner) (domain.PluginBundle, error) {
	var (
		p        domain.PluginBundle
		modality string
		ca, ua   any
	)
	err := sc.Scan(&p.ID, &p.Version, &modality, &p.ManifestJSON, &p.SourceJS, &p.SHA256, &p.Enabled, &ca, &ua)
	if err == sql.ErrNoRows {
		return domain.PluginBundle{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.PluginBundle{}, err
	}
	p.Modality = domain.Modality(modality)
	p.CreatedAt = parseSQLTime(ca)
	p.UpdatedAt = parseSQLTime(ua)
	return p, nil
}
