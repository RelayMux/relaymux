package pricing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type ReferencePlanInput struct {
	FixedRetail      *Book             `json:"fixed_retail,omitempty"`
	FixedRetailJSON  string            `json:"fixed_retail_json,omitempty"`
	RetailMultiplier string            `json:"retail_multiplier,omitempty"`
	ContractRoutes   map[string]string `json:"contract_routes"`
}

func (in ReferencePlanInput) FixedBook() (*Book, error) {
	if in.FixedRetailJSON == "" {
		return in.FixedRetail, nil
	}
	if in.FixedRetail != nil {
		return nil, invalid("provide only one fixed USD retail schedule")
	}
	var book Book
	if err := decodeSpec(in.FixedRetailJSON, &book); err != nil {
		return nil, err
	}
	return &book, nil
}

func RetailMultiplier(raw string, cfg domain.CommerceSettings) (int64, error) {
	if raw == "" && cfg.DefaultRetailPPM > 0 {
		return cfg.DefaultRetailPPM, nil
	}
	return MultiplierPPM(raw)
}

// ReferencePlan pins the versioned inputs for a single model. FX is verified
// at quotation time and is captured in the per-attempt snapshot, not the plan.
type ReferencePlan struct {
	Version         int                          `json:"v"`
	Retail          Book                         `json:"retail"`
	RetailPPM       int64                        `json:"retail_ppm,string"`
	RetailReference string                       `json:"retail_reference,omitempty"`
	Routes          map[string]ReferencePlanCost `json:"routes"`
}

type ReferencePlanCost struct {
	RouteRevision    int64             `json:"route_revision"`
	ContractRevision int64             `json:"contract_revision,omitempty"`
	Reference        string            `json:"reference,omitempty"`
	RouteMultiplier  string            `json:"route_multiplier,omitempty"`
	Contract         ReferenceContract `json:"contract"`
	Book             Book              `json:"book"`
	Manual           string            `json:"manual,omitempty"`
}

func BoundReference(ctx context.Context, st *store.Store, purpose domain.ReferencePurpose, target string) (Book, domain.ActiveReference, error) {
	binding, err := st.ActiveReference(ctx, purpose, target)
	if err != nil {
		return Book{}, binding, err
	}
	_, rows, err := st.ReferenceVersion(ctx, binding.VersionID)
	if err != nil {
		return Book{}, binding, err
	}
	book, err := ReferenceBook(rows, binding.Selector)
	return book, binding, err
}

func (p ReferencePlan) RetailBook() (Book, error) {
	if p.Version != 2 || p.RetailPPM <= 0 {
		return Book{}, invalid("invalid reference retail version or multiplier")
	}
	if err := p.Retail.Validate(); err != nil {
		return Book{}, err
	}
	if p.RetailPPM == domain.MicroScale {
		return p.Retail, nil
	}
	book := p.Retail
	book.Items = make([]Item, len(p.Retail.Items))
	for i, item := range p.Retail.Items {
		var err error
		book.Items[i], err = preserveRetailItem(item, fxRatio{num: 1, den: 1, multiplierPPM: p.RetailPPM})
		if err != nil {
			return Book{}, err
		}
	}
	return book, book.Validate()
}

func (c ReferencePlanCost) Quote(fx domain.FXQuote, at time.Time) (Purchase, error) {
	var p Purchase
	var ppm int64
	var err error
	if c.Manual != "" {
		p, err = Procurement(c.Manual, domain.USD, fx)
		if err == nil && p.FXID != "" {
			err = requireQuoteFX(p, fx, 0, at)
		}
		ppm = domain.MicroScale
	} else {
		p, ppm, err = c.Contract.Purchase(c.Book, c.RouteMultiplier, domain.USD, fx, at)
	}
	if err == nil {
		if p.FXID == "" {
			fx = domain.FXQuote{}
		}
		p.reference = &purchaseReference{MultiplierPPM: ppm, ReferenceID: c.Reference, ContractRevision: c.ContractRevision, FX: fx}
	}
	return p, err
}

func BuildReferencePlan(ctx context.Context, st *store.Store, model domain.Model, in ReferencePlanInput, at time.Time) (ReferencePlan, []domain.ActiveReference, error) {
	p := ReferencePlan{Version: 2, RetailPPM: domain.MicroScale, Routes: map[string]ReferencePlanCost{}}
	var pins []domain.ActiveReference
	cfg, err := st.CommerceSettings(ctx)
	if err != nil {
		return p, nil, err
	}
	fixed, err := in.FixedBook()
	if err != nil {
		return p, nil, err
	}
	if fixed != nil {
		if in.RetailMultiplier != "" {
			return p, nil, invalid("fixed USD retail excludes a reference multiplier")
		}
		p.Retail = *fixed
	} else {
		book, pin, err := BoundReference(ctx, st, domain.ReferenceRetail, model.ID)
		if err != nil {
			return p, nil, err
		}
		p.RetailPPM, err = RetailMultiplier(in.RetailMultiplier, cfg)
		if err != nil {
			return p, nil, err
		}
		p.Retail, p.RetailReference = book, pin.VersionID
		pins = append(pins, pin)
	}
	retail, err := p.RetailBook()
	if err != nil {
		return p, nil, err
	}
	fx, err := st.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return p, nil, err
	}
	routes, err := st.ListRoutesForModel(ctx, model.ID, false)
	if err != nil {
		return p, nil, err
	}
	matched := 0
	for _, row := range routes {
		route := row.Route
		override, contract := in.ContractRoutes[route.ID]
		if !route.Enabled && !contract {
			continue
		}
		cost := ReferencePlanCost{RouteRevision: route.CostRevision, Manual: route.CostSpecJSON}
		if contract {
			matched++
			var pin *domain.ActiveReference
			cost, pin, err = buildPlanContract(ctx, st, route, override, at)
			if err != nil {
				return p, nil, fmt.Errorf("route %s: %w", route.ID, err)
			}
			if pin != nil {
				pins = append(pins, *pin)
			}
		}
		quote, err := cost.Quote(fx, at)
		if err != nil {
			return p, nil, fmt.Errorf("route %s: %w", route.ID, err)
		}
		if err := quote.Guard(retail, cfg.MarginFloorBPS); err != nil && !(errors.Is(err, domain.ErrMarginInversion) && route.AllowLossyFailover) {
			return p, nil, fmt.Errorf("route %s: %w", route.ID, err)
		}
		p.Routes[route.ID] = cost
	}
	if matched != len(in.ContractRoutes) || len(p.Routes) == 0 {
		return p, nil, invalid("plan needs valid catalog routes and supplier selections")
	}
	return p, pins, nil
}

func buildPlanContract(ctx context.Context, st *store.Store, route domain.ModelRoute, override string, at time.Time) (ReferencePlanCost, *domain.ActiveReference, error) {
	c := ReferencePlanCost{RouteRevision: route.CostRevision, RouteMultiplier: override}
	draft, err := st.ReferenceContractDraft(ctx, route.ProviderID, at.Unix())
	if err != nil {
		return c, nil, err
	}
	c.ContractRevision = draft.Revision
	c.Contract, err = DecodeReferenceContract(string(draft.Contract))
	if err != nil || c.Contract.Mode != "usd" && c.Contract.Mode != "bundle" {
		return c, nil, err
	}
	book, pin, err := BoundReference(ctx, st, domain.ReferenceProcurement, route.ID)
	c.Book, c.Reference = book, pin.VersionID
	return c, &pin, err
}
