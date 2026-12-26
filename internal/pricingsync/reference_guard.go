package pricingsync

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	MaxBreakerAlerts = 50

	BreakerKindPriceSpike   = "price_spike"
	BreakerKindNonPositive  = "non_positive_price"
	BreakerKindCoverageDrop = "coverage_drop"
)

// ReferenceGuardResult summarizes whether a candidate reference snapshot tripped
// any safety guardrail compared to the active baseline.
type ReferenceGuardResult struct {
	Tripped bool
	Reason  string
	Alerts  []domain.ReferenceBreakerAlert
}

// EvaluateReferenceGuardrails evaluates exact rational safety rules against a
// candidate reference price snapshot before allowing automatic activation.
func EvaluateReferenceGuardrails(previous, candidate []domain.ReferencePrice, boundModels map[string]bool) ReferenceGuardResult {
	var (
		res           ReferenceGuardResult
		totalAlerts   int
		spikeCount    int
		nonPosCount   int
		coverageAlert bool
	)

	addAlert := func(a domain.ReferenceBreakerAlert) {
		res.Tripped = true
		totalAlerts++
		switch a.Kind {
		case BreakerKindPriceSpike:
			spikeCount++
		case BreakerKindNonPositive:
			nonPosCount++
		case BreakerKindCoverageDrop:
			coverageAlert = true
		}
		if len(res.Alerts) < MaxBreakerAlerts {
			res.Alerts = append(res.Alerts, a)
		}
	}

	prevByKey := make(map[domain.ReferenceKey]domain.ReferencePrice, len(previous))
	var prevValid int64
	for _, row := range previous {
		if row.State == "priced" && row.Basis > 0 {
			prevByKey[row.ReferenceKey] = row
			if row.PriceMicro >= 0 {
				prevValid++
			}
		}
	}

	var nextValid int64
	for _, row := range candidate {
		if row.State == "priced" && row.Basis > 0 && row.PriceMicro >= 0 {
			nextValid++
		}

		// Rule 2a: negative price or negative raw numeric value.
		if row.State == "priced" && row.PriceMicro < 0 {
			addAlert(domain.ReferenceBreakerAlert{
				Kind:      BreakerKindNonPositive,
				Model:     row.Model,
				Meter:     row.Meter,
				Candidate: formatRatePer1M(row),
				Message:   fmt.Sprintf("negative price for %s (%s)", row.Model, row.Meter),
			})
			continue
		}
		if row.State == "unsupported" && isNegativeNumericRaw(row.Raw) {
			addAlert(domain.ReferenceBreakerAlert{
				Kind:      BreakerKindNonPositive,
				Model:     row.Model,
				Meter:     row.Meter,
				Candidate: row.Raw,
				Message:   fmt.Sprintf("negative raw price %s for %s (%s)", row.Raw, row.Model, row.Meter),
			})
			continue
		}

		old, hasOld := prevByKey[row.ReferenceKey]

		// Rule 2b: previously positive price dropped to <= 0.
		if hasOld && old.PriceMicro > 0 && row.State == "priced" && row.PriceMicro <= 0 {
			addAlert(domain.ReferenceBreakerAlert{
				Kind:      BreakerKindNonPositive,
				Model:     row.Model,
				Meter:     row.Meter,
				Previous:  formatRatePer1M(old),
				Candidate: formatRatePer1M(row),
				Message:   fmt.Sprintf("positive price dropped to <= 0 for %s (%s)", row.Model, row.Meter),
			})
			continue
		}

		// Rule 2c: bound/followed model input or output token price <= 0.
		if isBoundModel(row.Model, boundModels) &&
			(row.Meter == "input_tokens" || row.Meter == "output_tokens") &&
			row.State == "priced" && row.PriceMicro <= 0 {
			addAlert(domain.ReferenceBreakerAlert{
				Kind:      BreakerKindNonPositive,
				Model:     row.Model,
				Meter:     row.Meter,
				Candidate: formatRatePer1M(row),
				Message:   fmt.Sprintf("bound model %s has non-positive %s price", row.Model, row.Meter),
			})
			continue
		}

		// Rule 1: single-step price spike/drop > ±50% (exact: 2*|new-old| > old).
		if hasOld && old.PriceMicro > 0 && row.State == "priced" && row.Basis > 0 && row.PriceMicro > 0 {
			if exceedsRelativeHalf(old, row) {
				addAlert(domain.ReferenceBreakerAlert{
					Kind:      BreakerKindPriceSpike,
					Model:     row.Model,
					Meter:     row.Meter,
					Previous:  formatRatePer1M(old),
					Candidate: formatRatePer1M(row),
					Message:   fmt.Sprintf("price change exceeded ±50%% for %s (%s)", row.Model, row.Meter),
				})
			}
		}
	}

	// Rule 3: valid priced entry count dropped by > 25% (exact: nextValid*100 < prevValid*75).
	if prevValid > 0 && nextValid*100 < prevValid*75 {
		addAlert(domain.ReferenceBreakerAlert{
			Kind:      BreakerKindCoverageDrop,
			Previous:  fmt.Sprintf("%d", prevValid),
			Candidate: fmt.Sprintf("%d", nextValid),
			Message:   fmt.Sprintf("priced entry count dropped from %d to %d (>25%%)", prevValid, nextValid),
		})
	}

	if !res.Tripped {
		return res
	}
	parts := make([]string, 0, 3)
	if spikeCount > 0 {
		parts = append(parts, fmt.Sprintf("%d price spike(s)", spikeCount))
	}
	if nonPosCount > 0 {
		parts = append(parts, fmt.Sprintf("%d non-positive price(s)", nonPosCount))
	}
	if coverageAlert {
		parts = append(parts, fmt.Sprintf("coverage dropped from %d to %d", prevValid, nextValid))
	}
	res.Reason = "breaker tripped: " + strings.Join(parts, ", ")
	if totalAlerts > MaxBreakerAlerts {
		res.Reason += fmt.Sprintf(" (showing first %d of %d alerts)", MaxBreakerAlerts, totalAlerts)
	}
	return res
}

func exceedsRelativeHalf(old, next domain.ReferencePrice) bool {
	o := new(big.Int).Mul(big.NewInt(old.PriceMicro), big.NewInt(next.Basis))
	n := new(big.Int).Mul(big.NewInt(next.PriceMicro), big.NewInt(old.Basis))
	diff := new(big.Int).Sub(n, o)
	diff.Abs(diff)
	lhs := new(big.Int).Mul(diff, big.NewInt(2))
	return lhs.Cmp(o) > 0
}

func isNegativeNumericRaw(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 48 {
		return false
	}
	r, ok := new(big.Rat).SetString(trimmed)
	return ok && r.Sign() < 0
}

func isBoundModel(model string, bound map[string]bool) bool {
	if len(bound) == 0 {
		return false
	}
	if bound[model] {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	if bound[lower] {
		return true
	}
	if idx := strings.LastIndexByte(lower, '/'); idx >= 0 && idx+1 < len(lower) {
		if bound[lower[idx+1:]] {
			return true
		}
	}
	return false
}

func formatRatePer1M(p domain.ReferencePrice) string {
	if p.Basis <= 0 {
		return p.Raw
	}
	r := big.NewRat(p.PriceMicro, p.Basis)
	r.Mul(r, big.NewRat(domain.TokensPer1M, 1))
	v, err := ceilRatInt64(r)
	if err != nil {
		return r.FloatString(6)
	}
	return domain.FormatMicroCredits(v)
}
