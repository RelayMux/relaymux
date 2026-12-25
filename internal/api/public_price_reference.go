package api

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

// ExclusivePricingResolver reads the account's effective retail rates in the
// model's current billing currency. A nil book means the site rates apply.
type ExclusivePricingResolver func(context.Context, domain.User, domain.Model, domain.Currency) (*pricing.Book, error)

func WithExclusivePricingResolver(resolve ExclusivePricingResolver) Option {
	return func(o *serverOptions) { o.exclusivePricing = resolve }
}

type catalogPriceTier struct {
	Through int64 `json:"through,string"`
	Price   int64 `json:"price_micro,string"`
}

type catalogPriceCondition struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type catalogPriceItem struct {
	Meter       pricing.Meter           `json:"meter"`
	Basis       int64                   `json:"basis,string"`
	Min         int64                   `json:"min,string,omitempty"`
	Max         int64                   `json:"max,string,omitempty"`
	Step        int64                   `json:"step,string,omitempty"`
	MaxPerUnit  int64                   `json:"max_per_unit,string,omitempty"`
	Incremental bool                    `json:"incremental,omitempty"`
	When        []catalogPriceCondition `json:"when,omitempty"`
	Tiers       []catalogPriceTier      `json:"tiers"`
}

type catalogPricing struct {
	Currency domain.Currency    `json:"currency"`
	Items    []catalogPriceItem `json:"items"`
}

type officialPriceReference struct {
	catalogPricing
	SourceName string    `json:"source_name"`
	SourceURL  string    `json:"source_url,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func catalogPriceView(items []pricing.Item, currency domain.Currency) *catalogPricing {
	if len(items) == 0 {
		return nil
	}
	view := &catalogPricing{Currency: currency, Items: make([]catalogPriceItem, 0, len(items))}
	for _, item := range items {
		row := catalogPriceItem{
			Meter: item.Meter, Basis: item.Basis, Min: item.Min, Max: item.Max, Step: item.Step,
			MaxPerUnit: item.MaxPerUnit, Incremental: item.Incremental,
			Tiers: make([]catalogPriceTier, 0, len(item.Tiers)),
		}
		for _, name := range slices.Sorted(maps.Keys(item.When)) {
			row.When = append(row.When, catalogPriceCondition{Name: name, Value: item.When[name]})
		}
		for _, tier := range item.Tiers {
			row.Tiers = append(row.Tiers, catalogPriceTier{Through: tier.Through, Price: *tier.Price})
		}
		view.Items = append(view.Items, row)
	}
	return view
}

func comparableCatalogItems(site, other []pricing.Item) []pricing.Item {
	var matched []pricing.Item
	for _, base := range site {
		for _, item := range other {
			if base.Meter == item.Meter && base.Basis == item.Basis && base.Min == item.Min && base.Max == item.Max &&
				base.Step == item.Step && base.MaxPerUnit == item.MaxPerUnit && base.Incremental == item.Incremental &&
				maps.Equal(base.When, item.When) && slices.EqualFunc(base.Tiers, item.Tiers, func(a, b pricing.Tier) bool {
				return a.Through == b.Through
			}) {
				matched = append(matched, item)
				break
			}
		}
	}
	return matched
}

type catalogReferenceVersion struct {
	version domain.ReferenceVersion
	prices  []domain.ReferencePrice
}

// A catalog request loads the retail bindings once and reads each selected
// snapshot at most once. No other binding purpose enters this projection.
func (s *Server) catalogOfficialPrices(ctx context.Context) (func(domain.Model, []pricing.Item) *officialPriceReference, error) {
	bindings, err := s.fullStore.ActiveReferences(ctx, domain.ReferenceRetail)
	if err != nil {
		return nil, err
	}
	versions := make(map[string]catalogReferenceVersion)
	now := time.Now().Unix()
	return func(model domain.Model, retail []pricing.Item) *officialPriceReference {
		pin, ok := bindings[model.ID]
		if !ok || pin.Purpose != domain.ReferenceRetail || pin.TargetID != model.ID || pin.TargetRevision != model.RetailRevision || len(retail) == 0 {
			return nil
		}
		entry, loaded := versions[pin.VersionID]
		if !loaded {
			version, prices, err := s.fullStore.ReferenceVersion(ctx, pin.VersionID)
			if err != nil {
				s.logger.WarnContext(ctx, "could not read catalog reference", "error", err)
			}
			entry = catalogReferenceVersion{version: version, prices: prices}
			versions[pin.VersionID] = entry
		}
		v := entry.version
		if v.SourceID != domain.PriceSourceOpenAIStandard || v.ReviewedAt <= 0 || v.ReviewedAt > now || v.EffectiveAt > now || v.ObservedAt <= 0 || v.ObservedAt > now {
			return nil
		}
		byMeter := make(map[string][]domain.ReferencePrice)
		for _, row := range entry.prices {
			if row.Selector() == pin.Selector {
				byMeter[row.Meter] = append(byMeter[row.Meter], row)
			}
		}
		var items []pricing.Item
		for _, rows := range byMeter {
			if book, err := pricing.ReferenceBook(rows, pin.Selector); err == nil {
				items = append(items, book.Items...)
				// Context compilation may reduce the common basis. Retain the
				// published basis as well when both brackets use it exactly.
				if len(rows) == 2 && len(book.Items[0].Tiers) == 2 && rows[0].Basis == rows[1].Basis && rows[0].Basis != book.Items[0].Basis {
					item := book.Items[0]
					short, long := rows[0], rows[1]
					if short.Context == "long" {
						short, long = long, short
					}
					item.Basis = short.Basis
					item.Tiers = []pricing.Tier{{Through: short.ContextLimit, Price: &short.PriceMicro}, {Price: &long.PriceMicro}}
					items = append(items, item)
				}
			}
		}
		view := catalogPriceView(comparableCatalogItems(retail, items), pin.Selector.Currency)
		if view == nil {
			return nil
		}
		return &officialPriceReference{catalogPricing: *view, SourceName: "OpenAI",
			SourceURL: "https://developers.openai.com/api/docs/pricing", UpdatedAt: time.Unix(v.ObservedAt, 0).UTC()}
	}, nil
}

func catalogRetailItems(model domain.Model) []pricing.Item {
	book, err := pricing.Retail(model)
	if err != nil {
		return nil
	}
	if model.BillingMode == domain.BillingItems || model.BillingMode == domain.BillingPerCall {
		return book.Items
	}
	return slices.DeleteFunc(book.Items, func(item pricing.Item) bool {
		return *item.Tiers[0].Price == 0 && (item.Meter == pricing.Cached || item.Meter == pricing.Written ||
			item.Meter == pricing.Output && (model.Modality == domain.ModalityEmbedding || model.Modality == domain.ModalityRerank))
	})
}

func (s *Server) catalogExclusivePrice(ctx context.Context, u domain.User, model domain.Model, currency domain.Currency, retail []pricing.Item) (*catalogPricing, error) {
	if s.exclusivePricing == nil || len(retail) == 0 || !currency.Valid() {
		return nil, nil
	}
	book, err := s.exclusivePricing(ctx, u, model, currency)
	if err != nil || book == nil {
		return nil, err
	}
	if err := book.Validate(); err != nil {
		return nil, err
	}
	return catalogPriceView(comparableCatalogItems(retail, book.Items), currency), nil
}
