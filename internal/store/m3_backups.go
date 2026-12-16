package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CreateBackupRun(ctx context.Context, trigger string) (domain.BackupRun, error) {
	trigger = strings.ToLower(strings.TrimSpace(trigger))
	if trigger != "manual" && trigger != "scheduled" {
		trigger = "manual"
	}
	id := newID("bkp")
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, s.rebind(`
		INSERT INTO backup_runs (id, trigger_source, storage_key, size_bytes, sha256, status, error, created_at, completed_at)
		VALUES (?, ?, '', 0, '', 'running', '', ?, NULL)
	`), id, trigger, s.nowParam(now)); err != nil {
		return domain.BackupRun{}, classifyDBErr(err)
	}
	return s.GetBackupRun(ctx, id)
}

func (s *Store) FinishBackupRun(ctx context.Context, id, storageKey string, sizeBytes int64, sha256Hex, status, errMsg string) (domain.BackupRun, error) {
	now := time.Now().UTC()
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}
	res, err := s.db.ExecContext(ctx, s.rebind(`
		UPDATE backup_runs
		SET storage_key = ?, size_bytes = ?, sha256 = ?, status = ?, error = ?, completed_at = ?
		WHERE id = ?
	`), storageKey, sizeBytes, sha256Hex, status, errMsg, s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return domain.BackupRun{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.BackupRun{}, domain.ErrNotFound
	}
	return s.GetBackupRun(ctx, id)
}

func (s *Store) GetBackupRun(ctx context.Context, id string) (domain.BackupRun, error) {
	q := s.rebind(`
		SELECT id, trigger_source, storage_key, size_bytes, sha256, status, error, created_at, completed_at
		FROM backup_runs WHERE id = ?
	`)
	return scanBackupRun(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListBackupRuns(ctx context.Context, limit int) ([]domain.BackupRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, trigger_source, storage_key, size_bytes, sha256, status, error, created_at, completed_at
		FROM backup_runs ORDER BY created_at DESC, id DESC LIMIT ?
	`), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.BackupRun{}
	for rows.Next() {
		b, err := scanBackupRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func scanBackupRun(sc rowScanner) (domain.BackupRun, error) {
	var (
		b      domain.BackupRun
		ca, co any
	)
	if err := sc.Scan(&b.ID, &b.Trigger, &b.StorageKey, &b.SizeBytes, &b.SHA256, &b.Status, &b.Error, &ca, &co); err != nil {
		if err == sql.ErrNoRows {
			return domain.BackupRun{}, domain.ErrNotFound
		}
		return domain.BackupRun{}, err
	}
	b.CreatedAt = parseSQLTime(ca)
	b.CompletedAt = parseNullableSQLTime(co)
	return b, nil
}
