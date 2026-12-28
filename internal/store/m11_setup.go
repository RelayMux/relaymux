package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// HasStoredDataForSecretKey checks for existing state before generating an encryption key.
func (s *Store) HasStoredDataForSecretKey(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM users)
		    OR EXISTS (SELECT 1 FROM settings)
		    OR EXISTS (SELECT 1 FROM providers)
		    OR EXISTS (SELECT 1 FROM egress_proxies)
		    OR EXISTS (SELECT 1 FROM api_keys)
		    OR EXISTS (SELECT 1 FROM compute_connections)
		    OR EXISTS (SELECT 1 FROM compute_deployments)
		    OR EXISTS (SELECT 1 FROM async_tasks WHERE webhook_secret_enc LIKE 'v1:%')
	`).Scan(&exists)
	return exists, err
}

// FirstAdminParams contains prevalidated setup choices and a hashed password.
type FirstAdminParams struct {
	Email               string
	PasswordHash        string
	BrandName           string
	BaseCurrency        domain.Currency
	RegistrationEnabled *bool
	IP                  string
}

// InitializeFirstAdmin creates the first administrator, settings, and audit entry atomically.
func (s *Store) InitializeFirstAdmin(ctx context.Context, p FirstAdminParams) (domain.User, error) {
	p.Email = strings.ToLower(strings.TrimSpace(p.Email))
	p.BrandName = strings.TrimSpace(p.BrandName)
	if p.Email == "" || p.PasswordHash == "" {
		return domain.User{}, domain.ErrInvalidConfig
	}
	var opts *sql.TxOptions
	if s.driver == DriverPostgres {
		opts = &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return domain.User{}, err
	}
	defer tx.Rollback()

	// Acquire the writer lock before taking the count snapshot, including when
	// two independent SQLite stores share one file.
	lock := `UPDATE users SET id = id WHERE 1 = 0`
	if s.driver == DriverPostgres {
		lock = `LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE`
	}
	if _, err := tx.ExecContext(ctx, lock); err != nil {
		return domain.User{}, err
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return domain.User{}, err
	}
	if count != 0 {
		return domain.User{}, domain.ErrConflict
	}

	u, err := scanUser(tx.QueryRowContext(ctx, s.rebind(`
		INSERT INTO users (id, email, password_hash, role) VALUES (?, ?, ?, ?)
		RETURNING id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at
	`), newID("usr"), p.Email, p.PasswordHash, string(domain.RoleAdmin)))
	if err != nil {
		return domain.User{}, classifyDBErr(err)
	}
	actor := domain.Actor{UserID: u.ID, IP: p.IP}
	if err := s.writeInitialSetupSettings(ctx, tx, actor, p); err != nil {
		return domain.User{}, err
	}
	if err := s.audit(ctx, tx, actor, "auth.setup.completed", u.ID, map[string]any{}); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	s.invalidateHot(hotBrand, hotCommerce, hotLedgerCurrency, hotAuthUser)
	return u, nil
}

func (s *Store) writeInitialSetupSettings(ctx context.Context, tx *sql.Tx, actor domain.Actor, p FirstAdminParams) error {
	if p.BrandName != "" {
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO brand_configs (host, brand_name) VALUES (?, ?)
			ON CONFLICT(host) DO UPDATE SET brand_name = excluded.brand_name, updated_at = CURRENT_TIMESTAMP
		`), domain.DefaultBrandHost, p.BrandName); err != nil {
			return err
		}
	}
	if p.BaseCurrency != "" {
		if err := s.writeInitialCurrency(ctx, tx, actor, p.BaseCurrency); err != nil {
			return err
		}
	}
	if p.RegistrationEnabled == nil {
		return nil
	}

	if err := s.lockConsoleConfigTx(ctx, tx); err != nil {
		return err
	}
	cfg, err := loadConsoleConfig(ctx, tx)
	if err != nil {
		return err
	}
	cfg.RegistrationEnabled = *p.RegistrationEnabled
	payload, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.writeSimpleSettingTx(ctx, tx, actor, "console_config", string(payload), "settings.console_config.update",
		map[string]any{"registration_enabled": cfg.RegistrationEnabled})
}

func (s *Store) writeInitialCurrency(ctx context.Context, tx *sql.Tx, actor domain.Actor, currency domain.Currency) error {
	old, err := loadCommerce(ctx, tx)
	if err != nil {
		return err
	}
	next := old
	next.BaseCurrency = currency
	next.Revision++
	if err := next.Validate(); err != nil {
		return err
	}
	if old.Revision > 0 && old.BaseCurrency != currency {
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_entries)
			OR EXISTS(SELECT 1 FROM payment_orders)`).Scan(&used); err != nil {
			return err
		}
		if used {
			return fmt.Errorf("%w: ledger denomination is locked", domain.ErrConflict)
		}
	}
	return s.writeCommerceTx(ctx, tx, actor, old, next)
}
