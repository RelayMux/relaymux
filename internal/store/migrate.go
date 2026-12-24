package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/RelayMux/relaymux/migrations"
)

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

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", mf.Version, err)
		}
		if _, err := tx.ExecContext(ctx, mf.SQL); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("execute migration %s: %w", mf.Version, err)
		}
		insertVer := s.rebind(`INSERT INTO schema_migrations (version) VALUES (?)`)
		if _, err := tx.ExecContext(ctx, insertVer, mf.Version); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", mf.Version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", mf.Version, err)
		}
	}
	if err := s.ensureModalIsolationDefaults(ctx); err != nil {
		return fmt.Errorf("backfill modal isolation identities: %w", err)
	}
	return nil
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
