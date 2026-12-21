package auth

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type InitialSetupInput struct {
	Email               string
	Password            string
	BrandName           string
	BaseCurrency        domain.Currency
	RegistrationEnabled *bool
	IP                  string
	UserAgent           string
}

// ValidateSetupPassword applies the first-run password policy to the web setup flow.
func ValidateSetupPassword(password string) error {
	trimmed := strings.TrimSpace(password)
	if utf8.RuneCountInString(trimmed) < 10 {
		return fmt.Errorf("%w: password must have at least 10 characters", domain.ErrInvalidConfig)
	}
	switch strings.ToLower(trimmed) {
	case "1234567890", "12345678901", "123456789012", "password123", "password123!", "password1234",
		"admin12345", "admin123456", "administrator", "qwerty12345", "qwertyuiop", "letmein123", "iloveyou123",
		"0123456789", "1111111111", "0000000000", "abcdefghij", "changeme123":
		return fmt.Errorf("%w: choose a less common password", domain.ErrInvalidConfig)
	}
	return nil
}

// CompleteInitialSetup creates the first administrator and signs them in.
func (s *Service) CompleteInitialSetup(ctx context.Context, in InitialSetupInput) (domain.User, string, domain.Session, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		return domain.User{}, "", domain.Session{}, fmt.Errorf("%w: a valid email address is required", domain.ErrInvalidConfig)
	}
	if err := ValidateSetupPassword(in.Password); err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	if in.BaseCurrency != "" && !in.BaseCurrency.Valid() {
		return domain.User{}, "", domain.Session{}, fmt.Errorf("%w: base currency must be USD or CNY", domain.ErrInvalidConfig)
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	user, err := s.store.InitializeFirstAdmin(ctx, store.FirstAdminParams{
		Email: email, PasswordHash: hash, BrandName: in.BrandName,
		BaseCurrency: in.BaseCurrency, RegistrationEnabled: in.RegistrationEnabled, IP: in.IP,
	})
	if err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	_, token, session, err := s.Login(ctx, email, in.Password, in.IP, in.UserAgent)
	// Preserve the committed user even if session creation fails.
	return user, token, session, err
}

// VerifyUserTOTPCode enforces TOTP for an enrolled user and consumes the verified step once.
func (s *Service) VerifyUserTOTPCode(ctx context.Context, userID, code string) error {
	state, err := s.store.GetUserTOTPState(ctx, userID)
	if err != nil || !state.Enabled {
		return err
	}
	if strings.TrimSpace(code) == "" {
		return domain.ErrTOTPRequired
	}
	step, ok := VerifyTOTPCodeStep(state.Secret, code, s.now())
	if !ok {
		return domain.ErrInvalidTOTP
	}
	consumed, err := s.store.ConsumeVerifiedUserTOTPStep(ctx, state, step)
	if err != nil {
		return err
	}
	if !consumed {
		return domain.ErrInvalidTOTP
	}
	return nil
}
