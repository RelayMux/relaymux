package subscription

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	redeemMaxAttemptsPerMin = 10
	redeemWindow            = time.Minute
	maxBatchCodes           = 1000
)

// Service orchestrates subscription plans, anchored quota summaries, and redemption code lifecycle.
type Service struct {
	store *store.Store
	nowFn func() time.Time

	mu             sync.Mutex
	redeemAttempts map[string][]time.Time
}

// NewService creates a subscription & redemption service backed by Store.
func NewService(st *store.Store) *Service {
	return &Service{
		store:          st,
		nowFn:          time.Now,
		redeemAttempts: make(map[string][]time.Time),
	}
}

func (s *Service) CreatePlan(ctx context.Context, actor domain.Actor, p domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	return s.store.CreatePlan(ctx, actor, p)
}

func (s *Service) UpdatePlan(ctx context.Context, actor domain.Actor, p domain.SubscriptionPlan) (domain.SubscriptionPlan, error) {
	return s.store.UpdatePlan(ctx, actor, p)
}

func (s *Service) ListPlans(ctx context.Context) ([]domain.SubscriptionPlan, error) {
	return s.store.ListLatestPlans(ctx, false)
}

func (s *Service) ListPublicPlans(ctx context.Context) ([]domain.SubscriptionPlan, error) {
	return s.store.ListLatestPlans(ctx, true)
}

func (s *Service) AdminGrantSubscription(ctx context.Context, actor domain.Actor, userID, planID string) (domain.UserSubscription, error) {
	return s.store.AdminGrantSubscription(ctx, actor, userID, planID, s.nowFn().UTC())
}

func (s *Service) AdminGrantSubscriptionWithOptions(ctx context.Context, actor domain.Actor, userID, planID string, opts store.AdminGrantSubscriptionOptions) (domain.UserSubscription, bool, error) {
	return s.store.AdminGrantSubscriptionWithOptions(ctx, actor, userID, planID, s.nowFn().UTC(), opts)
}

func (s *Service) ActiveSummary(ctx context.Context, userID string) (*domain.ActiveSubscriptionSummary, error) {
	return s.store.GetActiveSubscription(ctx, userID, s.nowFn().UTC())
}

func (s *Service) ActiveSummaries(ctx context.Context, userID string) ([]domain.ActiveSubscriptionSummary, error) {
	return s.store.ListActiveSubscriptions(ctx, userID, s.nowFn().UTC())
}

func (s *Service) ScheduledSummaries(ctx context.Context, userID string) ([]domain.ScheduledEntitlementSummary, error) {
	return s.store.ListScheduledSubscriptions(ctx, userID, s.nowFn().UTC())
}

func (s *Service) SetWalletOptIn(ctx context.Context, userID string, optIn bool) (domain.UserSubscription, error) {
	return s.store.SetSubscriptionWalletOptIn(ctx, userID, optIn)
}

// CreateRedeemBatch generates cryptographically random 80-bit Crockford codes, stores SHA-256 hashes only,
// and returns the plaintext codes and CSV export once.
func (s *Service) CreateRedeemBatch(ctx context.Context, actor domain.Actor, req domain.RedeemBatch) (domain.RedeemBatchCreated, error) {
	if req.CodeCount < 1 || req.CodeCount > maxBatchCodes {
		return domain.RedeemBatchCreated{}, fmt.Errorf("%w: code_count must be between 1 and %d", domain.ErrInvalidConfig, maxBatchCodes)
	}
	records := make([]store.RedeemCodeRecord, 0, req.CodeCount)
	plainCodes := make([]string, 0, req.CodeCount)
	seen := make(map[string]bool, req.CodeCount)
	for len(records) < req.CodeCount {
		plain, hash, hint, err := GenerateRedeemCode()
		if err != nil {
			return domain.RedeemBatchCreated{}, err
		}
		if seen[hash] {
			continue
		}
		seen[hash] = true
		plainCodes = append(plainCodes, plain)
		records = append(records, store.RedeemCodeRecord{CodeHash: hash, CodeHint: hint})
	}

	batch, err := s.store.CreateRedeemBatch(ctx, actor, req, records)
	if err != nil {
		return domain.RedeemBatchCreated{}, err
	}

	var csv strings.Builder
	csv.WriteString("code,batch_id,kind,expires_at\n")
	expStr := ""
	if batch.CodeExpiresAt != nil {
		expStr = batch.CodeExpiresAt.UTC().Format(time.RFC3339)
	}
	for _, code := range plainCodes {
		fmt.Fprintf(&csv, "%s,%s,%s,%s\n", code, batch.ID, batch.Kind, expStr)
	}

	return domain.RedeemBatchCreated{
		Batch: batch,
		Codes: plainCodes,
		CSV:   csv.String(),
	}, nil
}

func (s *Service) ListRedeemBatches(ctx context.Context) ([]domain.RedeemBatch, error) {
	return s.store.ListRedeemBatches(ctx)
}

func (s *Service) RevokeRedeemBatch(ctx context.Context, actor domain.Actor, batchID string) (int64, error) {
	return s.store.RevokeRedeemBatch(ctx, actor, batchID)
}

// Redeem enforces a 10 attempts/min/user limit and returns a uniform ErrInvalidRedeemCode
// for malformed, unknown, used, revoked, or expired codes.
func (s *Service) Redeem(ctx context.Context, userID, rawCode string) (domain.RedeemResult, error) {
	now := s.nowFn().UTC()
	if !s.allowRedeemAttempt(userID, now) {
		return domain.RedeemResult{}, domain.ErrRedeemRateLimited
	}
	_, hash, ok := CanonicalizeAndHashRedeemCode(rawCode)
	if !ok {
		return domain.RedeemResult{}, domain.ErrInvalidRedeemCode
	}
	return s.store.RedeemCode(ctx, userID, hash, now)
}

func (s *Service) allowRedeemAttempt(userID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := now.Add(-redeemWindow)
	prev := s.redeemAttempts[userID]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= redeemMaxAttemptsPerMin {
		s.redeemAttempts[userID] = kept
		return false
	}
	s.redeemAttempts[userID] = append(kept, now)
	return true
}
