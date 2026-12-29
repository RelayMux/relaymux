package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type activeSubCandidate struct {
	sub  domain.UserSubscription
	plan domain.SubscriptionPlan
}

func marshalModelWeights(weights map[string]int64) string {
	if len(weights) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(weights)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func unmarshalModelWeights(raw string) map[string]int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var out map[string]int64
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func planHasWildcardScope(scope []string) bool {
	for _, s := range scope {
		if strings.TrimSpace(s) == "*" {
			return true
		}
	}
	return false
}

func planCoversModelAndModality(plan domain.SubscriptionPlan, req HoldRequest) bool {
	if !planCoversModel(plan.ModelScope, req.ModelID) {
		return false
	}
	if plan.NormalizedQuotaUnit() == domain.QuotaUnitTokens {
		if req.ModelBillingMode != "" && req.ModelBillingMode != domain.BillingPerToken {
			return false
		}
	}
	return true
}

func safeMulInt64(a, b int64) int64 {
	if a <= 0 || b <= 0 {
		return 0
	}
	if a > math.MaxInt64/b {
		return math.MaxInt64
	}
	return a * b
}

func safeAddInt64(a, b int64) int64 {
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func computeHoldQuotaUnits(plan domain.SubscriptionPlan, req HoldRequest) int64 {
	switch plan.NormalizedQuotaUnit() {
	case domain.QuotaUnitTokens:
		inToks := max(int64(0), req.EstInputTokens)
		outToks := max(int64(0), req.EstOutputTokens)
		weighted := safeAddInt64(inToks, safeMulInt64(outToks, plan.NormalizedOutputTokenWeight()))
		if weighted < 1 {
			weighted = 1
		}
		return safeMulInt64(weighted, plan.WeightForModel(req.ModelID))
	case domain.QuotaUnitRequests:
		n := req.RequestedUnits
		if n < 1 {
			n = 1
		}
		return safeMulInt64(n, plan.WeightForModel(req.ModelID))
	default:
		return req.HoldMicro
	}
}

func extractReplayImageUnits(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var sample struct {
		Quantities map[string]int64 `json:"quantities"`
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		return 0
	}
	if images := sample.Quantities["images"]; images > 0 {
		return images
	}
	return 0
}

func computeSettleQuotaUnits(plan domain.SubscriptionPlan, modelID string, holdUnits, actualMicro int64, pending *pendingUsage) int64 {
	switch plan.NormalizedQuotaUnit() {
	case domain.QuotaUnitTokens:
		if pending == nil {
			return max(int64(0), holdUnits)
		}
		rec := pending.Record
		inToks := safeAddInt64(safeAddInt64(max(int64(0), rec.InputTokens), max(int64(0), rec.CachedInputTokens)), max(int64(0), rec.CacheWriteTokens))
		outToks := safeAddInt64(max(int64(0), rec.OutputTokens), max(int64(0), rec.ReasoningTokens))
		weighted := safeAddInt64(inToks, safeMulInt64(outToks, plan.NormalizedOutputTokenWeight()))
		return safeMulInt64(weighted, plan.WeightForModel(modelID))
	case domain.QuotaUnitRequests:
		weight := plan.WeightForModel(modelID)
		if pending != nil {
			if images := extractReplayImageUnits(pending.ReplayUsage); images > 0 {
				return safeMulInt64(images, weight)
			}
		}
		if holdUnits > 0 {
			return holdUnits
		}
		return weight
	default:
		return actualMicro
	}
}

func sortActiveSubCandidates(items []activeSubCandidate) {
	sort.SliceStable(items, func(i, j int) bool {
		wi := planHasWildcardScope(items[i].plan.ModelScope)
		wj := planHasWildcardScope(items[j].plan.ModelScope)
		if wi != wj {
			return !wi
		}
		if !items[i].sub.ExpiresAt.Equal(items[j].sub.ExpiresAt) {
			return items[i].sub.ExpiresAt.Before(items[j].sub.ExpiresAt)
		}
		ti := items[i].plan.QuotaTotal != nil
		tj := items[j].plan.QuotaTotal != nil
		if ti != tj {
			return ti
		}
		if !items[i].sub.StartsAt.Equal(items[j].sub.StartsAt) {
			return items[i].sub.StartsAt.Before(items[j].sub.StartsAt)
		}
		return items[i].sub.ID < items[j].sub.ID
	})
}

func preferQuotaExceeded(current, next *domain.QuotaExceededError) *domain.QuotaExceededError {
	if current == nil {
		return next
	}
	if next == nil {
		return current
	}
	curRolling := current.LimitingWindow == domain.WindowKind5h || current.LimitingWindow == domain.WindowKind7d
	nextRolling := next.LimitingWindow == domain.WindowKind5h || next.LimitingWindow == domain.WindowKind7d
	if nextRolling && !curRolling {
		return next
	}
	if curRolling && nextRolling && next.ResetsAt.Before(current.ResetsAt) {
		return next
	}
	return current
}

func (s *Store) validatePlanModelsTx(ctx context.Context, tx *sql.Tx, p domain.SubscriptionPlan) error {
	if p.NormalizedQuotaUnit() != domain.QuotaUnitTokens {
		return nil
	}
	for _, raw := range p.ModelScope {
		modelID := strings.TrimSpace(raw)
		if modelID == "" || modelID == "*" {
			continue
		}
		var billingMode string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT billing_mode FROM models WHERE id = ?`), modelID).Scan(&billingMode)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		if domain.BillingMode(billingMode) != domain.BillingPerToken {
			return fmt.Errorf("%w: token quota plan cannot explicitly target non-token model %q (%s)", domain.ErrInvalidConfig, modelID, billingMode)
		}
	}
	return nil
}

func (s *Store) loadPlanMeteringForSubTx(ctx context.Context, tx *sql.Tx, subID string) (domain.SubscriptionPlan, error) {
	var (
		unit, weightsJSON string
		outWeight         int64
	)
	err := tx.QueryRowContext(ctx, s.rebind(`
		SELECT p.quota_unit, p.model_weights_json, p.output_token_weight
		FROM user_subscriptions us
		JOIN subscription_plans p ON p.id = us.plan_id AND p.revision = us.plan_revision
		WHERE us.id = ?
	`), subID).Scan(&unit, &weightsJSON, &outWeight)
	if err != nil {
		return domain.SubscriptionPlan{}, err
	}
	return domain.SubscriptionPlan{
		QuotaUnit:         domain.NormalizeQuotaUnit(unit),
		ModelWeights:      unmarshalModelWeights(weightsJSON),
		OutputTokenWeight: outWeight,
	}, nil
}

func windowBounds(kind string, startsAt, expiresAt, now time.Time) (time.Time, time.Time) {
	switch kind {
	case domain.WindowKindTotal:
		return startsAt.UTC(), expiresAt.UTC()
	case domain.WindowKind5h:
		return domain.AnchorWindow(startsAt, now, domain.Window5hDuration)
	case domain.WindowKind7d:
		return domain.AnchorWindow(startsAt, now, domain.Window7dDuration)
	default:
		return startsAt.UTC(), expiresAt.UTC()
	}
}
