package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	SessionCookieName = "relaymux_session"
	CSRFHeaderName    = "X-CSRF-Token"
	defaultSessionTTL = 7 * 24 * time.Hour
)

// AuthContext carries the verified caller identity, virtual key, and resolved tier limits.
type AuthContext struct {
	User      domain.User
	Key       domain.APIKey
	Limits    domain.EffectiveUserLimits
	KeySource string
}

// Service implements local account auth, cookie sessions, virtual API keys, and scope checks.
type Service struct {
	store      *store.Store
	sessionTTL time.Duration
}

// NewService creates an authentication service backed by Store.
func NewService(st *store.Store) *Service {
	return &Service{
		store:      st,
		sessionTTL: defaultSessionTTL,
	}
}

// BootstrapAdmin creates the initial admin account when the users table is empty.
func (s *Service) BootstrapAdmin(ctx context.Context, email, password string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || password == "" {
		return nil
	}
	count, err := s.store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	_, err = s.CreateUser(ctx, email, password, domain.RoleAdmin, 0)
	if errors.Is(err, domain.ErrConflict) {
		return nil
	}
	return err
}

// CreateUser registers a new local account with a salted PBKDF2 password hash.
func (s *Service) CreateUser(ctx context.Context, email, password string, role domain.UserRole, initialBalanceMicro int64) (domain.User, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return domain.User{}, fmt.Errorf("%w: %v", domain.ErrInvalidConfig, err)
	}
	return s.store.CreateUser(ctx, domain.User{
		Email:        email,
		PasswordHash: hash,
		Role:         role,
		Status:       "active",
		BalanceMicro: initialBalanceMicro,
	})
}

// Login validates email/password and creates a persisted session + CSRF token.
func (s *Service) Login(ctx context.Context, email, password, ipAddr, userAgent string) (domain.User, string, domain.Session, error) {
	return s.LoginWithTOTP(ctx, email, password, "", ipAddr, userAgent)
}

// LoginWithTOTP validates email, password, and (when enabled) 6-digit RFC 6238 TOTP code.
func (s *Service) LoginWithTOTP(ctx context.Context, email, password, totpCode, ipAddr, userAgent string) (domain.User, string, domain.Session, error) {
	u, err := s.store.GetUserByEmail(ctx, email)
	if err != nil {
		return domain.User{}, "", domain.Session{}, domain.ErrUnauthorized
	}
	if u.Status != "active" {
		return domain.User{}, "", domain.Session{}, domain.ErrAccountDisabled
	}
	if !VerifyPassword(password, u.PasswordHash) {
		return domain.User{}, "", domain.Session{}, domain.ErrUnauthorized
	}
	if u.TOTPEnabled {
		if strings.TrimSpace(totpCode) == "" {
			return domain.User{}, "", domain.Session{}, domain.ErrTOTPRequired
		}
		secret, _, err := s.store.GetUserTOTPSecret(ctx, u.ID)
		if err != nil || !VerifyTOTPCode(secret, totpCode, time.Now().UTC()) {
			return domain.User{}, "", domain.Session{}, domain.ErrInvalidTOTP
		}
	}
	rawTok, tokHash, err := GenerateSessionSecret()
	if err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	csrfTok, _, err := GenerateSessionSecret()
	if err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	sess, err := s.store.CreateSession(ctx, domain.Session{
		UserID:    u.ID,
		TokenHash: tokHash,
		CSRFToken: csrfTok,
		ExpiresAt: time.Now().UTC().Add(s.sessionTTL),
		IPAddr:    ipAddr,
		UserAgent: userAgent,
	})
	if err != nil {
		return domain.User{}, "", domain.Session{}, err
	}
	return u, rawTok, sess, nil
}

// SetupTOTP generates a fresh TOTP secret and persists it encrypted in pending (disabled) state.
func (s *Service) SetupTOTP(ctx context.Context, actor domain.Actor, u domain.User, issuer string) (secret, uri string, err error) {
	secret, err = GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	if err = s.store.SetUserTOTP(ctx, actor, u.ID, secret, false, "auth.totp.setup"); err != nil {
		return "", "", err
	}
	return secret, FormatTOTPURI(issuer, u.Email, secret), nil
}

// EnableTOTP verifies a live 6-digit code against the user's pending secret and activates 2FA.
func (s *Service) EnableTOTP(ctx context.Context, actor domain.Actor, userID, code string) error {
	secret, _, err := s.store.GetUserTOTPSecret(ctx, userID)
	if err != nil {
		return err
	}
	if secret == "" {
		return fmt.Errorf("%w: run totp setup first", domain.ErrInvalidConfig)
	}
	if !VerifyTOTPCode(secret, code, time.Now().UTC()) {
		return domain.ErrInvalidTOTP
	}
	return s.store.SetUserTOTP(ctx, actor, userID, secret, true, "auth.totp.enable")
}

// DisableTOTP verifies a live 6-digit code and clears 2FA for the user.
func (s *Service) DisableTOTP(ctx context.Context, actor domain.Actor, userID, code string) error {
	secret, enabled, err := s.store.GetUserTOTPSecret(ctx, userID)
	if err != nil {
		return err
	}
	if !enabled {
		return nil
	}
	if !VerifyTOTPCode(secret, code, time.Now().UTC()) {
		return domain.ErrInvalidTOTP
	}
	return s.store.SetUserTOTP(ctx, actor, userID, "", false, "auth.totp.disable")
}

// Logout invalidates the session cookie token.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	return s.store.DeleteSessionByTokenHash(ctx, HashSecret(rawToken))
}

// AuthenticateSession verifies an HttpOnly session token and loads the active user.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (domain.User, domain.Session, error) {
	if strings.TrimSpace(rawToken) == "" {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	sess, err := s.store.GetSessionByTokenHash(ctx, HashSecret(rawToken))
	if err != nil {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		_ = s.store.DeleteSessionByTokenHash(ctx, sess.TokenHash)
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	u, err := s.store.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, domain.Session{}, domain.ErrUnauthorized
	}
	if u.Status != "active" {
		return domain.User{}, domain.Session{}, domain.ErrAccountDisabled
	}
	return u, sess, nil
}

// CreateAPIKeyInput specifies optional limits and spending cap for a new virtual API key.
type CreateAPIKeyInput struct {
	UserID         string
	Name           string
	AllowedModels  []string
	RPMLimit       *int
	MaxConcurrency *int
	BudgetMicro    *int64
	ExpiresAt      *time.Time
}

// CreateAPIKey mints a new virtual key (sk-rm-...) and persists only its SHA-256 hash.
func (s *Service) CreateAPIKey(
	ctx context.Context,
	userID, name string,
	allowedModels []string,
	rpmLimit, maxConcurrency *int,
	expiresAt *time.Time,
) (domain.APIKey, string, error) {
	return s.CreateAPIKeyWithOptions(ctx, CreateAPIKeyInput{
		UserID:         userID,
		Name:           name,
		AllowedModels:  allowedModels,
		RPMLimit:       rpmLimit,
		MaxConcurrency: maxConcurrency,
		ExpiresAt:      expiresAt,
	})
}

// CreateAPIKeyWithOptions mints a virtual key including an optional micro-credit budget cap.
func (s *Service) CreateAPIKeyWithOptions(ctx context.Context, in CreateAPIKeyInput) (domain.APIKey, string, error) {
	rawKey, prefix, hash, err := GenerateAPIKey()
	if err != nil {
		return domain.APIKey{}, "", err
	}
	rec, err := s.store.CreateAPIKey(ctx, domain.APIKey{
		UserID:         in.UserID,
		Name:           in.Name,
		KeyPrefix:      prefix,
		KeyHash:        hash,
		RawSecret:      rawKey,
		AllowedModels:  in.AllowedModels,
		RPMLimit:       in.RPMLimit,
		MaxConcurrency: in.MaxConcurrency,
		BudgetMicro:    in.BudgetMicro,
		Status:         "active",
		ExpiresAt:      in.ExpiresAt,
	})
	if err != nil {
		return domain.APIKey{}, "", err
	}
	return rec, rawKey, nil
}

// ExtractRawAPIKey extracts a virtual key across the 4 supported data-plane transports:
// 1) Authorization: Bearer, 2) x-api-key, 3) x-goog-api-key, 4) ?key= query param.
func ExtractRawAPIKey(r *http.Request) (rawKey, source string) {
	if r == nil {
		return "", ""
	}
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		if len(authz) > 7 && strings.EqualFold(authz[:7], "bearer ") {
			if tok := strings.TrimSpace(authz[7:]); tok != "" {
				return tok, "bearer"
			}
		}
	}
	if k := strings.TrimSpace(r.Header.Get("x-api-key")); k != "" {
		return k, "x-api-key"
	}
	if k := strings.TrimSpace(r.Header.Get("x-goog-api-key")); k != "" {
		return k, "x-goog-api-key"
	}
	if r.URL != nil {
		if k := strings.TrimSpace(r.URL.Query().Get("key")); k != "" {
			return k, "query_key"
		}
	}
	return "", ""
}

// AuthenticateAPIKey enforces the pre-routing keyless 401 probe guard and resolves effective tier limits.
func (s *Service) AuthenticateAPIKey(ctx context.Context, r *http.Request) (AuthContext, error) {
	rawKey, source := ExtractRawAPIKey(r)
	if rawKey == "" {
		return AuthContext{}, domain.ErrUnauthorized
	}
	key, err := s.store.GetAPIKeyByHash(ctx, HashSecret(rawKey))
	if err != nil {
		return AuthContext{}, domain.ErrUnauthorized
	}
	if key.Status != "active" {
		return AuthContext{}, domain.ErrUnauthorized
	}
	if key.ExpiresAt != nil && time.Now().UTC().After(*key.ExpiresAt) {
		return AuthContext{}, domain.ErrUnauthorized
	}
	user, err := s.store.GetUserByID(ctx, key.UserID)
	if err != nil {
		return AuthContext{}, domain.ErrUnauthorized
	}
	if user.Status != "active" {
		return AuthContext{}, domain.ErrAccountDisabled
	}
	limits, err := s.store.ResolveEffectiveUserLimits(ctx, user.ID)
	if err != nil {
		return AuthContext{}, err
	}
	s.store.TouchAPIKeyLastUsed(ctx, key.ID)
	return AuthContext{
		User:      user,
		Key:       key,
		Limits:    limits,
		KeySource: source,
	}, nil
}
