package pricing

import (
	"errors"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// ValidateReferencePublication approves tracking only after the existing route
// charges the same procurement amounts in its current currency and the margin
// check covers every published tier. It never replaces the live price book.
func ValidateReferencePublication(in store.ReferencePublicationPrices) error {
	contract, err := DecodeReferenceContract(string(in.Contract.Contract))
	if err != nil {
		return err
	}
	if !contract.FollowsOfficial {
		return invalid("supplier contract does not follow verified official prices")
	}
	book, err := ReferenceBook(in.Rows, in.Selector)
	if err != nil {
		return err
	}
	approved, ppm, err := contract.Purchase(book, "", in.Commerce.BaseCurrency, in.FX, in.At)
	if err != nil {
		return err
	}
	retail, err := Retail(in.Model)
	if err != nil {
		return err
	}
	if err := approved.GuardWithMultiplier(retail, in.Commerce.MarginFloorBPS, ppm); err != nil {
		if !errors.Is(err, domain.ErrMarginInversion) || !in.Route.AllowLossyFailover {
			return err
		}
	}
	live, err := Procurement(in.Route.CostSpecJSON, in.Commerce.BaseCurrency, in.FX)
	if err != nil {
		return err
	}
	if !equivalentReferenceCost(approved, live, ppm) {
		return invalid("published route cost must match the verified contract before enabling dispatch")
	}
	return nil
}

func equivalentReferenceCost(approved, live Purchase, ppm int64) bool {
	if approved.Currency != live.Currency || approved.Rate != live.Rate || live.MonthlyMicro != 0 || live.hasSpecs() || len(approved.Items) != len(live.Items) {
		return false
	}
	aScale, err := approved.ratio(approved.Currency)
	if err != nil {
		return false
	}
	bScale, err := live.ratio(live.Currency)
	if err != nil {
		return false
	}
	aScale.multiplierPPM = ppm
	for _, a := range approved.Items {
		b, ok := live.Book.item(a.Meter)
		if !ok || b.Incremental != a.Incremental || b.Step != a.Step || b.Min != a.Min || b.Max != a.Max || b.MaxPerUnit != a.MaxPerUnit || len(a.Tiers) != len(b.Tiers) {
			return false
		}
		for i, tier := range a.Tiers {
			other := b.Tiers[i]
			if tier.Through != other.Through || exactTierRate(tier, a.Basis, aScale).Cmp(exactTierRate(other, b.Basis, bScale)) != 0 {
				return false
			}
		}
	}
	return true
}

func exactTierRate(tier Tier, basis int64, scale fxRatio) *big.Rat {
	num, den := big.NewInt(*tier.Price), big.NewInt(basis)
	scale.scale(num, den)
	return new(big.Rat).SetFrac(num, den)
}
