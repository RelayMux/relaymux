package pricing

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// All quantities are integral. A per-minute quote uses basis 60000 on a
// millisecond meter. Context thresholds include reads and writes.
type Meter string

const (
	Input      Meter = "input_tokens"
	Output     Meter = "output_tokens"
	Cached     Meter = "cache_read_tokens"
	Written    Meter = "cache_write_tokens"
	Write5m    Meter = "cache_write_5m_tokens"
	Write1h    Meter = "cache_write_1h_tokens"
	Reasoning  Meter = "reasoning_tokens"
	Calls      Meter = "calls"
	Images     Meter = "images"
	Characters Meter = "characters"
	AudioMS    Meter = "audio_ms"
	InputMS    Meter = "input_video_ms"
	OutputMS   Meter = "output_video_ms"
	Searches   Meter = "searches"
	Documents  Meter = "documents"
)

type Quantities map[Meter]int64

type Options map[string]string

type Tier struct {
	Through int64  `json:"through"`
	Price   *int64 `json:"price_micro"`
}

type Item struct {
	Meter       Meter   `json:"meter"`
	Basis       int64   `json:"basis"`
	Min         int64   `json:"min,omitempty"`
	Max         int64   `json:"max,omitempty"`
	MaxPerUnit  int64   `json:"max_per_unit,omitempty"`
	Step        int64   `json:"step,omitempty"`
	Incremental bool    `json:"incremental,omitempty"`
	When        Options `json:"when,omitempty"`
	Tiers       []Tier  `json:"tiers"`
}

type Book struct {
	Version int       `json:"v"`
	Specs   []Options `json:"specs,omitempty"`
	Items   []Item    `json:"items"`
}

type Line struct {
	Meter    Meter `json:"meter"`
	Quantity int64 `json:"quantity"`
	Basis    int64 `json:"basis"`
	Price    int64 `json:"price_micro"`
	Amount   int64 `json:"amount_micro"`
}

type Quote struct {
	Lines []Line `json:"lines"`
	Total int64  `json:"total_micro"`
}

func invalid(msg string) error { return fmt.Errorf("%w: %s", domain.ErrInvalidConfig, msg) }

func decodeSpec(raw string, v any) error {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return invalid("invalid price specification")
	}
	return nil
}

func (m Meter) valid() bool {
	switch m {
	case Input, Output, Cached, Written, Write5m, Write1h, Reasoning, Calls, Images, Characters, AudioMS, InputMS, OutputMS, Searches, Documents:
		return true
	}
	return false
}

func (b Book) Validate() error {
	if b.Version != 1 || len(b.Items) == 0 || len(b.Items) > 64 {
		return invalid("expected v1 price book with 1 to 64 items")
	}
	seen := map[Meter]bool{}
	for _, i := range b.Items {
		if !i.Meter.valid() {
			return invalid("unknown meter")
		}
		seen[i.Meter] = true
		if i.Basis <= 0 || i.Min < 0 || i.Step < 0 || i.Max < 0 || i.MaxPerUnit < 0 || i.Max > 0 && i.Min > i.Max {
			return invalid("invalid quote basis, step, minimum or cap")
		}
		if len(i.Tiers) == 0 || len(i.Tiers) > 64 {
			return invalid("expected 1 to 64 tiers")
		}
		var prev int64
		for n, t := range i.Tiers {
			if t.Price == nil || *t.Price < 0 {
				return invalid("each tier needs an explicit nonnegative price")
			}
			if n == len(i.Tiers)-1 {
				if t.Through != 0 {
					return invalid("last tier must be open ended")
				}
			} else if t.Through <= prev {
				return invalid("tier thresholds must increase")
			}
			prev = t.Through
		}
	}
	if err := b.validateSpecs(); err != nil {
		return err
	}
	if seen[Write5m] != seen[Write1h] || seen[Write5m] && seen[Written] {
		return invalid("price both cache lifetimes or only the aggregate")
	}
	return nil
}

func flat(m Meter, basis, price int64) Item {
	return Item{Meter: m, Basis: basis, Tiers: []Tier{{Price: &price}}}
}

// Retail normalizes existing M1 prices. Only an explicit item book replaces
// legacy pricing. Metadata-only specs from M1 have no effect on billing.
func Retail(m domain.Model) (Book, error) {
	var book Book
	if m.BillingMode == domain.BillingItems {
		if err := decodeSpec(m.RetailSpecJSON, &book); err != nil {
			return book, err
		}
		return book, book.Validate()
	}
	book.Version = 1
	switch m.BillingMode {
	case domain.BillingPerCall:
		book.Items = []Item{flat(Calls, 1, m.FixedMicro)}
	case domain.BillingPerToken, "":
		book.Items = []Item{flat(Input, domain.TokensPer1M, m.InputMicroPer1M), flat(Output, domain.TokensPer1M, m.OutputMicroPer1M),
			flat(Cached, domain.TokensPer1M, m.CacheReadMicroPer1M), flat(Written, domain.TokensPer1M, m.CacheWriteMicroPer1M)}
	default:
		return book, invalid("unknown billing mode")
	}
	return book, book.Validate()
}

func (i Item) measure(q int64) (int64, error) {
	if q == 0 {
		return 0, nil
	}
	q = max(q, i.Min)
	if i.Max > 0 {
		q = min(q, i.Max)
	}
	if i.Step > 1 && q%i.Step != 0 {
		delta := i.Step - q%i.Step
		if i.Max > 0 && i.Max-q < delta {
			return i.Max, nil
		}
		if q > math.MaxInt64-delta {
			return 0, invalid("step overflow")
		}
		q += delta
	}
	return q, nil
}

func (q *Quote) add(i Item, price, quantity int64, fx fxRatio) error {
	if quantity == 0 {
		return nil
	}
	amount, err := fx.amount(quantity, price, i.Basis)
	if err != nil {
		return err
	}
	if q.Total > math.MaxInt64-amount {
		return invalid("charge overflow")
	}
	q.Total += amount
	q.Lines = append(q.Lines, Line{Meter: i.Meter, Quantity: quantity, Basis: i.Basis, Price: price, Amount: amount})
	return nil
}

// Whole-request tiers use full input context. Incremental tiers charge only
// the quantity in each successive bracket of the selected meter.
func (b Book) Evaluate(usage Quantities, source, base domain.Currency, rate int64) (Quote, error) {
	return b.EvaluateWithOptions(usage, nil, source, base, rate)
}

func (b Book) EvaluateWithOptions(usage Quantities, opts Options, source, base domain.Currency, rate int64) (Quote, error) {
	fx, err := exchange(source, base, rate)
	if err != nil {
		return Quote{}, err
	}
	selected, err := b.Select(opts)
	if err != nil {
		return Quote{}, err
	}
	return selected.quote(usage, fx)
}

func (b Book) quote(usage Quantities, fx fxRatio) (Quote, error) {
	if err := b.Validate(); err != nil {
		return Quote{}, err
	}
	if usage[Write5m] < 0 || usage[Write1h] < 0 || usage[Write5m] > math.MaxInt64-usage[Write1h] {
		return Quote{}, invalid("invalid cache write details")
	}
	writes := usage[Write5m] + usage[Write1h]
	total, reported := usage[Written]
	_, split := b.item(Write5m)
	if reported && (split || writes > 0) && total != writes {
		return Quote{}, invalid("cache write breakdown does not match total")
	}
	if !reported {
		total = writes
	}
	if total < 0 {
		return Quote{}, invalid("negative writes")
	}
	context := total
	for m, n := range usage {
		if n < 0 || !m.valid() {
			return Quote{}, invalid("invalid usage quantity")
		}
		if m == Input || m == Cached {
			if n > math.MaxInt64-context {
				return Quote{}, invalid("context overflow")
			}
			context += n
		}
	}
	_, splitReasoning := b.item(Reasoning)
	quote := Quote{Lines: []Line{}}
	for _, item := range b.Items {
		n, ok := usage[item.Meter]
		if item.Meter == Written && !ok {
			_, short := usage[Write5m]
			_, long := usage[Write1h]
			n, ok = writes, short && long
		}
		if !ok {
			return Quote{}, invalid("missing usage for " + string(item.Meter))
		}
		if item.Meter == Output && !splitReasoning {
			if usage[Reasoning] > math.MaxInt64-n {
				return Quote{}, invalid("output overflow")
			}
			n += usage[Reasoning]
		}
		n, err := item.measure(n)
		if err != nil {
			return Quote{}, err
		}
		lower := int64(0)
		for _, tier := range item.Tiers {
			take := n
			if item.Incremental {
				if tier.Through != 0 {
					take = min(n, tier.Through)
				}
				take -= lower
			} else if tier.Through > 0 && context > tier.Through {
				continue
			}
			if err = quote.add(item, *tier.Price, take, fx); err != nil {
				return Quote{}, err
			}
			if !item.Incremental || tier.Through == 0 || n <= tier.Through {
				break
			}
			lower = tier.Through
		}
	}
	return quote, nil
}

func TokenUsage(input, output, cached, written, reasoning int64) Quantities {
	return Quantities{Input: input, Output: output, Cached: cached, Written: written, Reasoning: reasoning, Calls: 1, Searches: 0, Write5m: 0, Write1h: 0}
}

func (b Book) RetailQuote(usage Quantities) (Quote, error) {
	return b.RetailQuoteWithOptions(usage, nil)
}

func (b Book) RetailQuoteWithOptions(usage Quantities, opts Options) (Quote, error) {
	// Retail is already denominated in micro-credits. Same-unit arithmetic
	// leaves the deployment's currency choice out of the quote.
	selected, err := b.Select(opts)
	if err != nil {
		return Quote{}, err
	}
	return selected.quote(usage, fxRatio{num: 1, den: 1})
}
