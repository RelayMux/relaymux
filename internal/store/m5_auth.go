package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) deleteUserSessionsTx(ctx context.Context, tx *sql.Tx, userID string) (int64, error) {
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM sessions WHERE user_id = ?`), strings.TrimSpace(userID))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) deleteUserSessionsExceptTx(ctx context.Context, tx *sql.Tx, userID, keepTokenHash string) (int64, error) {
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`),
		strings.TrimSpace(userID), strings.TrimSpace(keepTokenHash))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteUserSessions atomically revokes every cookie session belonging to a user.
func (s *Store) DeleteUserSessions(ctx context.Context, userID string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n, err := s.deleteUserSessionsTx(ctx, tx, userID)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// DeleteUserSessionsExcept revokes every session except the one identified by keepTokenHash.
func (s *Store) DeleteUserSessionsExcept(ctx context.Context, userID, keepTokenHash string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	n, err := s.deleteUserSessionsExceptTx(ctx, tx, userID, keepTokenHash)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// SetUserStatus enables or disables an account, purging sessions in the same transaction on disable.
func (s *Store) SetUserStatus(ctx context.Context, actor domain.Actor, userID, status string) (domain.User, int64, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	userID = strings.TrimSpace(userID)
	if status != "active" && status != "disabled" {
		return domain.User{}, 0, fmt.Errorf("%w: status must be active or disabled", domain.ErrInvalidConfig)
	}
	if userID == "" {
		return domain.User{}, 0, domain.ErrNotFound
	}
	if actor.UserID == userID && status == "disabled" {
		return domain.User{}, 0, fmt.Errorf("%w: cannot disable your own account", domain.ErrInvalidConfig)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	lock := s.rebind(`SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		lock += ` FOR UPDATE`
	}
	u, err := scanUser(tx.QueryRowContext(ctx, lock, userID))
	if err != nil {
		return domain.User{}, 0, err
	}
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE users SET status = ?, updated_at = ? WHERE id = ?`),
		status, s.nowParam(now), userID)
	if err != nil {
		return domain.User{}, 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return domain.User{}, 0, err
	} else if n == 0 {
		return domain.User{}, 0, domain.ErrNotFound
	}

	var revoked int64
	if status == "disabled" {
		revoked, err = s.deleteUserSessionsTx(ctx, tx, userID)
		if err != nil {
			return domain.User{}, 0, err
		}
	}
	if err := s.audit(ctx, tx, actor, "user.status.update", userID, map[string]any{
		"status":           status,
		"revoked_sessions": revoked,
	}); err != nil {
		return domain.User{}, 0, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, 0, err
	}
	s.invalidateHot(hotAuthUser)
	u.Status = status
	u.UpdatedAt = now
	return u, revoked, nil
}

// UpdateUserPasswordAndPurgeSiblings changes a user's password hash and revokes all sibling sessions atomically.
func (s *Store) UpdateUserPasswordAndPurgeSiblings(ctx context.Context, userID, newPasswordHash, keepTokenHash string) (int64, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" || strings.TrimSpace(newPasswordHash) == "" {
		return 0, fmt.Errorf("%w: user_id and password hash are required", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`),
		newPasswordHash, s.nowParam(time.Now().UTC()), userID)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, err
	} else if n == 0 {
		return 0, domain.ErrNotFound
	}
	revoked, err := s.deleteUserSessionsExceptTx(ctx, tx, userID, keepTokenHash)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return revoked, nil
}

// UpgradeUserPasswordHash atomically replaces a user's password hash only when it still matches expectedHash.
func (s *Store) UpgradeUserPasswordHash(ctx context.Context, userID, expectedHash, newPasswordHash string) (bool, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" || expectedHash == "" || strings.TrimSpace(newPasswordHash) == "" {
		return false, fmt.Errorf("%w: user_id, expected hash, and new password hash are required", domain.ErrInvalidConfig)
	}
	res, err := s.db.ExecContext(ctx,
		s.rebind(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ? AND password_hash = ?`),
		newPasswordHash, s.nowParam(time.Now().UTC()), userID, expectedHash,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// AdminResetUserPassword replaces a user's password hash, revokes sessions, and records an audit entry atomically.
func (s *Store) AdminResetUserPassword(ctx context.Context, actor domain.Actor, userID, newPasswordHash, keepTokenHash string) (domain.User, int64, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.User{}, 0, domain.ErrNotFound
	}
	if strings.TrimSpace(newPasswordHash) == "" {
		return domain.User{}, 0, fmt.Errorf("%w: password hash is required", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	lock := s.rebind(`SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		lock += ` FOR UPDATE`
	}
	u, err := scanUser(tx.QueryRowContext(ctx, lock, userID))
	if err != nil {
		return domain.User{}, 0, err
	}
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`),
		newPasswordHash, s.nowParam(now), userID)
	if err != nil {
		return domain.User{}, 0, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return domain.User{}, 0, err
	} else if n == 0 {
		return domain.User{}, 0, domain.ErrNotFound
	}

	var revoked int64
	if strings.TrimSpace(keepTokenHash) != "" {
		revoked, err = s.deleteUserSessionsExceptTx(ctx, tx, userID, keepTokenHash)
	} else {
		revoked, err = s.deleteUserSessionsTx(ctx, tx, userID)
	}
	if err != nil {
		return domain.User{}, 0, err
	}
	if err := s.audit(ctx, tx, actor, "user.password.reset", userID, map[string]any{
		"revoked_sessions": revoked,
	}); err != nil {
		return domain.User{}, 0, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, 0, err
	}
	u.PasswordHash = newPasswordHash
	u.UpdatedAt = now
	return u, revoked, nil
}
