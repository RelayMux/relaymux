package pricing

import (
	"math"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestBillingTiersAndMeters(t *testing.T) {
	a, b := int64(1), int64(2)
	input := Item{Meter: Input, Basis: 1, Tiers: []Tier{{Through: 200000, Price: &a}, {Price: &b}}}
	output := input
	output.Meter = Output
	tiered := Book{Version: 1, Items: []Item{input, output, flat(Cached, 10, 1)}}
	for _, tc := range []struct{ context, want int64 }{{200000, 29020}, {200001, 39042}, {210000, 59040}} {
		q, err := tiered.RetailQuote(TokenUsage(tc.context-190000, 20, 190000, 0, 0))
		if err != nil || q.Total != tc.want {
			t.Fatalf("context %d got %+v %v", tc.context, q, err)
		}
	}
	input.Incremental = true
	q, err := (Book{Version: 1, Items: []Item{input}}).RetailQuote(TokenUsage(200100, 0, 0, 0, 0))
	if err != nil || q.Total != 200200 || len(q.Lines) != 2 {
		t.Fatal(q, err)
	}
	audio := flat(AudioMS, 60000, 600000)
	for _, tc := range []struct{ step, want int64 }{{1000, 750000}, {60000, 1200000}} {
		audio.Step = tc.step
		q, err := (Book{Version: 1, Items: []Item{audio}}).RetailQuote(Quantities{AudioMS: 75000})
		if err != nil || q.Total != tc.want {
			t.Fatal(q, err)
		}
	}
	video := flat(InputMS, 1000, 200000)
	video.Max = 5000
	q, err = (Book{Version: 1, Items: []Item{video, flat(OutputMS, 1000, 1500000)}}).RetailQuote(Quantities{InputMS: 10000, OutputMS: 8000})
	if err != nil || q.Total != 13000000 {
		t.Fatal(q, err)
	}
}

func TestBillingMissingAndOverflow(t *testing.T) {
	for _, raw := range []string{`{}`, `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{}]}]}`, `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":-1}]}]}`, `{"v":1,"unknown":"x","items":[]}`} {
		if _, err := Retail(domain.Model{BillingMode: domain.BillingItems, RetailSpecJSON: raw}); err == nil {
			t.Fatal(raw)
		}
	}
	book := Book{Version: 1, Items: []Item{flat(Calls, 1, math.MaxInt64), flat(Input, 1, 2)}}
	for _, u := range []Quantities{{Calls: 1}, {Calls: 1, Input: 1}, {Calls: 1, Input: -1}} {
		if _, err := book.RetailQuote(u); err == nil {
			t.Fatal("accepted", u)
		}
	}
}

func TestDisjointReasoning(t *testing.T) {
	b := Book{Version: 1, Items: []Item{flat(Output, 1, 3)}}
	u := TokenUsage(0, 4, 0, 0, 2)
	q, err := b.RetailQuote(u)
	if err != nil || q.Total != 18 {
		t.Fatal(q, err)
	}
	b.Items = append(b.Items, flat(Reasoning, 1, 7))
	q, err = b.RetailQuote(u)
	if err != nil || q.Total != 26 {
		t.Fatal(q, err)
	}
}

func TestDisjointCacheTiersAndTools(t *testing.T) {
	b := Book{Version: 1, Items: []Item{flat(Write5m, 1, 2), flat(Write1h, 1, 4), flat(Searches, 1, 500)}}
	u := TokenUsage(0, 0, 0, 5000, 0)
	u[Write5m], u[Write1h], u[Searches] = 3000, 2000, 2
	q, err := b.RetailQuote(u)
	if err != nil || q.Total != 15000 {
		t.Fatal(q, err)
	}
	aggregate := Book{Version: 1, Items: []Item{flat(Written, 1, 2)}}
	q, err = aggregate.RetailQuote(u)
	if err != nil || q.Total != 10000 {
		t.Fatal(q, err)
	}
	u[Written] = 1000
	if _, err = b.RetailQuote(u); err == nil {
		t.Fatal("accepted conflicting writes")
	}
	b.Items = append(b.Items, flat(Written, 1, 2))
	if err = b.Validate(); err == nil {
		t.Fatal("allowed billing cache writes twice")
	}
}
