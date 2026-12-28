package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// UserTOTPState binds a verified code to the enrolled secret it was checked against.
type UserTOTPState struct {
	Secret  string `json:"-"`
	Enabled bool
	userID  string
	cipher  string
}

// GetUserTOTPSecret returns the decrypted TOTP secret and enabled status for a user.
func (s *Store) GetUserTOTPSecret(ctx context.Context, userID string) (secret string, enabled bool, err error) {
	state, err := s.GetUserTOTPState(ctx, userID)
	return state.Secret, state.Enabled, err
}

func (s *Store) GetUserTOTPState(ctx context.Context, userID string) (UserTOTPState, error) {
	state := UserTOTPState{userID: strings.TrimSpace(userID)}
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT totp_secret_enc, totp_enabled FROM users WHERE id = ?`), state.userID).Scan(&state.cipher, &state.Enabled)
	if err == sql.ErrNoRows {
		return UserTOTPState{}, domain.ErrNotFound
	}
	if err != nil {
		return UserTOTPState{}, err
	}
	if state.cipher != "" {
		state.Secret, err = s.decryptSecret(state.cipher)
		if err != nil {
			return UserTOTPState{}, err
		}
	}
	return state, nil
}

// SetUserTOTP persists an encrypted TOTP secret and enabled flag inside an audited tx.
func (s *Store) SetUserTOTP(ctx context.Context, actor domain.Actor, userID, secret string, enabled bool, auditAction string) error {
	enc, err := s.encryptSecret(secret)
	if err != nil {
		return err
	}
	return s.updateUserTOTP(ctx, actor, strings.TrimSpace(userID), enc, enabled, 0, auditAction, nil)
}

// ConsumeUserTOTPStep atomically advances an enabled account's replay counter.
func (s *Store) ConsumeUserTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	return s.consumeUserTOTPStep(ctx, strings.TrimSpace(userID), step, nil)
}

// ConsumeVerifiedUserTOTPStep also rejects a step verified against a replaced secret.
func (s *Store) ConsumeVerifiedUserTOTPStep(ctx context.Context, state UserTOTPState, step int64) (bool, error) {
	return s.consumeUserTOTPStep(ctx, state.userID, step, &state)
}

func (s *Store) consumeUserTOTPStep(ctx context.Context, userID string, step int64, state *UserTOTPState) (bool, error) {
	q := `UPDATE users SET totp_last_used_step = ?, updated_at = ?
		WHERE id = ? AND totp_enabled = ? AND totp_last_used_step < ?`
	args := []any{step, s.nowParam(time.Now().UTC()), userID, true, step}
	if state != nil {
		q += ` AND totp_secret_enc = ?`
		args = append(args, state.cipher)
	}
	res, err := s.db.ExecContext(ctx, s.rebind(q), args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (s *Store) EnableUserTOTP(ctx context.Context, actor domain.Actor, state UserTOTPState, step int64) error {
	return s.updateUserTOTP(ctx, actor, state.userID, state.cipher, true, step, "auth.totp.enable", &state)
}

func (s *Store) DisableUserTOTP(ctx context.Context, actor domain.Actor, state UserTOTPState, step int64) error {
	return s.updateUserTOTP(ctx, actor, state.userID, "", false, step, "auth.totp.disable", &state)
}

func (s *Store) updateUserTOTP(ctx context.Context, actor domain.Actor, userID, cipher string, enabled bool, step int64, action string, state *UserTOTPState) error {
	newStep := int64(0)
	if enabled {
		newStep = step
	}
	q := `UPDATE users SET totp_secret_enc = ?, totp_enabled = ?, totp_last_used_step = ?, updated_at = ? WHERE id = ?`
	args := []any{cipher, enabled, newStep, s.nowParam(time.Now().UTC()), userID}
	if state != nil {
		q += ` AND totp_enabled = ? AND totp_secret_enc = ? AND totp_secret_enc <> '' AND totp_last_used_step < ?`
		args = append(args, !enabled, state.cipher, step)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(q), args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if state != nil {
			return domain.ErrInvalidTOTP
		}
		return domain.ErrNotFound
	}
	if action != "" {
		if err := s.audit(ctx, tx, actor, action, userID, map[string]any{"totp_enabled": enabled}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotAuthUser)
	return nil
}

// RecordSecurityAudit records a credential-free event. Detail should contain only
// server-defined metadata such as a reason code or the duration of a lockout.
func (s *Store) RecordSecurityAudit(ctx context.Context, actor domain.Actor, action, target string, detail any) error {
	if strings.TrimSpace(actor.UserID) == "" {
		actor.UserID = "anonymous"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.audit(ctx, tx, actor, action, target, detail); err != nil {
		return err
	}
	return tx.Commit()
}
