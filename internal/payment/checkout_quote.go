package payment

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Service) QuoteOrder(ctx context.Context, user string, in CreateOrderInput) (domain.CheckoutQuote, error) {
	q := domain.CheckoutQuote{UserID: user, Kind: strings.TrimSpace(in.Kind), Currency: in.Currency}
	cfg, err := s.store.PaymuxSettings(ctx, false)
	if err != nil {
		return q, err
	}
	q.Unit = cfg.CurrencyUnits[q.Currency]
	if !cfg.Enabled || q.Unit <= 0 || in.QuoteID != "" || in.AmountMicro != 0 {
		return q, domain.ErrInvalidConfig
	}
	epoch, err := s.store.LedgerCurrency(ctx)
	if err != nil {
		return q, err
	}
	if !epoch.Currency.Valid() {
		return q, domain.ErrInvalidConfig
	}
	now := s.nowFn().UTC()
	q.Settlement = domain.PaymentSettlementQuote{Generation: epoch.Generation, Currency: epoch.Currency, ExpiresAt: now.Add(10 * time.Minute).Unix()}
	if q.Currency != epoch.Currency {
		fx, err := s.store.LatestFX(ctx)
		if err != nil {
			return q, err
		}
		if fx.Stale(now) || fx.QuotedAt.After(now) {
			return q, domain.ErrConflict
		}
		q.Settlement.RatePPM, q.Settlement.RateSource = fx.RatePPM, fx.Source
		q.Settlement.ExpiresAt = min(q.Settlement.ExpiresAt, fx.QuotedAt.Add(domain.FXStaleAfter).Unix())
		if q.Settlement.ExpiresAt <= now.Unix() {
			return q, domain.ErrConflict
		}
	}
	switch q.Kind {
	case "topup":
		amount, err := strconv.ParseInt(in.AmountExact, 10, 64)
		if err != nil || amount <= 0 || amount%q.Unit != 0 || strconv.FormatInt(amount, 10) != in.AmountExact || in.PlanID != "" {
			return q, domain.ErrInvalidConfig
		}
		q.Amount = amount
		q.Settlement.Amount = domain.CheckoutEquivalent(q)
	case "plan":
		plan, err := s.store.GetLatestPlan(ctx, strings.TrimSpace(in.PlanID))
		if err != nil {
			return q, err
		}
		if !plan.Enabled || plan.PriceMicro <= 0 || in.AmountExact != "" {
			return q, domain.ErrInvalidConfig
		}
		q.PlanID, q.PlanRevision, q.Settlement.Amount = plan.ID, plan.Revision, plan.PriceMicro
		q.Amount = domain.CheckoutCharge(q)
	default:
		return q, domain.ErrInvalidConfig
	}
	if q.Amount <= 0 || q.Settlement.Amount <= 0 {
		return q, domain.ErrInvalidConfig
	}
	return s.store.SaveCheckoutQuote(ctx, q, now)
}

func (s *Service) confirmOrder(ctx context.Context, user string, in CreateOrderInput) (domain.PaymentOrder, error) {
	q, err := s.store.CheckoutQuote(ctx, user, in.QuoteID)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	if q.Kind != in.Kind || in.AmountMicro != 0 || in.AmountExact != "" || in.Currency != "" || in.PlanID != "" || s.nowFn().Unix() >= q.Settlement.ExpiresAt {
		return domain.PaymentOrder{}, domain.ErrConflict
	}
	cfg, err := s.store.PaymuxSettings(ctx, true)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	subject := "Account Wallet Top-up"
	if q.Kind == "plan" {
		plan, err := s.store.GetPlanRevision(ctx, q.PlanID, q.PlanRevision)
		if err != nil {
			return domain.PaymentOrder{}, err
		}
		subject = "Subscription: " + plan.Name
	}
	o, err := s.store.ConfirmCheckout(ctx, q)
	if err != nil {
		return domain.PaymentOrder{}, err
	}
	return s.checkout(ctx, cfg, o, subject, in.ReturnURL)
}
