package pricing

import (
	"errors"
	"math/big"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// QuoteSnapshot version 2 embeds the books, exact scales and FX selection.
// The existing v1 price-book and purchase decoders have independent contracts.
type QuoteSnapshot struct {
	Version         int            `json:"v"`
	RetailReference string         `json:"retail_reference,omitempty"`
	CostReference   string         `json:"cost_reference,omitempty"`
	ContractVersion int64          `json:"contract_revision,omitempty"`
	Retail          Book           `json:"retail"`
	RetailPPM       int64          `json:"retail_ppm,string"`
	Purchase        Purchase       `json:"purchase"`
	CostPPM         int64          `json:"cost_ppm,string"`
	FX              domain.FXQuote `json:"fx"`
}

type ReferenceContract struct {
	Mode            string          `json:"mode"`
	Currency        domain.Currency `json:"currency"`
	Multiplier      string          `json:"multiplier,omitempty"`
	BundleMicro     int64           `json:"bundle_micro,string,omitempty"`
	BundlePoints    int64           `json:"bundle_points,string,omitempty"`
	FixedRatePPM    int64           `json:"fixed_rate_ppm,string,omitempty"`
	FixedUntil      int64           `json:"fixed_until,omitempty"`
	Custom          string          `json:"custom,omitempty"`
	FollowsOfficial bool            `json:"follows_official,omitempty"`
}

func DecodeReferenceContract(raw string) (ReferenceContract, error) {
	var c ReferenceContract
	err := decodeSpec(raw, &c)
	return c, err
}

// ValidateDraft checks contractual fields before saving an immutable operator
// draft. A usable live rate is checked separately for each simulated quotation.
func (c ReferenceContract) ValidateDraft(at time.Time) error {
	if c.FollowsOfficial && c.Mode != "usd" && c.Mode != "bundle" {
		return invalid("only reference procurement contracts may follow official rates")
	}
	fx := domain.FXQuote{ID: "validation", QuotedAt: at, RatePPM: domain.FXMinPPM}
	book := Book{Version: 1, Items: []Item{flat(Calls, 1, 1)}}
	_, _, err := c.Purchase(book, "", domain.USD, fx, at)
	return err
}

func (c ReferenceContract) Purchase(book Book, override string, base domain.Currency, fx domain.FXQuote, at time.Time) (Purchase, int64, error) {
	p := Purchase{Base: base}
	if c.Mode == "custom" || c.Mode == "monthly" {
		if override != "" || c.Multiplier != "" || c.BundleMicro != 0 || c.BundlePoints != 0 || c.FixedRatePPM != 0 {
			return p, 0, invalid("custom or monthly cost excludes reference multipliers")
		}
		var err error
		p, err = Procurement(c.Custom, base, fx)
		if err != nil {
			return p, 0, err
		}
		if c.Currency != p.Currency {
			return p, 0, invalid("custom contract currency and price schedule disagree")
		}
		if (p.MonthlyMicro > 0) != (c.Mode == "monthly") {
			return p, 0, invalid("custom contract does not match the settlement mode")
		}
		if err := requireQuoteFX(p, fx, c.FixedUntil, at); err != nil {
			return p, 0, err
		}
		return p, domain.MicroScale, nil
	}

	p.Contract = Contract{Book: book, Currency: c.Currency, FixedRatePPM: c.FixedRatePPM,
		BundlePoints: c.BundlePoints, BundleMicro: c.BundleMicro}
	if err := p.Book.Validate(); err != nil {
		return p, 0, err
	}
	switch c.Mode {
	case "usd":
		if c.Currency != domain.USD || c.BundleMicro != 0 || c.BundlePoints != 0 || c.Custom != "" {
			return p, 0, invalid("USD direct contract requires USD and excludes a bundle or custom prices")
		}
		if c.Multiplier == "" {
			c.Multiplier = "1"
		}
	case "bundle":
		if !c.Currency.Valid() || c.BundleMicro <= 0 || c.BundlePoints <= 0 || c.Custom != "" {
			return p, 0, invalid("bundle requires paid currency, amount and credited points")
		}
	default:
		return p, 0, invalid("unknown procurement mode")
	}
	ppm, err := MultiplierPPM(c.Multiplier)
	if err != nil {
		return p, 0, err
	}
	if override != "" {
		if ppm, err = MultiplierPPM(override); err != nil {
			return p, 0, err
		}
	}
	if c.Currency != base {
		p.Rate = c.FixedRatePPM
		if p.Rate == 0 {
			p.Rate, p.FXID = fx.RatePPM, fx.ID
		}
	} else if c.FixedRatePPM != 0 {
		return p, 0, invalid("same-currency contract does not use an exchange rate")
	}
	if err := requireQuoteFX(p, fx, c.FixedUntil, at); err != nil {
		return p, 0, err
	}
	_, err = p.ratio(base)
	return p, ppm, err
}

func requireQuoteFX(p Purchase, fx domain.FXQuote, fixedUntil int64, at time.Time) error {
	if p.Currency == p.Base {
		return nil
	}
	if p.FixedRatePPM != 0 {
		if fixedUntil <= at.Unix() {
			return invalid("fixed contract exchange rate expired")
		}
	} else if fx.ID == "" || fx.Stale(at) || fx.QuotedAt.After(at) {
		return invalid("current verified exchange rate required")
	}
	return nil
}

type ReferenceSimulation struct {
	Simulation
	Original       Quote   `json:"original_cost"`
	TheoreticalBPS *string `json:"theoretical_margin_bps"`
	SettledBPS     *string `json:"settled_margin_bps"`
	DeltaBPS       *string `json:"margin_delta_bps"`
	RetailRounding string  `json:"retail_rounding_micro"`
	CostRounding   string  `json:"cost_rounding_micro"`
	NominalPoints  string  `json:"nominal_points,omitempty"`
}

func (q QuoteSnapshot) Replay(u Quantities, opts Options, floor int64) (ReferenceSimulation, error) {
	var result ReferenceSimulation
	if q.Version != 2 || q.RetailPPM <= 0 || q.CostPPM <= 0 || floor < 0 || floor > 10_000 {
		return result, invalid("invalid reference quote snapshot")
	}
	saleFX := fxRatio{num: 1, den: 1, multiplierPPM: q.RetailPPM}
	book, err := q.Retail.Select(opts)
	if err != nil {
		return result, err
	}
	sale, err := book.quote(u, saleFX)
	if err != nil {
		return result, err
	}
	costFX, err := q.Purchase.ratio(q.Purchase.Base)
	if err != nil {
		return result, err
	}
	costFX.multiplierPPM = q.CostPPM
	cost, orig := Quote{Lines: []Line{}}, Quote{Lines: []Line{}}
	if q.Purchase.MonthlyMicro == 0 {
		purchase, err := q.Purchase.Book.Select(opts)
		if err != nil {
			return result, err
		}
		cost, err = purchase.quote(u, costFX)
		if err != nil {
			return result, err
		}
		originalFX, err := q.Purchase.ratio(q.Purchase.Currency)
		if err != nil {
			return result, err
		}
		originalFX.multiplierPPM = q.CostPPM
		orig, err = purchase.quote(u, originalFX)
		if err != nil {
			return result, err
		}
	}
	result.Simulation = Simulation{Retail: sale, Cost: cost, ProfitMicro: sale.Total - cost.Total, Allowed: covers(sale.Total, cost.Total, floor)}
	result.Original = orig
	if q.Purchase.BundlePoints > 0 {
		nominal := exactQuoteTotal(cost, fxRatio{num: 1, den: 1, multiplierPPM: q.CostPPM})
		result.NominalPoints = nominal.Quo(nominal, big.NewRat(domain.MicroScale, 1)).FloatString(12)
	}
	exactSale, exactCost := exactQuoteTotal(sale, saleFX), exactQuoteTotal(cost, costFX)
	roundedSale, roundedCost := big.NewRat(sale.Total, 1), big.NewRat(cost.Total, 1)
	exactMargin, settledMargin := quoteMargin(exactSale, exactCost), quoteMargin(roundedSale, roundedCost)
	result.TheoreticalBPS, result.SettledBPS = formatRatio(exactMargin), formatRatio(settledMargin)
	if exactMargin != nil && settledMargin != nil {
		result.DeltaBPS = formatRatio(new(big.Rat).Sub(settledMargin, exactMargin))
	}
	result.RetailRounding = new(big.Rat).Sub(roundedSale, exactSale).FloatString(6)
	result.CostRounding = new(big.Rat).Sub(roundedCost, exactCost).FloatString(6)
	if !result.Allowed {
		return result, domain.ErrMarginInversion
	}
	return result, nil
}

func exactQuoteTotal(q Quote, fx fxRatio) *big.Rat {
	total := new(big.Rat)
	for _, line := range q.Lines {
		num := new(big.Int).Mul(big.NewInt(line.Quantity), big.NewInt(line.Price))
		den := big.NewInt(line.Basis)
		fx.scale(num, den)
		total.Add(total, new(big.Rat).SetFrac(num, den))
	}
	return total
}

func quoteMargin(sale, cost *big.Rat) *big.Rat {
	if sale.Sign() == 0 {
		return nil
	}
	diff := new(big.Rat).Sub(sale, cost)
	return diff.Mul(diff.Quo(diff, sale), big.NewRat(10_000, 1))
}

func formatRatio(value *big.Rat) *string {
	if value == nil {
		return nil
	}
	formatted := value.FloatString(6)
	return &formatted
}

func DecodeQuoteSnapshot(raw string) (QuoteSnapshot, error) {
	var q QuoteSnapshot
	err := decodeSpec(raw, &q)
	if err == nil && q.Version != 2 {
		err = errors.New("unknown reference quote snapshot version")
	}
	return q, err
}
