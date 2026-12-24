package pricing

import (
	"math/big"
	"regexp"
	"slices"

	"github.com/RelayMux/relaymux/internal/domain"
)

var multiplierSyntax = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,12})(?:\.[0-9]{1,6})?$`)

// MultiplierPPM parses the exact multiplier entered by the operator.
func MultiplierPPM(raw string) (int64, error) {
	if !multiplierSyntax.MatchString(raw) {
		return 0, invalid("multiplier requires a positive decimal with up to six fractional digits")
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return 0, invalid("invalid multiplier")
	}
	r.Mul(r, big.NewRat(domain.MicroScale, 1))
	if !r.IsInt() || r.Sign() <= 0 || !r.Num().IsInt64() {
		return 0, invalid("multiplier must be positive and fit in int64")
	}
	return r.Num().Int64(), nil
}

// ReferenceBook compiles exact published rows into the existing evaluator.
// A named cache retention must have its own supported usage counter.
func ReferenceBook(prices []domain.ReferencePrice, key domain.ReferenceSelector) (Book, error) {
	book := Book{Version: 1}
	rows, err := domain.SelectReference(prices, key)
	if err != nil {
		return book, err
	}
	if key.Currency != domain.USD {
		return book, invalid("approved USD reference required")
	}
	byMeter := map[Meter][]domain.ReferencePrice{}
	meters := []Meter{}
	for _, row := range rows {
		if row.State == "not_applicable" {
			continue
		}
		meter, ok := pricedReferenceMeter(row)
		if !ok {
			return book, invalid("reference meter, unit or cache retention cannot be measured")
		}
		if _, seen := byMeter[meter]; !seen {
			meters = append(meters, meter)
		}
		byMeter[meter] = append(byMeter[meter], row)
	}
	slices.Sort(meters)
	for _, meter := range meters {
		item, err := referenceItem(meter, byMeter[meter])
		if err != nil {
			return book, err
		}
		book.Items = append(book.Items, item)
	}
	return book, book.Validate()
}

func pricedReferenceMeter(row domain.ReferencePrice) (Meter, bool) {
	if row.Retention != 0 {
		return "", false
	}
	m := Meter(row.Meter)
	switch m {
	case Input, Output, Cached, Written, Reasoning:
		return m, row.Unit == "token"
	case Calls, Images, Characters, Searches, Documents:
		return m, row.Unit == string(m)
	case AudioMS, InputMS, OutputMS:
		return m, row.Unit == "ms"
	}
	return "", false
}

func referenceItem(m Meter, rows []domain.ReferencePrice) (Item, error) {
	if len(rows) == 1 && rows[0].Context == "" && rows[0].ContextLimit == 0 {
		return flat(m, rows[0].Basis, rows[0].PriceMicro), nil
	}
	if len(rows) != 2 {
		return Item{}, invalid("expected both reference context brackets")
	}
	if rows[0].Context == "long" {
		rows[0], rows[1] = rows[1], rows[0]
	}
	short, long := rows[0], rows[1]
	if short.Context != "short" || long.Context != "long" || short.ContextLimit <= 0 || short.ContextLimit != long.ContextLimit {
		return Item{}, invalid("reference context brackets disagree")
	}
	// A Book item has one basis. Find a shared exact denominator for
	// both rates without rounding either tier's price.
	a, b := big.NewRat(short.PriceMicro, short.Basis), big.NewRat(long.PriceMicro, long.Basis)
	gcd := new(big.Int).GCD(nil, nil, a.Denom(), b.Denom())
	basis := new(big.Int).Mul(new(big.Int).Quo(a.Denom(), gcd), b.Denom())
	x := new(big.Int).Mul(a.Num(), new(big.Int).Quo(basis, a.Denom()))
	y := new(big.Int).Mul(b.Num(), new(big.Int).Quo(basis, b.Denom()))
	if !basis.IsInt64() || !x.IsInt64() || !y.IsInt64() {
		return Item{}, invalid("context prices have no shared int64 basis")
	}
	shortPrice, longPrice := x.Int64(), y.Int64()
	return Item{Meter: m, Basis: basis.Int64(), Tiers: []Tier{
		{Through: short.ContextLimit, Price: &shortPrice}, {Price: &longPrice},
	}}, nil
}
