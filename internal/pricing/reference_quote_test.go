package pricing

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestReferenceQuoteReplayAndRounding(t *testing.T) {
	at := time.Unix(1798099200, 0).UTC()
	fx := domain.FXQuote{ID: "test-fx", RatePPM: 7_200_000, QuotedAt: at}
	book := Book{Version: 1, Items: []Item{flat(Input, 1_000_000, 8_000_000), flat(Output, 1_000_000, 40_000_000)}}
	bundle := ReferenceContract{Mode: "bundle", Currency: domain.CNY, Multiplier: "0.8", BundleMicro: 400_000_000, BundlePoints: 1000}
	p, scale, err := bundle.Purchase(book, "0.5", domain.USD, fx, at)
	if err != nil || scale != 500_000 {
		t.Fatalf("override must replace inherited multiplier: %+v %d %v", p, scale, err)
	}
	if _, n, err := bundle.Purchase(book, "", domain.USD, fx, at); err != nil || n != 800_000 {
		t.Fatalf("inheritance = %d, %v", n, err)
	}
	snapshot := QuoteSnapshot{Version: 2, RetailReference: "retail", CostReference: "cost", Retail: book, RetailPPM: 100_000,
		Purchase: p, CostPPM: scale, FX: fx}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = DecodeQuoteSnapshot(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	q, err := snapshot.Replay(TokenUsage(10_000, 2000, 0, 0, 0), nil, 0)
	if err != nil || q.Cost.Total != 4_446 || q.Retail.Total != 16_000 || q.Original.Total != 32_000 || *q.SettledBPS != "7221.250000" {
		t.Fatalf("bundle quote %+v: %v", q, err)
	}
	retail, err := (ReferencePlan{Version: 2, Retail: book, RetailPPM: 100_000}).RetailBook()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.GuardReference(retail, 1, scale); !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatalf("one-token rounding was not protected: %v", err)
	}
	q, err = snapshot.Replay(TokenUsage(0, 0, 0, 0, 0), nil, 0)
	if err != nil || q.Retail.Total != 0 || q.Cost.Total != 0 || q.SettledBPS != nil {
		t.Fatalf("zero usage: %+v %v", q, err)
	}
	q, err = snapshot.Replay(TokenUsage(1, 0, 0, 0, 0), nil, 1)
	if !errors.Is(err, domain.ErrMarginInversion) || q.Cost.Total != 1 || q.Retail.Total != 1 || *q.SettledBPS != "0.000000" ||
		*q.TheoreticalBPS != "7222.222222" || q.RetailRounding != "0.200000" || q.CostRounding != "0.777778" {
		t.Fatalf("one-token quote %+v: %v", q, err)
	}
	direct := ReferenceContract{Mode: "usd", Currency: domain.USD, Multiplier: "0.5"}
	p, ppm, err := direct.Purchase(book, "", domain.USD, domain.FXQuote{}, at)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Purchase, snapshot.CostPPM = p, ppm
	q, err = snapshot.Replay(TokenUsage(10_000, 2000, 0, 0, 0), nil, 0)
	if !errors.Is(err, domain.ErrMarginInversion) || q.Cost.Total != 80_000 || q.Retail.Total != 16_000 {
		t.Fatalf("direct quote %+v: %v", q, err)
	}
	if _, _, err := bundle.Purchase(book, "", domain.USD, fx, at.Add(49*time.Hour)); err == nil {
		t.Fatal("stale FX was accepted for new procurement")
	}
	for _, raw := range []string{"0", "-1", "NaN", "1e-1", "0.1234567", "9223372036854.775808"} {
		if n, err := MultiplierPPM(raw); err == nil {
			t.Fatalf("invalid multiplier %s accepted as %d", raw, n)
		}
	}
}

func TestReferenceCustomAndMonthlyContracts(t *testing.T) {
	at := time.Now().UTC()
	fx := domain.FXQuote{ID: "test-fx", RatePPM: 7_200_000, QuotedAt: at}
	custom := ReferenceContract{Mode: "custom", Currency: domain.CNY, Custom: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":7200000}]}]}`}
	monthly := ReferenceContract{Mode: "monthly", Currency: domain.CNY, Custom: `{"v":1,"currency":"CNY","monthly_fee_micro":7200000}`}
	for _, contract := range []ReferenceContract{custom, monthly} {
		p, ppm, err := contract.Purchase(Book{}, "", domain.USD, fx, at)
		if err != nil || ppm != domain.MicroScale {
			t.Fatal(p, ppm, err)
		}
		if _, _, err := contract.Purchase(Book{}, "0.5", domain.USD, fx, at); err == nil {
			t.Fatal("accepted a multiplier on fixed cost")
		}
		quote, err := p.Cost(Quantities{Calls: 1}, domain.USD)
		if err != nil {
			t.Fatal(err)
		}
		if contract.Mode == "monthly" {
			if fee, err := p.MonthlyFeeBase(); err != nil || fee != 1_000_000 || quote.Total != 0 {
				t.Fatal(fee, quote, err)
			}
		} else if quote.Total != 1_000_000 {
			t.Fatal(quote)
		}
	}
}

func TestReferenceBookWholeContextAndUnsupportedRetention(t *testing.T) {
	key := domain.ReferenceKey{Vendor: "openai", Model: "fixture-v1", Region: "global", ServiceTier: "standard",
		Modality: "text", Currency: domain.USD, Unit: "token", Context: "short", ContextLimit: 272_000}
	var rows []domain.ReferencePrice
	for _, rate := range []struct {
		meter       Meter
		short, long int64
	}{{Input, 8_000_000, 16_000_000}, {Output, 40_000_000, 60_000_000}, {Cached, 400_000, 800_000}} {
		short := key
		short.Meter = string(rate.meter)
		long := short
		long.Context = "long"
		rows = append(rows, domain.ReferencePrice{ReferenceKey: short, PriceMicro: rate.short, Basis: 1_000_000, State: "priced"},
			domain.ReferencePrice{ReferenceKey: long, PriceMicro: rate.long, Basis: 1_000_000, State: "priced"})
	}
	book, err := ReferenceBook(rows, key.Selector())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ input, want int64 }{{271_999, 2_176_033}, {272_000, 4_352_061}} {
		q, err := book.RetailQuote(TokenUsage(tc.input, 1, 1, 0, 0))
		if err != nil || q.Total != tc.want {
			t.Fatalf("input %d got %+v, %v", tc.input, q, err)
		}
	}
	key.Meter, key.Retention = string(Written), 30
	rows = append(rows, domain.ReferencePrice{ReferenceKey: key, PriceMicro: 10_000_000, Basis: 1_000_000, State: "priced"})
	if _, err := ReferenceBook(rows, key.Selector()); err == nil {
		t.Fatal("unsupported write retention silently dropped")
	}
}
