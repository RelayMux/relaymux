package ledger

import (
	"context"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// BalanceSummary reports a user's exact int64 micro-credit balance, active holds, and debt.
type BalanceSummary struct {
	UserID       string `json:"user_id"`
	BalanceMicro int64  `json:"balance_micro"`
	HeldMicro    int64  `json:"held_micro"`
	DebtMicro    int64  `json:"debt_micro"`
}

// Service orchestrates atomic CAS Hold/Settle/Release transitions and debt auto-repayment.
type Service struct {
	store *store.Store
	cfg   HoldConfig
}

// NewService creates a ledger service backed by Store.
func NewService(st *store.Store, cfg HoldConfig) *Service {
	if cfg.GlobalMinMicro <= 0 {
		cfg = DefaultHoldConfig()
	}
	return &Service{store: st, cfg: cfg}
}

// HoldConfig returns the active dynamic hold bounds.
func (s *Service) HoldConfig() HoldConfig {
	return s.cfg
}

// Hold atomically reserves funds into held_micro via SQL CAS and rejects indebted accounts.
func (s *Service) Hold(ctx context.Context, req store.HoldRequest) (domain.Hold, error) {
	return s.store.HoldBalance(ctx, req)
}

// Settle atomically finalizes a held request, refunding surplus or recording unpaid excess to user_debts.
func (s *Service) Settle(ctx context.Context, requestID string, actualMicro int64, note string) (store.SettleResult, error) {
	return s.store.SettleHold(ctx, requestID, actualMicro, note)
}

// Release atomically refunds a held request after non-billable upstream failure.
func (s *Service) Release(ctx context.Context, requestID, note string) (bool, error) {
	return s.store.ReleaseHold(ctx, requestID, note)
}

// Adjust applies a topup or admin balance adjustment, repaying user_debts first on positive inflow.
func (s *Service) Adjust(ctx context.Context, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (store.AdjustResult, error) {
	return s.store.AdjustUserBalance(ctx, userID, deltaMicro, eventType, note, idempotencyKey)
}

func (s *Service) AdminAdjust(ctx context.Context, actor domain.Actor, userID string, deltaMicro int64, eventType, note, idempotencyKey string) (store.AdjustResult, error) {
	return s.store.AdjustBalanceAs(ctx, actor, userID, deltaMicro, eventType, note, idempotencyKey)
}

// BalanceSummary returns exact balance, held, and debt figures for a user.
func (s *Service) BalanceSummary(ctx context.Context, userID string) (BalanceSummary, error) {
	u, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return BalanceSummary{}, err
	}
	debt, err := s.store.GetUserDebt(ctx, userID)
	if err != nil {
		return BalanceSummary{}, err
	}
	return BalanceSummary{
		UserID:       u.ID,
		BalanceMicro: u.BalanceMicro,
		HeldMicro:    u.HeldMicro,
		DebtMicro:    debt,
	}, nil
}

func (s *Service) FinalizeUsage(ctx context.Context, rec domain.UsageRecord, release bool, cost *domain.SupplierCost) error {
	return s.store.FinalizePurchase(ctx, rec, release, cost)
}
