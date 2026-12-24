package pricing

import (
	"fmt"
	"math"
	"slices"

	"github.com/RelayMux/relaymux/internal/domain"
)

// GuardReference checks actual line rounding at the first unit and on both
// sides of every bracket. The theoretical guard also covers unbounded tails.
func (p Purchase) GuardReference(retail Book, floor, ppm int64) error {
	if err := p.GuardWithMultiplier(retail, floor, ppm); err != nil || p.MonthlyMicro > 0 {
		return err
	}
	specs, err := collectGuardSpecs(retail, p.Book)
	if err != nil {
		return err
	}
	if len(specs) == 0 {
		specs = []Options{nil}
	}
	for _, spec := range specs {
		sale, err := retail.Select(spec)
		if err != nil {
			return err
		}
		cost, err := p.Book.Select(spec)
		if err != nil {
			return err
		}
		if _, _, cross, err := p.withBook(cost).CrossMeterBound(sale); cross || err != nil {
			if err != nil {
				return err
			}
			continue
		}
		fx, err := p.ratio(p.Base)
		if err != nil {
			return err
		}
		fx.multiplierPPM = ppm
		for _, usage := range referenceBoundaries(sale, cost) {
			charge, err := sale.RetailQuote(usage)
			if err != nil {
				return err
			}
			purchase, err := cost.quote(usage, fx)
			if err != nil {
				return err
			}
			if !covers(charge.Total, purchase.Total, floor) {
				return fmt.Errorf("%w: rounded quote at %v", domain.ErrMarginInversion, usage)
			}
		}
	}
	return nil
}

func (p Purchase) withBook(book Book) Purchase {
	p.Book = book
	return p
}

func referenceBoundaries(sale, cost Book) []Quantities {
	items := slices.Concat(sale.Items, cost.Items)
	zero := Quantities{}
	for _, item := range items {
		zero[item.Meter] = 0
	}
	out := []Quantities{zero}
	seen := map[Meter]map[int64]bool{}
	add := func(meter Meter, n int64) {
		if seen[meter] == nil {
			seen[meter] = map[int64]bool{}
		}
		if seen[meter][n] {
			return
		}
		seen[meter][n] = true
		usage := make(Quantities, len(zero))
		for m := range zero {
			usage[m] = 0
		}
		usage[meter] = n
		if meter == Write5m || meter == Write1h {
			usage[Written] = n
		}
		if meter == Written && (sale.hasMeter(Write5m) || cost.hasMeter(Write5m)) {
			usage[Write5m] = n
		}
		out = append(out, usage)
	}
	for _, item := range items {
		add(item.Meter, 1)
		for _, tier := range item.Tiers {
			if tier.Through == 0 {
				continue
			}
			m := item.Meter
			if !item.Incremental {
				m = Input
			}
			add(m, tier.Through)
			if tier.Through < math.MaxInt64 {
				add(m, tier.Through+1)
			}
		}
	}
	return out
}

func (b Book) hasMeter(m Meter) bool {
	_, ok := b.item(m)
	return ok
}
