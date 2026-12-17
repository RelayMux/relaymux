package auth

import (
	"context"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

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
