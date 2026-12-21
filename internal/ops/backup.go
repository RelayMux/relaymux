package ops

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

// BackupService executes consistent SQLite/PostgreSQL snapshots to S3/R2 with SHA-256 verification.
type BackupService struct {
	store  *store.Store
	egress *egress.Pool
	logger *slog.Logger
}

// NewBackupService constructs an L0 backup/restore coordinator.
func NewBackupService(st *store.Store, pool *egress.Pool, logger *slog.Logger) *BackupService {
	if pool == nil {
		pool = egress.NewPool(egress.Options{})
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &BackupService{store: st, egress: pool, logger: logger}
}

// LogicalSnapshot holds a consistent repeatable-read export of core tables for PostgreSQL logical backup/restore.
type LogicalSnapshot struct {
	Version    int                         `json:"version"`
	Driver     string                      `json:"driver"`
	ExportedAt time.Time                   `json:"exported_at"`
	Tables     map[string][]map[string]any `json:"tables"`
}

var logicalBackupTables = []string{
	"brand_configs",
	"settings",
	"egress_proxies",
	"providers",
	"models",
	"model_routes",
	"access_tiers",
	"users",
	"user_tier_overrides",
	"api_keys",
	"subscription_plans",
	"plugin_bundles",
	"guardrail_rules",
}

// RunBackup creates a consistent DB snapshot, computes SHA-256, uploads via SigV4 S3/R2, and logs backup_runs.
func (b *BackupService) RunBackup(ctx context.Context, trigger string) (domain.BackupRun, error) {
	run, err := b.store.CreateBackupRun(ctx, trigger)
	if err != nil {
		return domain.BackupRun{}, err
	}
	fail := func(cause error) (domain.BackupRun, error) {
		updated, _ := b.store.FinishBackupRun(ctx, run.ID, "", 0, "", "failed", cause.Error())
		if updated.ID == "" {
			updated = run
			updated.Status = "failed"
			updated.Error = cause.Error()
		}
		return updated, cause
	}

	cfg, err := b.store.BackupS3Settings(ctx, true)
	if err != nil {
		return fail(err)
	}
	client, err := NewS3Client(cfg, b.egress)
	if err != nil {
		return fail(err)
	}

	ts := time.Now().UTC().Format("20060102T150405Z")
	var (
		storageKey  string
		sizeBytes   int64
		shaHex      string
		contentType string
		tmpPath     string
	)

	if b.store.Driver() == store.DriverSQLite {
		tmpPath, sizeBytes, shaHex, err = b.snapshotSQLite(ctx)
		if err != nil {
			return fail(err)
		}
		defer func() { _ = os.RemoveAll(filepath.Dir(tmpPath)) }()
		storageKey = client.BuildKey(fmt.Sprintf("backups/sqlite-%s-%s.db", ts, run.ID))
		contentType = "application/x-sqlite3"
		f, err := os.Open(tmpPath)
		if err != nil {
			return fail(err)
		}
		putErr := client.PutObject(ctx, storageKey, f, sizeBytes, contentType, shaHex)
		_ = f.Close()
		if putErr != nil {
			return fail(putErr)
		}
	} else {
		payload, sumHex, err := b.exportLogicalSnapshot(ctx)
		if err != nil {
			return fail(err)
		}
		sizeBytes = int64(len(payload))
		shaHex = sumHex
		storageKey = client.BuildKey(fmt.Sprintf("backups/pg-%s-%s.json.gz", ts, run.ID))
		contentType = "application/gzip"
		if err := client.PutObject(ctx, storageKey, bytes.NewReader(payload), sizeBytes, contentType, shaHex); err != nil {
			return fail(err)
		}
	}

	return b.store.FinishBackupRun(ctx, run.ID, storageKey, sizeBytes, shaHex, "completed", "")
}

// RestoreSQLite downloads a SQLite backup from S3/R2, verifies exact SHA-256 & integrity_check,
// and writes it to targetDBPath cleanly.
func (b *BackupService) RestoreSQLite(ctx context.Context, storageKey, expectedSHA256, targetDBPath string) error {
	cfg, err := b.store.BackupS3Settings(ctx, true)
	if err != nil {
		return err
	}
	client, err := NewS3Client(cfg, b.egress)
	if err != nil {
		return err
	}
	stream, err := client.GetObject(ctx, storageKey)
	if err != nil {
		return err
	}
	defer func() { _ = stream.Body.Close() }()

	tmpFile, err := os.CreateTemp("", "relaymux-restore-*.db")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmpFile, hasher), stream.Body); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA256 != "" && !strings.EqualFold(actualSHA, strings.TrimSpace(expectedSHA256)) {
		return fmt.Errorf("%w: backup sha256 mismatch (got %s, want %s)", domain.ErrInvalidSignature, actualSHA, expectedSHA256)
	}

	// Verify SQLite integrity before placing snapshot at target path.
	checkDB, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		return fmt.Errorf("open downloaded sqlite snapshot: %w", err)
	}
	var integrity string
	err = checkDB.QueryRowContext(ctx, "PRAGMA integrity_check;").Scan(&integrity)
	_ = checkDB.Close()
	if err != nil || !strings.EqualFold(strings.TrimSpace(integrity), "ok") {
		return fmt.Errorf("sqlite snapshot integrity_check failed: %q err=%v", integrity, err)
	}

	if err := os.MkdirAll(filepath.Dir(targetDBPath), 0o750); err != nil {
		return err
	}
	src, err := os.Open(tmpPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(targetDBPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
}

// RunScheduler executes periodic automated backups whenever backup_s3.enabled && schedule_hours > 0.
func (b *BackupService) RunScheduler(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			b.maybeRunScheduled(ctx)
		}
	}
}

func (b *BackupService) maybeRunScheduled(ctx context.Context) {
	cfg, err := b.store.BackupS3Settings(ctx, false)
	if err != nil || !cfg.Enabled || cfg.ScheduleHours <= 0 {
		return
	}
	runs, err := b.store.ListBackupRuns(ctx, 1)
	if err != nil {
		return
	}
	if len(runs) > 0 && time.Since(runs[0].CreatedAt) < time.Duration(cfg.ScheduleHours)*time.Hour {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if _, err := b.RunBackup(runCtx, "scheduled"); err != nil && ctx.Err() == nil {
		b.logger.Error("scheduled s3 backup failed", "error", err)
	}
}

func (b *BackupService) snapshotSQLite(ctx context.Context) (string, int64, string, error) {
	tmpDir, err := os.MkdirTemp("", "relaymux-bkp-*")
	if err != nil {
		return "", 0, "", err
	}
	snapPath := filepath.Join(tmpDir, "snapshot.db")
	size, digest, err := b.BackupSQLiteLocal(ctx, snapPath)
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		return "", 0, "", err
	}
	return snapPath, size, digest, nil
}

// BackupSQLiteLocal publishes a consistent WAL-safe snapshot without replacing an existing backup.
func (b *BackupService) BackupSQLiteLocal(ctx context.Context, destPath string) (int64, string, error) {
	if b.store.Driver() != store.DriverSQLite {
		return 0, "", domain.ErrUnsupportedAction
	}
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, "", err
	}
	tmp, err := os.CreateTemp(dir, ".snapshot-*")
	if err != nil {
		return 0, "", err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Close(); err != nil {
		return 0, "", err
	}
	if _, err := b.store.SQLDB().ExecContext(ctx, "VACUUM INTO ?", tmp.Name()); err != nil {
		return 0, "", fmt.Errorf("sqlite VACUUM INTO: %w", err)
	}
	f, err := os.OpenFile(tmp.Name(), os.O_RDWR, 0)
	if err != nil {
		return 0, "", err
	}
	hasher := sha256.New()
	size, err := io.Copy(hasher, f)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err != nil || syncErr != nil || closeErr != nil {
		return 0, "", errors.Join(err, syncErr, closeErr)
	}
	err = os.Link(tmp.Name(), destPath)
	if err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (b *BackupService) exportLogicalSnapshot(ctx context.Context) ([]byte, string, error) {
	tx, err := b.store.SQLDB().BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()

	snap := LogicalSnapshot{
		Version:    1,
		Driver:     string(b.store.Driver()),
		ExportedAt: time.Now().UTC(),
		Tables:     make(map[string][]map[string]any, len(logicalBackupTables)),
	}
	for _, tbl := range logicalBackupTables {
		rows, err := tx.QueryContext(ctx, "SELECT * FROM "+tbl)
		if err != nil {
			return nil, "", fmt.Errorf("export table %s: %w", tbl, err)
		}
		cols, err := rows.Columns()
		if err != nil {
			_ = rows.Close()
			return nil, "", err
		}
		var list []map[string]any
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				_ = rows.Close()
				return nil, "", err
			}
			rowMap := make(map[string]any, len(cols))
			for i, col := range cols {
				if bs, ok := vals[i].([]byte); ok {
					rowMap[col] = string(bs)
				} else {
					rowMap[col] = vals[i]
				}
			}
			list = append(list, rowMap)
		}
		_ = rows.Close()
		snap.Tables[tbl] = list
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gz).Encode(snap); err != nil {
		_ = gz.Close()
		return nil, "", err
	}
	if err := gz.Close(); err != nil {
		return nil, "", err
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:]), nil
}
