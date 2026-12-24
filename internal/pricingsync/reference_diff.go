package pricingsync

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ReferenceChange struct {
	Key    domain.ReferenceKey    `json:"key"`
	Status string                 `json:"status"`
	Before *domain.ReferencePrice `json:"before,omitempty"`
	After  *domain.ReferencePrice `json:"after,omitempty"`
}

type ReferenceSummary struct {
	Added           int  `json:"added"`
	Removed         int  `json:"removed"`
	Raised          int  `json:"raised"`
	Lowered         int  `json:"lowered"`
	Changed         int  `json:"changed"`
	CoverageChanged bool `json:"coverage_changed"`
}

func compareReferenceKey(a, b domain.ReferenceKey) int {
	return cmp.Or(cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Region, b.Region),
		cmp.Compare(a.ServiceTier, b.ServiceTier), cmp.Compare(a.Modality, b.Modality), cmp.Compare(a.ContextLimit, b.ContextLimit),
		cmp.Compare(a.Context, b.Context), cmp.Compare(a.Meter, b.Meter), cmp.Compare(a.Retention, b.Retention),
		cmp.Compare(a.Unit, b.Unit), cmp.Compare(a.Currency, b.Currency))
}

func sortReferencePrices(rows []domain.ReferencePrice) error {
	slices.SortFunc(rows, func(a, b domain.ReferencePrice) int { return compareReferenceKey(a.ReferenceKey, b.ReferenceKey) })
	for i := 1; i < len(rows); i++ {
		if rows[i-1].ReferenceKey == rows[i].ReferenceKey {
			return fmt.Errorf("%w: duplicate price reference dimensions", domain.ErrUpstreamUnavailable)
		}
	}
	return nil
}

func CompareReferences(old, next []domain.ReferencePrice) ([]ReferenceChange, ReferenceSummary) {
	changes := make([]ReferenceChange, 0, max(len(old), len(next)))
	before := make(map[domain.ReferenceKey]*domain.ReferencePrice, len(old))
	for i := range old {
		before[old[i].ReferenceKey] = &old[i]
	}
	summary := ReferenceSummary{CoverageChanged: len(old) > 0 && (len(next)*4 < len(old)*3 || len(next)*4 > len(old)*5)}
	for i := range next {
		p := &next[i]
		prior := before[p.ReferenceKey]
		delete(before, p.ReferenceKey)
		status := referenceChangeStatus(prior, p)
		switch status {
		case "added":
			summary.Added++
		case "removed":
			summary.Removed++
		case "raised":
			summary.Raised++
		case "lowered":
			summary.Lowered++
		case "changed":
			summary.Changed++
		}
		changes = append(changes, ReferenceChange{p.ReferenceKey, status, prior, p})
	}
	for key, p := range before {
		summary.Removed++
		changes = append(changes, ReferenceChange{Key: key, Status: "removed", Before: p})
	}
	slices.SortFunc(changes, func(a, b ReferenceChange) int { return compareReferenceKey(a.Key, b.Key) })
	return changes, summary
}

func referenceChangeStatus(old, next *domain.ReferencePrice) string {
	switch {
	case old == nil:
		return "added"
	case old.State == "priced" && next.State != "priced":
		return "removed"
	case old.State != "priced" && next.State == "priced":
		return "added"
	case old.State != next.State:
		return "changed"
	}
	if old.State == "priced" {
		a := new(big.Int).Mul(big.NewInt(old.PriceMicro), big.NewInt(next.Basis))
		b := new(big.Int).Mul(big.NewInt(next.PriceMicro), big.NewInt(old.Basis))
		switch a.Cmp(b) {
		case -1:
			return "raised"
		case 1:
			return "lowered"
		}
	}
	if old.SourceLabel != next.SourceLabel {
		return "changed"
	}
	return "unchanged"
}
