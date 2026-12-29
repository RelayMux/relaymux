package api

import (
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// WithAdminAPIToken enables optional stateless machine-to-machine Bearer authentication
// on /api/v1/admin/* endpoints for private loopback/VPC vertical storefronts.
func WithAdminAPIToken(token string) Option {
	return func(o *serverOptions) {
		o.adminAPIToken = strings.TrimSpace(token)
	}
}

// WithStorefrontAPIToken enables an optional least-privilege Bearer token restricted to
// commercial delivery endpoints (non-admin users, keys, entitlements, redemption, provisioning).
func WithStorefrontAPIToken(token string) Option {
	return func(o *serverOptions) {
		o.storefrontAPIToken = strings.TrimSpace(token)
	}
}

type entitlementSubscriptionView struct {
	ID           string `json:"id"`
	PlanID       string `json:"plan_id"`
	PlanRevision int64  `json:"plan_revision"`
	Status       string `json:"status"`
	StartsAt     any    `json:"starts_at"`
	ExpiresAt    any    `json:"expires_at"`
	WalletOptIn  bool   `json:"wallet_opt_in"`
}

type entitlementSummaryView struct {
	Subscription entitlementSubscriptionView `json:"subscription"`
	Plan         domain.SubscriptionPlan     `json:"plan"`
	WindowTotal  *domain.WindowUsage         `json:"window_total,omitempty"`
	Window5h     *domain.WindowUsage         `json:"window_5h,omitempty"`
	Window7d     *domain.WindowUsage         `json:"window_7d,omitempty"`
}

type scheduledEntitlementView struct {
	Subscription entitlementSubscriptionView `json:"subscription"`
	Plan         domain.SubscriptionPlan     `json:"plan"`
}

func toEntitlementSummaryView(item domain.ActiveSubscriptionSummary) entitlementSummaryView {
	return entitlementSummaryView{
		Subscription: entitlementSubscriptionView{
			ID:           item.Subscription.ID,
			PlanID:       item.Subscription.PlanID,
			PlanRevision: item.Subscription.PlanRevision,
			Status:       item.Subscription.Status,
			StartsAt:     item.Subscription.StartsAt,
			ExpiresAt:    item.Subscription.ExpiresAt,
			WalletOptIn:  item.Subscription.WalletOptIn,
		},
		Plan:        item.Plan,
		WindowTotal: item.WindowTotal,
		Window5h:    item.Window5h,
		Window7d:    item.Window7d,
	}
}

func toScheduledEntitlementView(item domain.ScheduledEntitlementSummary) scheduledEntitlementView {
	return scheduledEntitlementView{
		Subscription: entitlementSubscriptionView{
			ID:           item.Subscription.ID,
			PlanID:       item.Subscription.PlanID,
			PlanRevision: item.Subscription.PlanRevision,
			Status:       item.Subscription.Status,
			StartsAt:     item.Subscription.StartsAt,
			ExpiresAt:    item.Subscription.ExpiresAt,
			WalletOptIn:  item.Subscription.WalletOptIn,
		},
		Plan: item.Plan,
	}
}

// handleDataEntitlements serves GET /v1/entitlements authenticated by a customer virtual API key.
// It returns wallet balances, key budget/scope, active entitlements in deduction priority order,
// and scheduled renewals without exposing any supplier, routing, or procurement fields.
func (s *Server) handleDataEntitlements(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	ctx := r.Context()
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	bal, err := s.ledger.BalanceSummary(ctx, ac.User.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	keyRec, err := s.fullStore.GetAPIKeyByID(ctx, ac.Key.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	active, err := s.subscription.ActiveSummaries(ctx, ac.User.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	scheduled, err := s.subscription.ScheduledSummaries(ctx, ac.User.ID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	activeViews := make([]entitlementSummaryView, 0, len(active))
	for _, item := range active {
		activeViews = append(activeViews, toEntitlementSummaryView(item))
	}
	scheduledViews := make([]scheduledEntitlementView, 0, len(scheduled))
	for _, item := range scheduled {
		scheduledViews = append(scheduledViews, toScheduledEntitlementView(item))
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": cfg.BaseCurrency,
		"wallet": map[string]any{
			"balance_micro": bal.BalanceMicro,
			"held_micro":    bal.HeldMicro,
			"debt_micro":    bal.DebtMicro,
		},
		"key": map[string]any{
			"id":             keyRec.ID,
			"name":           keyRec.Name,
			"key_prefix":     keyRec.KeyPrefix,
			"budget_micro":   keyRec.BudgetMicro,
			"spent_micro":    keyRec.SpentMicro,
			"held_micro":     keyRec.HeldMicro,
			"allowed_models": keyRec.AllowedModels,
			"expires_at":     keyRec.ExpiresAt,
		},
		"active_entitlements":    activeViews,
		"scheduled_entitlements": scheduledViews,
	})
}

// handleAdminUserEntitlements serves GET /api/v1/admin/users/{id}/entitlements using the same
// active/scheduled entitlement view as GET /v1/entitlements without requiring an active API key.
func (s *Server) handleAdminUserEntitlements(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := strings.TrimSpace(r.PathValue("id"))
	u, err := s.fullStore.GetUserByID(ctx, userID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if isStorefrontCaller(ctx) && u.Role == domain.RoleAdmin {
		writeProtocolError(w, "", http.StatusForbidden, "forbidden", "storefront token cannot access admin users", "")
		return
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	bal, err := s.ledger.BalanceSummary(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	active, err := s.subscription.ActiveSummaries(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	scheduled, err := s.subscription.ScheduledSummaries(ctx, u.ID)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	activeViews := make([]entitlementSummaryView, 0, len(active))
	for _, item := range active {
		activeViews = append(activeViews, toEntitlementSummaryView(item))
	}
	scheduledViews := make([]scheduledEntitlementView, 0, len(scheduled))
	for _, item := range scheduled {
		scheduledViews = append(scheduledViews, toScheduledEntitlementView(item))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_currency": cfg.BaseCurrency,
		"user_id":       u.ID,
		"user_status":   u.Status,
		"wallet": map[string]any{
			"balance_micro": bal.BalanceMicro,
			"held_micro":    bal.HeldMicro,
			"debt_micro":    bal.DebtMicro,
		},
		"active_entitlements":    activeViews,
		"scheduled_entitlements": scheduledViews,
	})
}
