package domain

import (
	"fmt"
	"math/big"
)

// SelectReference returns a complete schedule for one explicitly selected
// billing identity. Missing columns cannot be replaced with a free price.
func SelectReference(prices []ReferencePrice, selector ReferenceSelector) ([]ReferencePrice, error) {
	if selector.Vendor == "" || selector.Model == "" || selector.Region == "" || selector.ServiceTier == "" ||
		selector.Modality == "" || !selector.Currency.Valid() {
		return nil, fmt.Errorf("%w: complete billing identity required", ErrInvalidConfig)
	}
	selected := []ReferencePrice{}
	seen := map[ReferenceKey]bool{}
	priced := false
	for _, row := range prices {
		if row.Selector() != selector {
			continue
		}
		if seen[row.ReferenceKey] || row.Meter == "" || row.Unit == "" ||
			(row.State != "not_applicable" && (row.State != "priced" || row.Basis <= 0 || row.PriceMicro < 0)) {
			return nil, fmt.Errorf("%w: ambiguous or unavailable reference rate", ErrInvalidConfig)
		}
		seen[row.ReferenceKey] = true
		priced = priced || row.State == "priced"
		selected = append(selected, row)
	}
	if !priced {
		return nil, fmt.Errorf("%w: exact billing identity has no reference prices", ErrInvalidConfig)
	}
	return selected, nil
}

// ReferenceIncrease compares an exact billing schedule with a later observation.
// A partial observation can prove a raise in a remaining meter, but cannot
// clear a previously verified raise by omitting the affected meter.
func ReferenceIncrease(before, after []ReferencePrice) (raised, complete bool) {
	prices := make(map[ReferenceKey]ReferencePrice, len(after))
	for _, row := range after {
		if row.State == "priced" {
			prices[row.ReferenceKey] = row
		}
	}
	complete = true
	for _, old := range before {
		if old.State != "priced" {
			continue
		}
		current, ok := prices[old.ReferenceKey]
		if !ok {
			complete = false
			continue
		}
		raised = raised || CompareReferenceRate(old, current) < 0
	}
	return raised, complete
}

func CompareReferenceRate(a, b ReferencePrice) int {
	x := new(big.Int).Mul(big.NewInt(a.PriceMicro), big.NewInt(b.Basis))
	y := new(big.Int).Mul(big.NewInt(b.PriceMicro), big.NewInt(a.Basis))
	return x.Cmp(y)
}
