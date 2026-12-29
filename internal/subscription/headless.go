package subscription

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	maxBatchProvisionCount = 100
	defaultEmailPrefix     = "guest"
	defaultEmailDomain     = "headless.local"
)

// ProvisionRequest configures atomic single-tx user + redeem + virtual key provisioning.
type ProvisionRequest struct {
	Code           string
	EmailPrefix    string
	EmailDomain    string
	TierID         string
	UpdatedBy      string
	KeyName        string
	AllowedModels  []string
	AllowedIPs     []string
	RPMLimit       *int
	MaxConcurrency *int
	BudgetMicro    *int64
	KeyExpiresAt   *time.Time
}

// BatchProvisionRequest configures atomic batch creation of isolated users, subscriptions, and keys.
type BatchProvisionRequest struct {
	PlanID          string
	TierID          string
	UpdatedBy       string
	EmailPrefix     string
	EmailDomain     string
	KeyName         string
	AllowedModels   []string
	AllowedIPs      []string
	RPMLimit        *int
	MaxConcurrency  *int
	BudgetMicro     *int64
	KeyExpiresAt    *time.Time
	Count           int
	SourceRefPrefix string
}

// AdminRedeem redeems a code on behalf of an existing user without browser-user rate limits.
// Missing target users consistently return domain.ErrNotFound even when the code is malformed.
func (s *Service) AdminRedeem(ctx context.Context, actor domain.Actor, userID, rawCode string) (domain.RedeemResult, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.RedeemResult{}, domain.ErrNotFound
	}
	_, hash, ok := CanonicalizeAndHashRedeemCode(rawCode)
	if !ok {
		if _, err := s.store.GetUserByID(ctx, userID); err != nil {
			return domain.RedeemResult{}, err
		}
		return domain.RedeemResult{}, domain.ErrInvalidRedeemCode
	}
	return s.store.AdminRedeemCode(ctx, actor, userID, hash, s.nowFn().UTC())
}

// InspectRedeemCode performs a read-only check of a redemption code without modifying state.
func (s *Service) InspectRedeemCode(ctx context.Context, rawCode string) (domain.RedeemCodeInspection, error) {
	_, hash, ok := CanonicalizeAndHashRedeemCode(rawCode)
	if !ok {
		return domain.RedeemCodeInspection{Valid: false, Status: "invalid_format"}, nil
	}
	return s.store.InspectRedeemCode(ctx, hash, s.nowFn().UTC())
}

// RevokeRedeemCode revokes a single unused redemption code and writes an audit entry.
func (s *Service) RevokeRedeemCode(ctx context.Context, actor domain.Actor, rawCode string) (domain.RedeemCodeRevokeResult, error) {
	_, hash, ok := CanonicalizeAndHashRedeemCode(rawCode)
	if !ok {
		return domain.RedeemCodeRevokeResult{}, domain.ErrInvalidRedeemCode
	}
	return s.store.RevokeSingleRedeemCode(ctx, actor, hash)
}

// ProvisionWithRedeemCode validates a code and atomically creates a headless user, optional tier,
// redemption fulfillment, and virtual API key with zero ghost users on failure.
func (s *Service) ProvisionWithRedeemCode(ctx context.Context, actor domain.Actor, req ProvisionRequest) (domain.HeadlessProvisionResult, error) {
	_, codeHash, ok := CanonicalizeAndHashRedeemCode(req.Code)
	if !ok {
		return domain.HeadlessProvisionResult{}, domain.ErrInvalidRedeemCode
	}
	prefix, domainPart, err := normalizeSyntheticEmailParts(req.EmailPrefix, req.EmailDomain)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	email, err := generateSyntheticEmail(prefix, domainPart)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	passHash, err := auth.LockedPasswordHash()
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	rawKey, keyPrefix, keyHash, err := auth.GenerateAPIKey()
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	keyName := strings.TrimSpace(req.KeyName)
	if keyName == "" {
		keyName = "auto-provisioned"
	}
	return s.store.ProvisionWithRedeemCode(ctx, actor, store.ProvisionWithRedeemCodeInput{
		CodeHash:       codeHash,
		Email:          email,
		PasswordHash:   passHash,
		TierID:         strings.TrimSpace(req.TierID),
		UpdatedBy:      strings.TrimSpace(req.UpdatedBy),
		KeyName:        keyName,
		KeyPrefix:      keyPrefix,
		KeyHash:        keyHash,
		RawSecret:      rawKey,
		AllowedModels:  req.AllowedModels,
		AllowedIPs:     req.AllowedIPs,
		RPMLimit:       req.RPMLimit,
		MaxConcurrency: req.MaxConcurrency,
		BudgetMicro:    req.BudgetMicro,
		KeyExpiresAt:   req.KeyExpiresAt,
		Now:            s.nowFn().UTC(),
	})
}

// BatchProvisionSubscriptions atomically creates isolated users, grants a subscription plan,
// and mints virtual API keys along with an RFC 4180 CSV export.
func (s *Service) BatchProvisionSubscriptions(ctx context.Context, actor domain.Actor, req BatchProvisionRequest) (domain.BatchProvisionResult, error) {
	if req.Count < 1 || req.Count > maxBatchProvisionCount {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: count must be between 1 and %d", domain.ErrInvalidConfig, maxBatchProvisionCount)
	}
	planID := strings.TrimSpace(req.PlanID)
	if planID == "" {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: plan_id is required", domain.ErrInvalidConfig)
	}
	prefix, domainPart, err := normalizeSyntheticEmailParts(req.EmailPrefix, req.EmailDomain)
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}
	sourcePrefix := strings.TrimSpace(req.SourceRefPrefix)
	if len(sourcePrefix) > 96 {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: source_ref_prefix must be at most 96 characters", domain.ErrInvalidConfig)
	}
	if sourcePrefix == "" {
		suffix, err := randomHex(8)
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		sourcePrefix = "batch_" + suffix
	}
	keyName := strings.TrimSpace(req.KeyName)
	if keyName == "" {
		keyName = "batch-provisioned"
	}

	items := make([]store.BatchProvisionAccountInput, 0, req.Count)
	for i := 0; i < req.Count; i++ {
		email, err := generateSyntheticEmail(prefix, domainPart)
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		passHash, err := auth.LockedPasswordHash()
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		rawKey, keyPrefix, keyHash, err := auth.GenerateAPIKey()
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		items = append(items, store.BatchProvisionAccountInput{
			Email:        email,
			PasswordHash: passHash,
			KeyName:      keyName,
			KeyPrefix:    keyPrefix,
			KeyHash:      keyHash,
			RawSecret:    rawKey,
			SourceRef:    fmt.Sprintf("%s:%04d", sourcePrefix, i+1),
		})
	}

	res, err := s.store.BatchProvisionSubscriptions(ctx, actor, store.BatchProvisionInput{
		PlanID:          planID,
		TierID:          strings.TrimSpace(req.TierID),
		UpdatedBy:       strings.TrimSpace(req.UpdatedBy),
		AllowedModels:   req.AllowedModels,
		AllowedIPs:      req.AllowedIPs,
		RPMLimit:        req.RPMLimit,
		MaxConcurrency:  req.MaxConcurrency,
		BudgetMicro:     req.BudgetMicro,
		KeyExpiresAt:    req.KeyExpiresAt,
		SourceRefPrefix: sourcePrefix,
		Items:           items,
		Now:             s.nowFn().UTC(),
	})
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}
	csvText, err := renderBatchProvisionCSV(res.Items)
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}
	res.CSV = csvText
	return res, nil
}

func normalizeSyntheticEmailParts(rawPrefix, rawDomain string) (string, string, error) {
	prefix := strings.ToLower(strings.TrimSpace(rawPrefix))
	if prefix == "" {
		prefix = defaultEmailPrefix
	}
	if len(prefix) > 32 {
		return "", "", fmt.Errorf("%w: email_prefix must be at most 32 characters", domain.ErrInvalidConfig)
	}
	for i := 0; i < len(prefix); i++ {
		ch := prefix[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-') {
			return "", "", fmt.Errorf("%w: email_prefix contains invalid characters", domain.ErrInvalidConfig)
		}
	}

	domainPart := strings.ToLower(strings.TrimSpace(rawDomain))
	if domainPart == "" {
		domainPart = defaultEmailDomain
	}
	if len(domainPart) > 128 || strings.HasPrefix(domainPart, ".") || strings.HasSuffix(domainPart, ".") || strings.Contains(domainPart, "..") || !strings.Contains(domainPart, ".") {
		return "", "", fmt.Errorf("%w: email_domain must be a valid domain", domain.ErrInvalidConfig)
	}
	for i := 0; i < len(domainPart); i++ {
		ch := domainPart[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '.' || ch == '-') {
			return "", "", fmt.Errorf("%w: email_domain contains invalid characters", domain.ErrInvalidConfig)
		}
	}
	return prefix, domainPart, nil
}

func generateSyntheticEmail(prefix, domainPart string) (string, error) {
	suffix, err := randomHex(8)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s_%s@%s", prefix, suffix, domainPart), nil
}

func randomHex(nBytes int) (string, error) {
	if nBytes <= 0 {
		return "", errors.New("random byte count must be positive")
	}
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func renderBatchProvisionCSV(items []domain.BatchProvisionItem) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"user_id", "email", "key_id", "key_prefix", "secret", "subscription_id", "expires_at"}); err != nil {
		return "", err
	}
	for _, it := range items {
		if err := w.Write([]string{
			it.UserID,
			it.Email,
			it.KeyID,
			it.KeyPrefix,
			it.Secret,
			it.SubscriptionID,
			it.ExpiresAt.UTC().Format(time.RFC3339),
		}); err != nil {
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	return buf.String(), nil
}
