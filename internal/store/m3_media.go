package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CreateMediaAsset(ctx context.Context, asset domain.MediaAsset) (domain.MediaAsset, error) {
	if strings.TrimSpace(asset.UserID) == "" || strings.TrimSpace(asset.StorageKey) == "" || strings.TrimSpace(asset.ContentType) == "" {
		return domain.MediaAsset{}, fmt.Errorf("%w: user_id, storage_key, and content_type are required", domain.ErrInvalidConfig)
	}
	if asset.ID == "" {
		asset.ID = newID("med")
	}
	if asset.Status == "" {
		asset.Status = domain.MediaStaging
	}
	now := time.Now().UTC()
	if asset.ExpiresAt.IsZero() {
		asset.ExpiresAt = now.Add(7 * 24 * time.Hour)
	}
	q := s.rebind(`
		INSERT INTO media_assets (
			id, task_id, user_id, storage_key, content_type, size_bytes, sha256, status, expires_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q,
		asset.ID, asset.TaskID, asset.UserID, asset.StorageKey, asset.ContentType,
		asset.SizeBytes, asset.SHA256, string(asset.Status), s.nowParam(asset.ExpiresAt), s.nowParam(now), s.nowParam(now),
	); err != nil {
		return domain.MediaAsset{}, classifyDBErr(err)
	}
	return s.GetMediaAsset(ctx, asset.ID)
}

func (s *Store) MarkMediaAssetReady(ctx context.Context, id, contentType string, sizeBytes int64, sha256Hex string) (domain.MediaAsset, error) {
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE media_assets
		SET content_type = ?, size_bytes = ?, sha256 = ?, status = 'ready', updated_at = ?
		WHERE id = ?
	`)
	res, err := s.db.ExecContext(ctx, q, contentType, sizeBytes, sha256Hex, s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return domain.MediaAsset{}, classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.MediaAsset{}, domain.ErrNotFound
	}
	return s.GetMediaAsset(ctx, id)
}

func (s *Store) MarkMediaAssetStatus(ctx context.Context, id string, status domain.MediaAssetStatus) error {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE media_assets SET status = ?, updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, string(status), s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) GetMediaAsset(ctx context.Context, id string) (domain.MediaAsset, error) {
	q := s.rebind(`
		SELECT id, task_id, user_id, storage_key, content_type, size_bytes, sha256, status, expires_at, created_at, updated_at
		FROM media_assets WHERE id = ?
	`)
	return scanMediaAsset(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListExpiredMediaAssets(ctx context.Context, now time.Time, limit int) ([]domain.MediaAsset, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := s.rebind(`
		SELECT id, task_id, user_id, storage_key, content_type, size_bytes, sha256, status, expires_at, created_at, updated_at
		FROM media_assets
		WHERE status IN ('staging', 'ready') AND expires_at <= ?
		ORDER BY expires_at ASC LIMIT ?
	`)
	rows, err := s.db.QueryContext(ctx, q, s.nowParam(now.UTC()), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.MediaAsset{}
	for rows.Next() {
		a, err := scanMediaAsset(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func scanMediaAsset(sc rowScanner) (domain.MediaAsset, error) {
	var (
		a          domain.MediaAsset
		taskID     sql.NullString
		status     string
		ea, ca, ua any
	)
	err := sc.Scan(
		&a.ID, &taskID, &a.UserID, &a.StorageKey, &a.ContentType,
		&a.SizeBytes, &a.SHA256, &status, &ea, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		return domain.MediaAsset{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.MediaAsset{}, err
	}
	if taskID.Valid && taskID.String != "" {
		v := taskID.String
		a.TaskID = &v
	}
	a.Status = domain.MediaAssetStatus(status)
	a.ExpiresAt = parseSQLTime(ea)
	a.CreatedAt = parseSQLTime(ca)
	a.UpdatedAt = parseSQLTime(ua)
	return a, nil
}
