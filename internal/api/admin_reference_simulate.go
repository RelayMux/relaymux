package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

type referenceSimulationInput struct {
	RouteID         string                     `json:"route_id"`
	Contract        *pricing.ReferenceContract `json:"contract,omitempty"`
	RouteOverride   string                     `json:"route_multiplier,omitempty"`
	ExistingCost    bool                       `json:"use_existing_cost,omitempty"`
	FixedRetail     *pricing.Book              `json:"fixed_retail,omitempty"`
	FixedRetailJSON string                     `json:"fixed_retail_json,omitempty"`
	RetailScale     string                     `json:"retail_multiplier,omitempty"`
	Quantities      pricing.Quantities         `json:"usage"`
	Options         pricing.Options            `json:"options,omitempty"`
	HistoryLimit    int                        `json:"history_limit,omitempty"`
	HistoryAll      bool                       `json:"history_all,omitempty"`
}

func (s *Server) loadReferenceBook(ctx context.Context, kind domain.ReferencePurpose, target string) (pricing.Book, string, error) {
	book, binding, err := pricing.BoundReference(ctx, s.fullStore, kind, target)
	return book, binding.VersionID, err
}

func (s *Server) simulateReference(ctx context.Context, model string, in referenceSimulationInput, now time.Time) (pricing.QuoteSnapshot, int64, error) {
	q := pricing.QuoteSnapshot{Version: 2, RetailPPM: domain.MicroScale}
	route, err := s.fullStore.GetRoute(ctx, in.RouteID)
	if err != nil || route.ModelID != model {
		if err != nil {
			return q, 0, err
		}
		return q, 0, domain.ErrInvalidConfig
	}
	cfg, err := s.fullStore.CommerceSettings(ctx)
	if err != nil {
		return q, 0, err
	}
	fx, err := s.fullStore.LatestFX(ctx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return q, 0, err
	}
	q.FX = fx
	contract := in.Contract
	if in.ExistingCost && (contract != nil || in.RouteOverride != "") {
		return q, 0, domain.ErrInvalidConfig
	}
	if contract == nil && !in.ExistingCost {
		draft, err := s.fullStore.ReferenceContractDraft(ctx, route.ProviderID, now.Unix())
		if err != nil {
			return q, 0, err
		}
		parsed, err := pricing.DecodeReferenceContract(string(draft.Contract))
		if err != nil {
			return q, 0, err
		}
		contract = &parsed
		q.ContractVersion = draft.Revision
	}
	fixed, err := (pricing.ReferencePlanInput{FixedRetail: in.FixedRetail, FixedRetailJSON: in.FixedRetailJSON}).FixedBook()
	if err != nil {
		return q, 0, err
	}
	if fixed != nil {
		if in.RetailScale != "" {
			return q, 0, domain.ErrInvalidConfig
		}
		q.Retail = *fixed
	} else {
		q.Retail, q.RetailReference, err = s.loadReferenceBook(ctx, domain.ReferenceRetail, model)
		if err == nil {
			q.RetailPPM, err = pricing.RetailMultiplier(in.RetailScale, cfg)
		}
		if err != nil {
			return q, 0, err
		}
	}
	if in.ExistingCost {
		q.Purchase, err = (pricing.ReferencePlanCost{Manual: route.CostSpecJSON}).Quote(fx, now)
		q.CostPPM = domain.MicroScale
		return q, cfg.MarginFloorBPS, err
	}
	var cost pricing.Book
	if contract.Mode == "usd" || contract.Mode == "bundle" {
		cost, q.CostReference, err = s.loadReferenceBook(ctx, domain.ReferenceProcurement, route.ID)
		if err != nil {
			return q, 0, err
		}
	}
	q.Purchase, q.CostPPM, err = contract.Purchase(cost, in.RouteOverride, domain.USD, fx, now)
	return q, cfg.MarginFloorBPS, err
}

func (s *Server) handleReferenceSimulation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	model := r.PathValue("id")
	var in referenceSimulationInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || len(in.Quantities) == 0 ||
		in.HistoryLimit < 0 || in.HistoryLimit > 1000 || in.HistoryAll && in.HistoryLimit != 0 {
		priceError(w, domain.ErrInvalidConfig)
		return
	}
	q, floor, err := s.simulateReference(ctx, model, in, time.Now().UTC())
	if err != nil {
		priceError(w, err)
		return
	}
	result, err := q.Replay(in.Quantities, in.Options, floor)
	if err != nil && !errors.Is(err, domain.ErrMarginInversion) {
		priceError(w, err)
		return
	}
	snapshot, err := json.Marshal(q)
	if err != nil {
		priceError(w, err)
		return
	}
	payload := map[string]any{"snapshot_json": string(snapshot), "sample": explicitReferenceSimulation(result), "base_currency": domain.USD,
		"original_currency": q.Purchase.Currency}
	if q.Purchase.MonthlyMicro > 0 {
		payload["monthly_fee"] = explicitMoney{Micro: q.Purchase.MonthlyMicro, Currency: q.Purchase.Currency}
	}
	if in.HistoryLimit != 0 || in.HistoryAll {
		history := referenceReplayTotals{quote: q, floor: floor}
		replayCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		err := s.fullStore.WalkReferenceReplayUsage(replayCtx, model, in.HistoryLimit, history.add)
		if err != nil {
			priceError(w, err)
			return
		}
		payload["history"] = history.result()
	}
	writeJSON(w, http.StatusOK, payload)
}

func explicitReferenceSimulation(s pricing.ReferenceSimulation) map[string]any {
	quote := func(q pricing.Quote) map[string]any {
		type line struct {
			Meter    pricing.Meter `json:"meter"`
			Quantity int64         `json:"quantity,string"`
			Basis    int64         `json:"basis,string"`
			Price    int64         `json:"price_micro,string"`
			Amount   int64         `json:"amount_micro,string"`
		}
		lines := make([]line, 0, len(q.Lines))
		for _, l := range q.Lines {
			lines = append(lines, line{l.Meter, l.Quantity, l.Basis, l.Price, l.Amount})
		}
		return map[string]any{"lines": lines, "total_micro": big.NewInt(q.Total).String()}
	}
	return map[string]any{"retail": quote(s.Retail), "cost": quote(s.Cost), "original_cost": quote(s.Original),
		"nominal_points": s.NominalPoints,
		"profit_micro":   big.NewInt(s.ProfitMicro).String(), "allowed": s.Allowed, "theoretical_margin_bps": s.TheoreticalBPS,
		"settled_margin_bps": s.SettledBPS, "margin_delta_bps": s.DeltaBPS,
		"retail_rounding_micro": s.RetailRounding, "cost_rounding_micro": s.CostRounding}
}

type referenceReplayTotals struct {
	quote                                  pricing.QuoteSnapshot
	floor                                  int64
	retail, cost                           big.Int
	lowest                                 *big.Rat
	matched, below, unavailable, estimated int64
}

func (t *referenceReplayTotals) add(h domain.UsageRecord) {
	usage, ok := pricing.HistoricalReplayUsage(h)
	if !ok {
		t.unavailable++
		return
	}
	res, err := t.quote.Replay(usage.Quantities, usage.Options, t.floor)
	if err != nil && !errors.Is(err, domain.ErrMarginInversion) {
		t.unavailable++
		return
	}
	t.matched++
	if len(h.EstimatedFields) > 0 {
		t.estimated++
	}
	if !res.Allowed {
		t.below++
	}
	t.retail.Add(&t.retail, big.NewInt(res.Retail.Total))
	t.cost.Add(&t.cost, big.NewInt(res.Cost.Total))
	if res.Retail.Total > 0 {
		m := big.NewRat(res.ProfitMicro, res.Retail.Total)
		if t.lowest == nil || m.Cmp(t.lowest) < 0 {
			t.lowest = m
		}
	}
}

func (t *referenceReplayTotals) result() map[string]any {
	out := map[string]any{"matched": t.matched, "below_floor": t.below, "unavailable": t.unavailable,
		"estimated": t.estimated, "no_samples": t.matched+t.unavailable == 0,
		"retail_micro": t.retail.String(), "cost_micro": t.cost.String(), "profit_micro": new(big.Int).Sub(&t.retail, &t.cost).String()}
	if t.matched > 0 {
		out["below_floor_share_bps"] = big.NewRat(t.below*10_000, t.matched).FloatString(6)
	}
	if t.lowest != nil {
		out["lowest_margin_bps"] = new(big.Rat).Mul(t.lowest, big.NewRat(10000, 1)).FloatString(6)
	}
	return out
}
