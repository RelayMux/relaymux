package pricing

import (
	"errors"
	"fmt"
	"testing"
	"time"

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

func TestCrossMeterPerSecondAndPerImageGuard(t *testing.T) {
	// 1. Same-meter per-second and per-image routes need zero token conversion or max_per_unit.
	videoRetail := Book{Version: 1, Items: []Item{flat(OutputMS, 1000, 500_000)}}
	sameSecOK, err := Procurement(`{"v":1,"currency":"CNY","items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":300000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || sameSecOK.Guard(videoRetail, 1000) != nil {
		t.Fatalf("expected same-meter per-second route to pass: err=%v guard=%v", err, sameSecOK.Guard(videoRetail, 1000))
	}
	sameSecLoss, err := Procurement(`{"v":1,"currency":"CNY","items":[{"meter":"output_video_ms","basis":1000,"tiers":[{"price_micro":600000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || !errors.Is(sameSecLoss.Guard(videoRetail, 0), domain.ErrMarginInversion) {
		t.Fatalf("expected same-meter lossy video route to invert: err=%v guard=%v", err, sameSecLoss.Guard(videoRetail, 0))
	}

	// 2. Cross-meter per-second retail (even with min=5000ms) + supplier output_tokens with max_per_unit.
	// Guard evaluates 1-second marginal rate (not inflated by min=5000ms), and real settlement does NOT cap tokens.
	minVideoRetail := Book{Version: 1, Items: []Item{{Meter: OutputMS, Basis: 1000, Min: 5000, Tiers: []Tier{{Price: ptrInt64(450_000)}}}}}
	tokenVideo, err := Procurement(`{"v":1,"currency":"CNY","items":[{"meter":"output_tokens","basis":1000000,"max_per_unit":22000,"tiers":[{"price_micro":15000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil {
		t.Fatal(err)
	}
	// 22,000 tok/s * ¥15/1M = ¥0.33/s vs ¥0.45/s -> +26.67% margin: passes 10% floor, fails 30% floor.
	if err := tokenVideo.Guard(minVideoRetail, 1000); err != nil {
		t.Fatalf("expected cross-meter video route to pass 10%% floor, got %v", err)
	}
	if err := tokenVideo.Guard(minVideoRetail, 3000); !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatalf("expected cross-meter video route to fail 30%% floor (min must not inflate guard), got %v", err)
	}
	// Actual 10-second video returning 216,000 tokens must settle at exact ¥3.24 (never truncated to 22,000).
	actualCost, err := tokenVideo.Cost(Quantities{OutputMS: 10_000, Output: 216_000}, domain.CNY)
	if err != nil || actualCost.Total != 3_240_000 {
		t.Fatalf("expected uncapped actual settlement 3_240_000, got %+v err=%v", actualCost, err)
	}
	// Missing max_per_unit on cross-meter supplier must be rejected as invalid config.
	unbounded, err := Procurement(`{"v":1,"currency":"CNY","items":[{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":15000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || !errors.Is(unbounded.Guard(videoRetail, 0), domain.ErrInvalidConfig) {
		t.Fatalf("expected unbounded cross-meter route to fail invalid config, got %v", unbounded.Guard(videoRetail, 0))
	}

	// 3. Resolution-tiered video retail with mixed routes: native per-second Route A + cross-meter token Route B.
	tieredVideo := Book{
		Version: 1,
		Specs:   []Options{{"resolution": "480p"}, {"resolution": "720p"}, {"resolution": "1080p"}},
		Items: []Item{
			{Meter: OutputMS, Basis: 1000, When: Options{"resolution": "480p"}, Tiers: []Tier{{Price: ptrInt64(250_000)}}},
			{Meter: OutputMS, Basis: 1000, When: Options{"resolution": "720p"}, Tiers: []Tier{{Price: ptrInt64(450_000)}}},
			{Meter: OutputMS, Basis: 1000, When: Options{"resolution": "1080p"}, Tiers: []Tier{{Price: ptrInt64(950_000)}}},
		},
	}
	routeNativeSec, err := Procurement(`{"v":1,"currency":"CNY","specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_video_ms","basis":1000,"when":{"resolution":"480p"},"tiers":[{"price_micro":150000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"720p"},"tiers":[{"price_micro":300000}]},{"meter":"output_video_ms","basis":1000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":650000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || routeNativeSec.Guard(tieredVideo, 1000) != nil {
		t.Fatalf("expected tiered native per-second route to pass: err=%v guard=%v", err, routeNativeSec.Guard(tieredVideo, 1000))
	}
	routeSeedanceTok, err := Procurement(`{"v":1,"currency":"CNY","specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_tokens","basis":1000000,"max_per_unit":10000,"when":{"resolution":"480p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":22000,"when":{"resolution":"720p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":50000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":15000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || routeSeedanceTok.Guard(tieredVideo, 1000) != nil {
		t.Fatalf("expected tiered token route to pass: err=%v guard=%v", err, routeSeedanceTok.Guard(tieredVideo, 1000))
	}
	route1080Invert, err := Procurement(`{"v":1,"currency":"CNY","specs":[{"resolution":"480p"},{"resolution":"720p"},{"resolution":"1080p"}],"items":[{"meter":"output_tokens","basis":1000000,"max_per_unit":10000,"when":{"resolution":"480p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":22000,"when":{"resolution":"720p"},"tiers":[{"price_micro":15000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":70000,"when":{"resolution":"1080p"},"tiers":[{"price_micro":15000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || !errors.Is(route1080Invert.Guard(tieredVideo, 0), domain.ErrMarginInversion) {
		t.Fatalf("expected 1080p inversion to block: err=%v guard=%v", err, route1080Invert.Guard(tieredVideo, 0))
	}

	// 4. Image per-image tiered by image_size (1K/2K/4K) + ExtractRequestOptions lifts image_size.
	opts := ExtractRequestOptions(map[string]any{"image_size": "2K", "aspect_ratio": "16:9"})
	if opts["image_size"] != "2K" || opts["aspect_ratio"] != "16:9" {
		t.Fatalf("expected image_size option extracted, got %+v", opts)
	}
	tieredImg := Book{
		Version: 1,
		Specs:   []Options{{"image_size": "1K"}, {"image_size": "2K"}, {"image_size": "4K"}},
		Items: []Item{
			{Meter: Images, Basis: 1, When: Options{"image_size": "1K"}, Tiers: []Tier{{Price: ptrInt64(250_000)}}},
			{Meter: Images, Basis: 1, When: Options{"image_size": "2K"}, Tiers: []Tier{{Price: ptrInt64(400_000)}}},
			{Meter: Images, Basis: 1, When: Options{"image_size": "4K"}, Tiers: []Tier{{Price: ptrInt64(850_000)}}},
		},
	}
	geminiImgTok, err := Procurement(`{"v":1,"currency":"USD","fixed_rate_ppm":7200000,"specs":[{"image_size":"1K"},{"image_size":"2K"},{"image_size":"4K"}],"items":[{"meter":"output_tokens","basis":1000000,"max_per_unit":1200,"when":{"image_size":"1K"},"tiers":[{"price_micro":20000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":1800,"when":{"image_size":"2K"},"tiers":[{"price_micro":20000000}]},{"meter":"output_tokens","basis":1000000,"max_per_unit":4000,"when":{"image_size":"4K"},"tiers":[{"price_micro":20000000}]}]}`, domain.CNY, domain.FXQuote{})
	if err != nil || geminiImgTok.Guard(tieredImg, 1000) != nil {
		t.Fatalf("expected cross-meter tiered image route to pass: err=%v guard=%v", err, geminiImgTok.Guard(tieredImg, 1000))
	}
}

func ptrInt64(v int64) *int64 { return &v }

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

func TestM18ExpiredFXOnlyBlocksNewDynamicPurchases(t *testing.T) {
	ctx := PriceContext{Cfg: domain.CommerceSettings{BaseCurrency: domain.USD}, FX: domain.FXQuote{ID: "fixture", RatePPM: 7200000, QuotedAt: time.Now().Add(-49 * time.Hour)}}
	route := domain.ModelRoute{CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":7200000}]}]}`}
	if _, err := ctx.Purchase(route); err == nil {
		t.Fatal("expired dynamic rate accepted")
	}
	route.CostSpecJSON = `{"v":1,"currency":"CNY","fixed_rate_ppm":7200000,"monthly_fee_micro":7200000}`
	if _, err := ctx.Purchase(route); err != nil {
		t.Fatal(err)
	}
	route.CostSpecJSON = `{"v":1,"currency":"USD","monthly_fee_micro":1000000}`
	if _, err := ctx.Purchase(route); err != nil {
		t.Fatal(err)
	}
}
