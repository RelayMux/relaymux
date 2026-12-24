package pricing

import (
	"encoding/json"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
)

type MigratedRetail struct {
	Version    int   `json:"v"`
	RatePPM    int64 `json:"rate_ppm,string"`
	Original   Book  `json:"cny_retail"`
	USD        Book  `json:"usd_retail"`
	MinHoldUSD int64 `json:"min_hold_usd_micro,string"`
}

// PreserveCNYRetail changes the rate representation without rounding a unit
// price. The existing Book applies rounding once per billed line.
func PreserveCNYRetail(source domain.Model, migrationRate int64) (MigratedRetail, error) {
	out := MigratedRetail{Version: 2, RatePPM: migrationRate}
	original, err := Retail(source)
	if err != nil {
		return out, err
	}
	ratio, err := exchange(domain.CNY, domain.USD, migrationRate)
	if err != nil {
		return out, err
	}
	out.Original, out.USD = original, original
	out.USD.Items = make([]Item, 0, len(original.Items))
	for _, item := range original.Items {
		next, err := preserveRetailItem(item, ratio)
		if err != nil {
			return out, err
		}
		out.USD.Items = append(out.USD.Items, next)
	}
	out.MinHoldUSD, err = ratio.amount(1, source.MinHoldMicro, 1)
	return out, err
}

func ConvertLedgerRetail(source domain.Model, rate int64) (string, int64, error) {
	preserved, err := PreserveCNYRetail(source, rate)
	if err != nil {
		return "", 0, err
	}
	if err := preserved.USD.Validate(); err != nil {
		return "", 0, err
	}
	raw, err := json.Marshal(preserved.USD)
	return string(raw), preserved.MinHoldUSD, err
}

func preserveRetailItem(item Item, ratio fxRatio) (Item, error) {
	rates := make([]*big.Rat, len(item.Tiers))
	basis := big.NewInt(1)
	for i, tier := range item.Tiers {
		n, d := big.NewInt(*tier.Price), big.NewInt(item.Basis)
		ratio.scale(n, d)
		rate := new(big.Rat).SetFrac(n, d)
		rates[i] = rate
		common := new(big.Int).GCD(nil, nil, basis, rate.Denom())
		basis.Quo(basis, common)
		basis.Mul(basis, rate.Denom())
		if !basis.IsInt64() {
			return item, invalid("migration rate and quote basis exceed int64")
		}
	}
	tiers := make([]Tier, len(item.Tiers))
	for i, tier := range item.Tiers {
		scale := new(big.Int).Quo(basis, rates[i].Denom())
		price := scale.Mul(scale, rates[i].Num())
		if !price.IsInt64() {
			return item, invalid("migration price exceeds int64")
		}
		amount := price.Int64()
		tiers[i] = Tier{Through: tier.Through, Price: &amount}
	}
	item.Basis, item.Tiers = basis.Int64(), tiers
	return item, nil
}
