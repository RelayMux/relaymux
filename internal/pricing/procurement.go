package pricing

import (
	"fmt"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Contract keeps FX independent of the supplier's charging unit. For points,
// each price_micro denotes micro-points. A bundle specifies whole points.
type Contract struct {
	Book
	Currency     domain.Currency `json:"currency"`
	FixedRatePPM int64           `json:"fixed_rate_ppm,omitempty"`
	MonthlyMicro int64           `json:"monthly_fee_micro,omitempty"`
	BundlePoints int64           `json:"bundle_points,omitempty"`
	BundleMicro  int64           `json:"bundle_micro,omitempty"`
}

type Purchase struct {
	Contract
	Base      domain.Currency `json:"base"`
	Rate      int64           `json:"rate_ppm"`
	FXID      string          `json:"fx_id,omitempty"`
	reference *purchaseReference
}

func Procurement(raw string, base domain.Currency, q domain.FXQuote) (Purchase, error) {
	p := Purchase{Base: base}
	if err := decodeSpec(raw, &p.Contract); err != nil {
		return p, err
	}
	if p.Version != 1 || !base.Valid() || !p.Currency.Valid() {
		return p, invalid("v1 and explicit base and purchase currencies required")
	}
	if p.BundleMicro < 0 || p.BundlePoints < 0 || (p.BundlePoints == 0) != (p.BundleMicro == 0) {
		return p, invalid("invalid supplier point conversion")
	}
	if p.MonthlyMicro < 0 || p.MonthlyMicro > 0 && (len(p.Items) > 0 || p.BundlePoints > 0) {
		return p, invalid("invalid monthly contract")
	}
	if p.MonthlyMicro == 0 {
		if err := p.Book.Validate(); err != nil {
			return p, err
		}
	}
	if base == p.Currency {
		if p.FixedRatePPM != 0 {
			return p, invalid("same currency requires no FX conversion")
		}
	} else if p.FixedRatePPM != 0 {
		p.Rate = p.FixedRatePPM
	} else {
		if q.ID == "" {
			return p, invalid("no verified exchange rate")
		}
		p.FXID = q.ID
		p.Rate = q.RatePPM
	}
	_, err := exchange(p.Currency, p.Base, p.Rate)
	return p, err
}

func (p Purchase) ratio(base domain.Currency) (fxRatio, error) {
	r, err := exchange(p.Currency, base, p.Rate)
	if err != nil {
		return r, err
	}
	if p.BundlePoints != 0 {
		r.points = p.BundlePoints
		r.bundle = p.BundleMicro
	}
	if p.reference != nil {
		r.multiplierPPM = p.reference.MultiplierPPM
	}
	return r, nil
}

func (p Purchase) Cost(u Quantities, base domain.Currency) (Quote, error) {
	return p.CostWithOptions(u, nil, base)
}

func (p Purchase) CostWithOptions(u Quantities, opts Options, base domain.Currency) (Quote, error) {
	fx, err := p.ratio(base)
	if err != nil {
		return Quote{}, err
	}
	if p.MonthlyMicro > 0 {
		return Quote{Lines: []Line{}}, nil
	}
	selected, err := p.Book.Select(opts)
	if err != nil {
		return Quote{}, err
	}
	return selected.quote(u, fx)
}

// MonthlyFeeBase converts a monthly contract's fixed fee into the ledger base currency.
func (p Purchase) MonthlyFeeBase() (int64, error) {
	if p.MonthlyMicro <= 0 {
		return 0, nil
	}
	fx, err := exchange(p.Currency, p.Base, p.Rate)
	if err != nil {
		return 0, err
	}
	return fx.amount(1, p.MonthlyMicro, 1)
}

func covers(retail, cost, floor int64) bool {
	return new(big.Int).Mul(big.NewInt(retail), big.NewInt(10_000-floor)).Cmp(new(big.Int).Mul(big.NewInt(cost), big.NewInt(10_000))) >= 0
}

func (b Book) item(m Meter) (Item, bool) {
	for _, i := range b.Items {
		if i.Meter == m {
			return i, true
		}
	}
	return Item{}, false
}

// Guard checks every tier (and every permitted specification), including the more expensive
// of ordinary output and reasoning. An unbounded mismatched meter has no safe comparison.
func (p Purchase) Guard(retail Book, floor int64) error {
	if p.reference != nil {
		return p.GuardReference(retail, floor, p.reference.MultiplierPPM)
	}
	return p.GuardWithMultiplier(retail, floor, domain.MicroScale)
}

func (p Purchase) MultiplierPPM() int64 {
	if p.reference == nil {
		return domain.MicroScale
	}
	return p.reference.MultiplierPPM
}

func (p Purchase) GuardWithMultiplier(retail Book, floor, ppm int64) error {
	if ppm <= 0 {
		return invalid("invalid purchase multiplier")
	}
	if err := retail.Validate(); err != nil {
		return err
	}
	if p.MonthlyMicro > 0 {
		return nil
	}
	if retail.hasSpecs() || p.Book.hasSpecs() {
		specs, err := collectGuardSpecs(retail, p.Book)
		if err != nil {
			return err
		}
		for _, spec := range specs {
			rSel, err := retail.Select(spec)
			if err != nil {
				return err
			}
			cSel, err := p.Book.Select(spec)
			if err != nil {
				return err
			}
			sub := p
			sub.Book = cSel
			if err := sub.guardFlat(rSel, floor, ppm); err != nil {
				return err
			}
		}
		return nil
	}
	return p.guardFlat(retail, floor, ppm)
}

func isCrossMeterRetailUnit(m Meter) bool {
	switch m {
	case Calls, Images, OutputMS, InputMS, AudioMS, Characters:
		return true
	}
	return false
}

// CrossMeterBound resolves the worst-case single-unit quantities and normalized unit retail book
// when a single flat unit-priced retail book (e.g. per-call, per-second video, per-image) is
// backed by supplier items on different meters (e.g. output_tokens with max_per_unit).
// Returns ok=false when the route should be evaluated via the standard same-meter path.
func (p Purchase) CrossMeterBound(retail Book) (Quantities, Book, bool, error) {
	if len(retail.Items) != 1 || len(retail.Items[0].Tiers) != 1 {
		return nil, Book{}, false, nil
	}
	sale := retail.Items[0]
	hasMismatch := false
	for _, i := range p.Items {
		if i.Meter != sale.Meter {
			hasMismatch = true
			break
		}
	}
	if sale.Meter != Calls && !hasMismatch {
		return nil, Book{}, false, nil
	}
	if !isCrossMeterRetailUnit(sale.Meter) {
		return nil, Book{}, false, nil
	}
	if sale.Meter != Calls && sale.Max > 0 {
		return nil, Book{}, true, invalid("cross-meter pricing forbids a retail usage cap")
	}
	bound := Quantities{sale.Meter: sale.Basis}
	for _, i := range p.Items {
		if i.Meter == Written || i.Meter == Write5m || i.Meter == Write1h {
			return nil, Book{}, true, invalid("cache write caps require matching retail meters")
		}
		if i.Meter == sale.Meter {
			if len(i.Tiers) > 1 {
				return nil, Book{}, true, invalid("per-unit cost needs a single bounded rate")
			}
			if sale.Meter != Calls && (i.Min > 0 || i.Step > 0) {
				return nil, Book{}, true, invalid("cross-meter supplier rate cannot set min or step")
			}
			continue
		}
		if len(i.Tiers) != 1 {
			return nil, Book{}, true, invalid("cross-meter price requires a single supplier tier")
		}
		if sale.Meter != Calls && (i.Min > 0 || i.Step > 0) {
			return nil, Book{}, true, invalid("cross-meter supplier rate cannot set min or step")
		}
		capQty := i.MaxPerUnit
		if capQty == 0 && sale.Meter == Calls {
			capQty = i.Max
		}
		if capQty == 0 {
			return nil, Book{}, true, invalid("cross-meter price requires bounded supplier usage")
		}
		bound[i.Meter] = capQty
	}
	if _, ok := p.Book.item(Output); ok {
		if _, split := p.Book.item(Reasoning); !split {
			bound[Reasoning] = 0
		}
	}
	unitRetail := Book{Version: 1, Items: []Item{flat(sale.Meter, sale.Basis, *sale.Tiers[0].Price)}}
	return bound, unitRetail, true, nil
}

func (p Purchase) guardFlat(retail Book, floor, ppm int64) error {
	fx, err := p.ratio(p.Base)
	if err != nil {
		return err
	}
	fx.multiplierPPM = ppm
	if bound, unitRetail, cross, err := p.CrossMeterBound(retail); cross {
		if err != nil {
			return err
		}
		q := QuoteSnapshot{Version: 2, Retail: unitRetail, RetailPPM: domain.MicroScale, Purchase: p, CostPPM: ppm}
		_, err = q.Replay(bound, nil, floor)
		return err
	}
	for _, cost := range p.Items {
		targets := []Meter{cost.Meter}
		if cost.Meter == Written {
			if _, split := retail.item(Write5m); split {
				targets = []Meter{Write5m, Write1h}
			}
		}
		if cost.Meter == Output {
			if _, separate := p.Book.item(Reasoning); !separate {
				if _, ok := retail.item(Reasoning); ok {
					targets = append(targets, Reasoning)
				}
			}
		}
		for _, meter := range targets {
			sale, found := retail.item(meter)
			if !found && (meter == Write5m || meter == Write1h) {
				sale, found = retail.item(Written)
			}
			if !found && meter == Reasoning {
				sale, found = retail.item(Output)
			}
			if !found {
				for _, t := range cost.Tiers {
					if *t.Price > 0 {
						return fmt.Errorf("%w: unpriced %s", domain.ErrMarginInversion, meter)
					}
				}
				continue
			}
			if sale.Step != cost.Step || sale.Min != cost.Min || sale.Max != cost.Max || sale.Incremental != cost.Incremental {
				return invalid("incomparable billing steps or tier modes")
			}
			if err = guardTiers(sale, cost, fx, floor); err != nil {
				return err
			}
		}
	}
	return nil
}

func guardTiers(sale, cost Item, fx fxRatio, floor int64) error {
	for a, b := 0, 0; ; {
		left, right := sale.Tiers[a], cost.Tiers[b]
		// Compare exact rates by cross multiplication, even when quote bases differ.
		retail := new(big.Int).Mul(big.NewInt(*left.Price), big.NewInt(cost.Basis))
		price := new(big.Int).Mul(big.NewInt(*right.Price), big.NewInt(sale.Basis))
		fx.scale(price, retail)
		retail.Mul(retail, big.NewInt(10000-floor))
		price.Mul(price, big.NewInt(10000))
		if retail.Cmp(price) < 0 {
			return fmt.Errorf("%w: %s", domain.ErrMarginInversion, sale.Meter)
		}
		if left.Through == 0 && right.Through == 0 {
			return nil
		}
		if left.Through != 0 && (right.Through == 0 || left.Through <= right.Through) {
			a++
		}
		if right.Through != 0 && (left.Through == 0 || right.Through <= left.Through) {
			b++
		}
	}
}

type Simulation struct {
	Retail      Quote `json:"retail"`
	Cost        Quote `json:"cost"`
	ProfitMicro int64 `json:"profit_micro"`
	Allowed     bool  `json:"allowed"`
}

func (p Purchase) Compare(b Book, u Quantities, floor int64) (Simulation, error) {
	return p.CompareWithOptions(b, u, nil, floor)
}

func (p Purchase) CompareWithOptions(b Book, u Quantities, opts Options, floor int64) (Simulation, error) {
	var result Simulation
	sale, err := b.RetailQuoteWithOptions(u, opts)
	if err != nil {
		return result, err
	}
	cost, err := p.CostWithOptions(u, opts, p.Base)
	if err != nil {
		return result, err
	}
	result = Simulation{Retail: sale, Cost: cost, ProfitMicro: sale.Total - cost.Total, Allowed: covers(sale.Total, cost.Total, floor)}
	if !result.Allowed {
		return result, domain.ErrMarginInversion
	}
	return result, nil
}
