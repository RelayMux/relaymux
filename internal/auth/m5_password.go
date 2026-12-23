package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// RegisterUser creates a self-registered end-user account (RoleUser, zero balance),
// enforcing password length >= 8 without tightening HashPassword's legacy minimum,
// then immediately mints a persisted session and CSRF token.
func (s *Service) RegisterUser(ctx context.Context, email, password, ipAddr, userAgent string) (domain.User, string, domain.Session, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.IndexByte(email, '@')
	if at <= 0 || at == len(email)-1 || at != strings.LastIndexByte(email, '@') || strings.ContainsAny(email, " \t\r\n") {
		return domain.User{}, "", domain.Session{}, fmt.Errorf("%w: a valid email address is required", domain.ErrInvalidConfig)
	}
	if len(password) < 8 {
		return domain.User{}, "", domain.Session{}, fmt.Errorf("%w: password must be at least 8 characters", domain.ErrInvalidConfig)
	}
	if _, err := s.CreateUser(ctx, email, password, domain.RoleUser, 0); err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	return s.Login(ctx, email, password, ipAddr, userAgent)
}

// ChangePassword verifies the current password, enforces a >=8 char new password,
// and atomically revokes every sibling session while keeping currentTokenHash alive.
func (s *Service) ChangePassword(ctx context.Context, userID, currentPassword, newPassword, currentTokenHash string) (int64, error) {
	if len(newPassword) < 8 {
		return 0, fmt.Errorf("%w: password must be at least 8 characters", domain.ErrInvalidConfig)
	}
	u, err := s.store.GetUserByID(ctx, strings.TrimSpace(userID))
	if err != nil {
		return 0, err
	}
	if !VerifyPassword(currentPassword, u.PasswordHash) {
		return 0, domain.ErrUnauthorized
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", domain.ErrInvalidConfig, err)
	}
	return s.store.UpdateUserPasswordAndPurgeSiblings(ctx, u.ID, hash, currentTokenHash)
}

// AdminResetUserPassword enforces the >=8 char password policy, hashes with PBKDF2,
// and atomically updates the user's password hash, revokes sessions, and writes an audit log.
func (s *Service) AdminResetUserPassword(ctx context.Context, actor domain.Actor, userID, newPassword, keepTokenHash string) (domain.User, int64, error) {
	if len(newPassword) < 8 {
		return domain.User{}, 0, fmt.Errorf("%w: password must be at least 8 characters", domain.ErrInvalidConfig)
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return domain.User{}, 0, fmt.Errorf("%w: %v", domain.ErrInvalidConfig, err)
	}
	return s.store.AdminResetUserPassword(ctx, actor, userID, hash, keepTokenHash)
}
