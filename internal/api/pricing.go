package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/router"
)

type priceContext = pricing.PriceContext

func (s *Server) prices(ctx context.Context, m domain.Model) (priceContext, error) {
	return pricing.LoadPriceContext(ctx, s.fullStore, m)
}

func (s *Server) evaluator(ctx context.Context, p priceContext) router.MarginEvaluator {
	return func(_ domain.Model, c domain.RouteWithProvider) router.MarginDecision {
		if err := s.fullStore.CheckReferenceDispatch(ctx, c.Route, time.Now()); err != nil {
			s.logger.Warn("route blocked by supplier price review", "route_id", c.Route.ID, "error", err)
			return router.MarginDecision{Blocked: true}
		}
		if c.Route.CostSpecJSON == "{}" {
			s.logger.Warn("legacy route has unknown cost", "route_id", c.Route.ID)
			return router.MarginDecision{}
		}
		cost, err := p.Purchase(c.Route)
		if err == nil {
			err = cost.Guard(p.Retail, p.Cfg.MarginFloorBPS)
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
	if err = pricing.ValidateRouteForPublish(r.Context(), s.fullStore, m, route); err != nil {
		return route, err
	}
	return s.fullStore.PublishRoute(r.Context(), route, adminActor(r), update)
}

func (s *Server) validateRetail(ctx context.Context, m domain.Model) error {
	if s.compute != nil {
		if err := s.compute.ValidateModel(ctx, m); err != nil {
			return err
		}
	}
	return pricing.ValidateRetailModel(ctx, s.fullStore, m)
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
			p.Retail = *body.Retail
		}
		if _, ok := body.Usage[pricing.Calls]; !ok {
			body.Usage[pricing.Calls] = 1
		}
	}
	results := []map[string]any{}
	payload := map[string]any{"base_currency": p.Cfg.BaseCurrency, "retail_revision": m.RetailRevision}
	if body.Usage != nil {
		q, err := p.Retail.RetailQuoteWithOptions(body.Usage, body.Options)
		if err != nil {
			priceError(w, err)
			return
		}
		payload["quote"] = q
	}
	if len(body.Cost) > 0 {
		cost, err := pricing.Procurement(string(body.Cost), p.Cfg.BaseCurrency, p.FX)
		if err != nil {
			priceError(w, err)
			return
		}
		result, err := cost.CompareWithOptions(p.Retail, body.Usage, body.Options, p.Cfg.MarginFloorBPS)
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
			cost, err := p.Purchase(route)
			if err != nil {
				status = "cost_unknown"
			} else {
				if err = cost.Guard(p.Retail, p.Cfg.MarginFloorBPS); errors.Is(err, domain.ErrMarginInversion) {
					status = "margin_inversion"
				} else if err != nil {
					status = "incompatible"
				}
				if body.Usage != nil {
					result, err := cost.CompareWithOptions(p.Retail, body.Usage, body.Options, p.Cfg.MarginFloorBPS)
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
		cost, err := p.Purchase(r)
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
