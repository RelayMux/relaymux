package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Server) handleReferencePlan(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if r.Method == http.MethodGet {
		plan, err := s.fullStore.LatestReferencePricePlan(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			if _, err := s.fullStore.GetModel(ctx, id); err != nil {
				priceError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, nil)
			return
		}
		if err != nil {
			priceError(w, err)
			return
		}
		var content struct {
			RetailReference string          `json:"retail_reference"`
			Retail          json.RawMessage `json:"retail"`
		}
		if err := json.Unmarshal(plan.Content, &content); err != nil {
			priceError(w, err)
			return
		}
		fixed := ""
		if content.RetailReference == "" {
			fixed = string(content.Retail)
		}
		writeJSON(w, http.StatusOK, struct {
			store.ReferencePricePlan
			FixedRetailJSON string `json:"fixed_retail_json,omitempty"`
		}{plan, fixed})
		return
	}
	var input struct {
		pricing.ReferencePlanInput
		Revision int64  `json:"expected_revision"`
		Reason   string `json:"reason"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		priceError(w, domain.ErrInvalidConfig)
		return
	}
	model, err := s.fullStore.GetModel(ctx, id)
	if err != nil {
		priceError(w, err)
		return
	}
	plan, pins, err := pricing.BuildReferencePlan(ctx, s.fullStore, model, input.ReferencePlanInput, time.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeProtocolError(w, "", http.StatusConflict, "pricing_input_missing", "approve the required reference binding and supplier contract first", "")
			return
		}
		priceError(w, err)
		return
	}
	if err := s.checkReferencePlanHistory(r, model.ID, plan); err != nil {
		priceError(w, err)
		return
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		priceError(w, err)
		return
	}
	revisions := make(map[string]int64, len(plan.Routes))
	for route, purchase := range plan.Routes {
		revisions[route] = purchase.RouteRevision
	}
	staged, err := s.fullStore.StageReferencePricePlan(ctx, adminActor(r), input.Revision,
		store.ReferencePricePlan{ModelID: id, ModelRevision: model.RetailRevision, Reason: input.Reason, Content: raw}, revisions, pins)
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, staged)
}

func (s *Server) checkReferencePlanHistory(r *http.Request, model string, plan pricing.ReferencePlan) error {
	ctx := r.Context()
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return err
	}
	fx, err := s.fullStore.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	routes, err := s.fullStore.ListRoutesForModel(ctx, model, false)
	if err != nil {
		return err
	}
	checks := make(map[string]*referenceReplayTotals)
	for _, row := range routes {
		route := row.Route
		cost, ok := plan.Routes[route.ID]
		if !ok || route.AllowLossyFailover {
			continue
		}
		purchase, err := cost.Quote(fx, time.Now().UTC())
		if err != nil {
			return err
		}
		checks[route.ID] = &referenceReplayTotals{floor: cfg.MarginFloorBPS, quote: pricing.QuoteSnapshot{
			Version: 2, Retail: plan.Retail, RetailPPM: plan.RetailPPM, Purchase: purchase, CostPPM: purchase.MultiplierPPM(),
		}}
	}
	if len(checks) == 0 {
		return nil
	}
	err = s.fullStore.WalkReferenceReplayUsage(ctx, model, 0, func(row domain.UsageRecord) {
		for _, totals := range checks {
			totals.add(row)
		}
	})
	if err != nil {
		return err
	}
	for id, totals := range checks {
		if totals.below > 0 {
			return fmt.Errorf("%w: route %s has %d historical requests below the margin floor", domain.ErrMarginInversion, id, totals.below)
		}
	}
	return nil
}
