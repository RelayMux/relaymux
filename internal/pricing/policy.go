package pricing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

// PriceContext bundles a model's validated retail book with the active base currency and FX quote.
type PriceContext struct {
	Cfg              domain.CommerceSettings
	FX               domain.FXQuote
	Retail           Book
	PlanRevision     int64
	LedgerGeneration int64
	plan             *ReferencePlan
	at               time.Time
}

// LoadPriceContext loads the retail book, commerce settings, and latest FX quote for a model.
func LoadPriceContext(ctx context.Context, st *store.Store, m domain.Model) (PriceContext, error) {
	p, err := loadLegacyPriceContext(ctx, st, m)
	if err != nil || p.Cfg.BaseCurrency != domain.USD {
		return p, err
	}
	active, err := st.ActiveReferencePricePlan(ctx, m.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if active.ModelRevision != m.RetailRevision {
		return p, fmt.Errorf("%w: model retail changed since the quote plan was approved", domain.ErrConflict)
	}
	p.plan = new(ReferencePlan)
	if err := decodeSpec(string(active.Content), p.plan); err != nil {
		return p, err
	}
	p.Retail, err = p.plan.RetailBook()
	p.PlanRevision, p.at = active.Revision, time.Now().UTC()
	return p, err
}

func loadLegacyPriceContext(ctx context.Context, st *store.Store, m domain.Model) (PriceContext, error) {
	var p PriceContext
	var err error
	p.Retail, err = Retail(m)
	if err != nil {
		return p, err
	}
	p.Cfg, err = st.CommerceSettings(ctx)
	if err != nil {
		return p, err
	}
	epoch, err := st.LedgerCurrency(ctx)
	if err != nil {
		return p, err
	}
	if epoch.Currency != p.Cfg.BaseCurrency {
		return p, domain.ErrConflict
	}
	p.LedgerGeneration = epoch.Generation
	if p.Cfg.Revision != 0 {
		p.FX, err = st.LatestFX(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			err = nil
		}
	}
	return p, err
}

// Purchase converts a route's cost spec into the base currency using the loaded FX context.
func (p PriceContext) Purchase(r domain.ModelRoute) (Purchase, error) {
	if p.plan != nil {
		cost, ok := p.plan.Routes[r.ID]
		if !ok || cost.RouteRevision != r.CostRevision {
			return Purchase{}, fmt.Errorf("%w: route cost changed since the quote plan was approved", domain.ErrConflict)
		}
		quote, err := cost.Quote(p.FX, p.at)
		if err == nil {
			quote.reference.PlanRevision = p.PlanRevision
		}
		return quote, err
	}
	quote, err := Procurement(r.CostSpecJSON, p.Cfg.BaseCurrency, p.FX)
	if err == nil && quote.FXID != "" {
		err = requireQuoteFX(quote, p.FX, 0, time.Now().UTC())
	}
	return quote, err
}

func (p PriceContext) HasPurchase(r domain.ModelRoute) bool {
	return p.plan != nil || (r.CostSpecJSON != "" && r.CostSpecJSON != "{}")
}

func (p PriceContext) ExpectedPlanRevision() *int64 {
	if p.Cfg.BaseCurrency != domain.USD {
		return nil
	}
	return &p.PlanRevision
}

// ValidateRoute checks that a route's procurement cost satisfies the gross margin floor.
func (p PriceContext) ValidateRoute(r domain.ModelRoute, allowLegacy bool) error {
	if r.CostSpecJSON == "{}" && allowLegacy {
		return nil
	}
	cost, err := p.Purchase(r)
	if err != nil {
		return err
	}
	err = cost.Guard(p.Retail, p.Cfg.MarginFloorBPS)
	if errors.Is(err, domain.ErrMarginInversion) && r.AllowLossyFailover {
		return nil
	}
	return err
}

// ValidateRetailModel enforces retail pricing sanity and verifies all enabled routes cover the margin floor.
func ValidateRetailModel(ctx context.Context, st *store.Store, m domain.Model) error {
	p, err := loadLegacyPriceContext(ctx, st, m)
	if err != nil {
		return err
	}
	if m.Enabled && m.BillingMode != domain.BillingItems {
		allFree := true
		for _, item := range p.Retail.Items {
			if *item.Tiers[0].Price != 0 {
				allFree = false
			}
		}
		if allFree {
			return fmt.Errorf("%w: use explicit zero-price items for free service", domain.ErrInvalidConfig)
		}
	}
	if !m.Enabled {
		return nil
	}
	routes, err := st.ListRoutesForModel(ctx, m.ID, false)
	if err != nil {
		return err
	}
	for _, row := range routes {
		if row.Route.Enabled {
			if err = p.ValidateRoute(row.Route, true); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateRouteForPublish validates both the model retail pricing and the candidate route cost/margin floor.
// Shared by L5 catalog/admin routes and L4/L5 managed compute publication without reversing the DAG.
func ValidateRouteForPublish(ctx context.Context, st *store.Store, m domain.Model, r domain.ModelRoute) error {
	p, err := loadLegacyPriceContext(ctx, st, m)
	if err != nil {
		return err
	}
	if m.Enabled && m.BillingMode != domain.BillingItems {
		allFree := true
		for _, item := range p.Retail.Items {
			if *item.Tiers[0].Price != 0 {
				allFree = false
			}
		}
		if allFree {
			return fmt.Errorf("%w: use explicit zero-price items for free service", domain.ErrInvalidConfig)
		}
	}
	return p.ValidateRoute(r, false)
}
