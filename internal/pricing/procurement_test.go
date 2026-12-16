package pricing

import (
	"errors"
	"fmt"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestMixedMeterGuard(t *testing.T) {
	retail := Book{Version: 1, Items: []Item{flat(Calls, 1, 5_000_000)}}
	for _, tc := range []struct {
		ms, profit int64
		allowed    bool
	}{
		{5000, 1400000, true}, {8000, -760000, false},
	} {
		raw := fmt.Sprintf(`{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"items":[{"meter":"output_video_ms","basis":1000,"max":%d,"tiers":[{"price_micro":100000}]}]}`, tc.ms)
		p, err := Procurement(raw, domain.CNY, domain.FXQuote{})
		if err != nil {
			t.Fatal(err)
		}
		q, err := p.Compare(retail, Quantities{Calls: 1, OutputMS: tc.ms}, 0)
		if q.Allowed != tc.allowed || q.ProfitMicro != tc.profit || (err != nil) != !tc.allowed {
			t.Fatal(q, err)
		}
		if err = p.Guard(retail, 0); (err == nil) != tc.allowed || err != nil && !errors.Is(err, domain.ErrMarginInversion) {
			t.Fatal(err)
		}
	}
}

func TestPurchasePointsAndTierGuard(t *testing.T) {
	p, err := Procurement(`{"v":1,"currency":"CNY","bundle_points":1000,"bundle_micro":100000000,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":30000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	q, err := p.Cost(Quantities{Calls: 1}, domain.CNY)
	if err != nil || q.Total != 3_000_000 {
		t.Fatal(q, err)
	}
	p, err = Procurement(`{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"through":200000,"price_micro":1000000},{"price_micro":3000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	sale := Book{Version: 1, Items: []Item{flat(Input, 1_000_000, 8_000_000)}}
	if err = p.Guard(sale, 0); !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatal("higher tier must block", err)
	}
	if _, err := Procurement(`{"v":1,"currency":"USD","items":[],"monthly_fee_micro":333}`, domain.CNY, domain.FXQuote{}); err == nil {
		t.Fatal("missing exchange rate treated as free")
	}
}

func TestSpecGuardAndMonthlyFeeBase(t *testing.T) {
	pStd, pHD := int64(2_000_000), int64(4_000_000)
	retail := Book{
		Version: 1,
		Specs:   []Options{{"quality": "standard"}, {"quality": "hd"}},
		Items: []Item{
			{Meter: Images, Basis: 1, When: Options{"quality": "standard"}, Tiers: []Tier{{Price: &pStd}}},
			{Meter: Images, Basis: 1, When: Options{"quality": "hd"}, Tiers: []Tier{{Price: &pHD}}},
		},
	}
	safeCost := `{"v":1,"currency":"CNY","items":[{"meter":"images","basis":1,"when":{"quality":"standard"},"tiers":[{"price_micro":1500000}]},{"meter":"images","basis":1,"when":{"quality":"hd"},"tiers":[{"price_micro":3500000}]}]}`
	p, err := Procurement(safeCost, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Guard(retail, 0); err != nil {
		t.Fatalf("expected safe spec guard, got %v", err)
	}
	invertedCost := `{"v":1,"currency":"CNY","items":[{"meter":"images","basis":1,"when":{"quality":"standard"},"tiers":[{"price_micro":1500000}]},{"meter":"images","basis":1,"when":{"quality":"hd"},"tiers":[{"price_micro":4500000}]}]}`
	pBad, err := Procurement(invertedCost, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	if err := pBad.Guard(retail, 0); !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatalf("expected margin inversion on hd spec, got %v", err)
	}
	monthly, err := Procurement(`{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"monthly_fee_micro":100000000}`, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	feeBase, err := monthly.MonthlyFeeBase()
	if err != nil || feeBase != 720_000_000 {
		t.Fatalf("expected 720_000_000 base monthly fee, got %d err=%v", feeBase, err)
	}
}

func FuzzProcurement(f *testing.F) {
	f.Add(`{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":12000}]}]}`)
	f.Add(`{"v":1,"currency":"CNY","monthly_fee_micro":-5}`)
	f.Fuzz(func(t *testing.T, raw string) {
		p, err := Procurement(raw, domain.USD, domain.FXQuote{})
		if err != nil {
			return
		}
		if p.Version != 1 || !p.Currency.Valid() || p.MonthlyMicro < 0 {
			t.Fatal("invalid accepted", raw)
		}
		if q, err := p.Cost(TokenUsage(1, 2, 3, 4, 5), domain.USD); err == nil && q.Total < 0 {
			t.Fatal("negative cost")
		}
	})
}
