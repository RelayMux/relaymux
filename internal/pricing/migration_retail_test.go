package pricing

import (
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPreserveCNYRetailExactRate(t *testing.T) {
	m := domain.Model{BillingMode: domain.BillingPerToken, InputMicroPer1M: 4_800_000, OutputMicroPer1M: 24_000_000, MinHoldMicro: 1000}
	preserved, err := PreserveCNYRetail(m, 7_200_000)
	if err != nil || preserved.MinHoldUSD != 139 || preserved.RatePPM != 7_200_000 {
		t.Fatalf("migrated quote: %+v %v", preserved, err)
	}
	u := TokenUsage(10_000, 2_000, 0, 0, 0)
	old, err := preserved.Original.RetailQuote(u)
	if err != nil || old.Total != 96_000 {
		t.Fatalf("CNY original: %+v %v", old, err)
	}
	current, err := preserved.USD.RetailQuote(u)
	if err != nil || current.Total != 13_334 || len(current.Lines) != 2 ||
		current.Lines[0].Amount != 6_667 || current.Lines[1].Amount != 6_667 {
		t.Fatalf("USD quote rounded by line: %+v %v", current, err)
	}
	for _, meter := range []Meter{Input, Output} {
		i, _ := preserved.Original.item(meter)
		current, _ := preserved.USD.item(meter)
		n := *i.Tiers[0].Price * current.Basis * domain.FXScale
		d := *current.Tiers[0].Price * i.Basis * 7_200_000
		if n != d {
			t.Fatalf("meter %s: migrated rate was rounded before billing", meter)
		}
	}
}
