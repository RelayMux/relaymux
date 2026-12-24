package domain

import "fmt"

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
