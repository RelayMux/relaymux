package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
)

type priceContext struct {
	cfg    domain.CommerceSettings
	fx     domain.FXQuote
	retail pricing.Book
}

func (s *Server) prices(ctx context.Context, m domain.Model) (priceContext, error) {
	var p priceContext
	var err error
	p.retail, err = pricing.Retail(m)
	if err != nil {
		return p, err
	}
	p.cfg, err = s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return p, err
	}
	if p.cfg.Revision != 0 {
		p.fx, err = s.fullStore.LatestFX(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			err = nil
		}
	}
	return p, err
}

func (p priceContext) purchase(r domain.ModelRoute) (pricing.Purchase, error) {
	return pricing.Procurement(r.CostSpecJSON, p.cfg.BaseCurrency, p.fx)
}

func (p priceContext) check(r domain.ModelRoute, legacy bool) error {
	if r.CostSpecJSON == "{}" && legacy {
		return nil
	}
	cost, err := p.purchase(r)
	if err != nil {
		return err
	}
	err = cost.Guard(p.retail, p.cfg.MarginFloorBPS)
	if errors.Is(err, domain.ErrMarginInversion) && r.AllowLossyFailover {
		return nil
	}
	return err
}

func (s *Server) evaluator(p priceContext) router.MarginEvaluator {
	return func(_ domain.Model, c domain.RouteWithProvider) router.MarginDecision {
		if c.Route.CostSpecJSON == "{}" {
			s.logger.Warn("legacy route has unknown cost", "route_id", c.Route.ID)
			return router.MarginDecision{}
		}
		cost, err := p.purchase(c.Route)
		if err == nil {
			err = cost.Guard(p.retail, p.cfg.MarginFloorBPS)
		}
		if err == nil {
			return router.MarginDecision{}
		}
		if errors.Is(err, domain.ErrMarginInversion) {
			return router.MarginDecision{IsLossy: true}
		}
		s.logger.Warn("route has no usable cost", "route_id", c.Route.ID, "error", err)
		return router.MarginDecision{Blocked: true}
	}
}

func priceError(w http.ResponseWriter, err error) {
	if errors.Is(err, domain.ErrMarginInversion) {
		writeProtocolError(w, "", http.StatusConflict, "margin_inversion", err.Error(), "")
		return
	}
	writeDomainError(w, "", err, "")
}

func (s *Server) publishRoute(r *http.Request, route domain.ModelRoute, update bool) (domain.ModelRoute, error) {
	if update {
		prev, err := s.fullStore.GetRoute(r.Context(), route.ID)
		if err != nil {
			return route, err
		}
		route.ModelID = prev.ModelID
	}
	m, err := s.fullStore.GetModel(r.Context(), route.ModelID)
	if err != nil {
		return route, err
	}
	p, err := s.prices(r.Context(), m)
	if err != nil {
		return route, err
	}
	if err = p.check(route, false); err != nil {
		return route, err
	}
	return s.fullStore.PublishRoute(r.Context(), route, adminActor(r), update)
}

func (s *Server) validateRetail(ctx context.Context, m domain.Model) error {
	p, err := s.prices(ctx, m)
	if err != nil {
		return err
	}
	if m.Enabled && m.BillingMode != domain.BillingItems {
		allFree := true
		for _, item := range p.retail.Items {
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
	routes, err := s.fullStore.ListRoutesForModel(ctx, m.ID, false)
	if err != nil {
		return err
	}
	for _, row := range routes {
		if row.Route.Enabled {
			if err = p.check(row.Route, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) handlePricePreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Usage   pricing.Quantities `json:"usage"`
		Options pricing.Options    `json:"options,omitempty"`
		Retail  *pricing.Book      `json:"retail,omitempty"`
		Cost    json.RawMessage    `json:"cost,omitempty"`
	}
	m, err := s.fullStore.GetModel(r.Context(), r.PathValue("id"))
	if err != nil {
		priceError(w, err)
		return
	}
	p, err := s.prices(r.Context(), m)
	if err != nil {
		priceError(w, err)
		return
	}
	if r.Method == http.MethodPost {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || len(body.Usage) == 0 {
			writeProtocolError(w, "", 400, "invalid_request", "supply usage quantities", "")
			return
		}
		if body.Retail != nil {
			p.retail = *body.Retail
		}
		if _, ok := body.Usage[pricing.Calls]; !ok {
			body.Usage[pricing.Calls] = 1
		}
	}
	results := []map[string]any{}
	payload := map[string]any{"base_currency": p.cfg.BaseCurrency, "retail_revision": m.RetailRevision}
	if body.Usage != nil {
		q, err := p.retail.RetailQuoteWithOptions(body.Usage, body.Options)
		if err != nil {
			priceError(w, err)
			return
		}
		payload["quote"] = q
	}
	if len(body.Cost) > 0 {
		cost, err := pricing.Procurement(string(body.Cost), p.cfg.BaseCurrency, p.fx)
		if err != nil {
			priceError(w, err)
			return
		}
		result, err := cost.CompareWithOptions(p.retail, body.Usage, body.Options, p.cfg.MarginFloorBPS)
		if err != nil && !errors.Is(err, domain.ErrMarginInversion) {
			priceError(w, err)
			return
		}
		payload["simulation"] = result
	} else {
		rows, err := s.fullStore.ListRoutesForModel(r.Context(), m.ID, false)
		if err != nil {
			priceError(w, err)
			return
		}
		for _, row := range rows {
			route := row.Route
			status := "ok"
			info := map[string]any{"route_id": route.ID, "override": route.AllowLossyFailover, "cost_revision": route.CostRevision}
			cost, err := p.purchase(route)
			if err != nil {
				status = "cost_unknown"
			} else {
				if err = cost.Guard(p.retail, p.cfg.MarginFloorBPS); errors.Is(err, domain.ErrMarginInversion) {
					status = "margin_inversion"
				} else if err != nil {
					status = "incompatible"
				}
				if body.Usage != nil {
					result, err := cost.CompareWithOptions(p.retail, body.Usage, body.Options, p.cfg.MarginFloorBPS)
					if err != nil && !errors.Is(err, domain.ErrMarginInversion) {
						priceError(w, err)
						return
					}
					info["simulation"] = result
				}
			}
			info["status"] = status
			results = append(results, info)
		}
		payload["routes"] = results
	}
	writeJSON(w, 200, payload)
}

type dispatchPrice struct {
	book     pricing.Book
	options  pricing.Options
	purchase *pricing.Purchase
	attempt  int
}

func (s *Server) startAttempt(ctx context.Context, reqID string, attempt int, r domain.ModelRoute, p priceContext, selectedBook pricing.Book, opts pricing.Options) (dispatchPrice, error) {
	d := dispatchPrice{book: selectedBook, options: opts, attempt: attempt}
	a := domain.SupplierAttempt{RequestID: reqID, Attempt: attempt, RouteID: r.ID, ProviderID: r.ProviderID, Revision: r.CostRevision, Snapshot: r.CostSpecJSON}
	if r.CostSpecJSON != "{}" {
		cost, err := p.purchase(r)
		if err != nil {
			return d, err
		}
		snapshot, err := json.Marshal(cost)
		if err != nil {
			return d, err
		}
		a.Snapshot = string(snapshot)
		a.Currency = cost.Currency
		a.RatePPM = cost.Rate
		a.FXID = cost.FXID
		d.purchase = &cost
	}
	return d, s.fullStore.StartAttempt(ctx, a)
}

func (d dispatchPrice) actualCost(usage pricing.Quantities) (*domain.SupplierCost, error) {
	if d.purchase == nil {
		return nil, nil
	}
	p := d.purchase
	converted, err := p.CostWithOptions(usage, d.options, p.Base)
	if err != nil {
		return nil, err
	}
	original, err := p.CostWithOptions(usage, d.options, p.Currency)
	if err != nil {
		return nil, err
	}
	return &domain.SupplierCost{Attempt: d.attempt, OriginalMicro: original.Total, CostMicro: converted.Total}, nil
}
