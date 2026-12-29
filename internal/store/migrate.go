package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/migrations"
)

const sqliteFKOffDirective = "-- relaymux:sqlite_fk_off"

// Migrate applies all pending dialect-specific SQL migrations idempotently.
func (s *Store) Migrate(ctx context.Context) error {
	createMeta := `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`
	if s.driver == DriverPostgres {
		createMeta = `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);`
	}
	if _, err := s.db.ExecContext(ctx, createMeta); err != nil {
		return fmt.Errorf("ensure schema_migrations table: %w", err)
	}

	files, err := migrations.ForDialect(string(s.driver))
	if err != nil {
		return err
	}

	for _, mf := range files {
		applied, err := s.isMigrationApplied(ctx, mf.Version)
		if err != nil {
			return err
		}
		if applied {
			continue
		}
		if err := s.applyMigration(ctx, mf.Version, mf.SQL); err != nil {
			return err
		}
	}
	if err := s.ensureModalIsolationDefaults(ctx); err != nil {
		return fmt.Errorf("backfill modal isolation identities: %w", err)
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version, sqlText string) error {
	disableFK := s.driver == DriverSQLite && strings.HasPrefix(strings.TrimSpace(sqlText), sqliteFKOffDirective)
	if disableFK {
		if _, err := s.db.ExecContext(ctx, "PRAGMA foreign_keys = OFF;"); err != nil {
			return fmt.Errorf("disable sqlite foreign keys for %s: %w", version, err)
		}
		defer func() {
			_, _ = s.db.ExecContext(context.Background(), "PRAGMA foreign_keys = ON;")
		}()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", version, err)
	}
	if _, err := tx.ExecContext(ctx, sqlText); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("execute migration %s: %w", version, err)
	}
	if disableFK {
		if err := verifySQLiteForeignKeysTx(ctx, tx, version); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	insertVer := s.rebind(`INSERT INTO schema_migrations (version) VALUES (?)`)
	if _, err := tx.ExecContext(ctx, insertVer, version); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("record migration %s: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", version, err)
	}
	return nil
}

func verifySQLiteForeignKeysTx(ctx context.Context, tx *sql.Tx, version string) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check;")
	if err != nil {
		return fmt.Errorf("foreign_key_check after %s: %w", version, err)
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		var tbl, parent string
		var rowid, fkid any
		_ = rows.Scan(&tbl, &rowid, &parent, &fkid)
		return fmt.Errorf("foreign_key_check failed after %s: table=%s parent=%s", version, tbl, parent)
	}
	return rows.Err()
}

func (s *Store) isMigrationApplied(ctx context.Context, version string) (bool, error) {
	query := s.rebind(`SELECT version FROM schema_migrations WHERE version = ?`)
	var got string
	err := s.db.QueryRowContext(ctx, query, version).Scan(&got)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check migration %s: %w", version, err)
	}
	return true, nil
}
