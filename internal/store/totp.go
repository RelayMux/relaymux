package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// GetUserTOTPSecret returns the decrypted TOTP secret and enabled status for a user.
func (s *Store) GetUserTOTPSecret(ctx context.Context, userID string) (secret string, enabled bool, err error) {
	var enc string
	err = s.db.QueryRowContext(ctx, s.rebind(`SELECT totp_secret_enc, totp_enabled FROM users WHERE id = ?`), strings.TrimSpace(userID)).Scan(&enc, &enabled)
	if err == sql.ErrNoRows {
		return "", false, domain.ErrNotFound
	}
	if err != nil {
		return "", false, err
	}
	if enc != "" {
		secret, err = s.decryptSecret(enc)
		if err != nil {
			return "", false, err
		}
	}
	return secret, enabled, nil
}

// SetUserTOTP persists an encrypted TOTP secret and enabled flag inside an audited tx.
func (s *Store) SetUserTOTP(ctx context.Context, actor domain.Actor, userID, secret string, enabled bool, auditAction string) error {
	enc, err := s.encryptSecret(secret)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE users SET totp_secret_enc = ?, totp_enabled = ?, updated_at = ? WHERE id = ?
	`), enc, enabled, s.nowParam(time.Now().UTC()), strings.TrimSpace(userID))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if auditAction != "" {
		if err := s.audit(ctx, tx, actor, auditAction, userID, map[string]any{"totp_enabled": enabled}); err != nil {
			return err
		}
	}
	return tx.Commit()
}
