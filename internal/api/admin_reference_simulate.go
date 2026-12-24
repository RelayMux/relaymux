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
	RouteID       string                    `json:"route_id"`
	Contract      pricing.ReferenceContract `json:"contract"`
	RouteOverride string                    `json:"route_multiplier,omitempty"`
	FixedRetail   *pricing.Book             `json:"fixed_retail,omitempty"`
	RetailScale   string                    `json:"retail_multiplier,omitempty"`
	Quantities    pricing.Quantities        `json:"usage"`
	Options       pricing.Options           `json:"options,omitempty"`
	HistoryLimit  int                       `json:"history_limit,omitempty"`
}

func (s *Server) loadReferenceBook(ctx context.Context, kind domain.ReferencePurpose, target string) (pricing.Book, string, error) {
	binding, err := s.fullStore.ActiveReference(ctx, kind, target)
	if err != nil {
		return pricing.Book{}, "", err
	}
	_, rows, err := s.fullStore.ReferenceVersion(ctx, binding.VersionID)
	if err != nil {
		return pricing.Book{}, "", err
	}
	book, err := pricing.ReferenceBook(rows, binding.Selector)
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
	if in.FixedRetail != nil {
		if in.RetailScale != "" {
			return q, 0, domain.ErrInvalidConfig
		}
		q.Retail = *in.FixedRetail
	} else {
		q.Retail, q.RetailReference, err = s.loadReferenceBook(ctx, domain.ReferenceRetail, model)
		if err == nil {
			q.RetailPPM, err = pricing.MultiplierPPM(in.RetailScale)
		}
		if err != nil {
			return q, 0, err
		}
	}
	var cost pricing.Book
	if in.Contract.Mode == "usd" || in.Contract.Mode == "bundle" {
		cost, q.CostReference, err = s.loadReferenceBook(ctx, domain.ReferenceProcurement, route.ID)
		if err != nil {
			return q, 0, err
		}
	}
	q.Purchase, q.CostPPM, err = in.Contract.Purchase(cost, in.RouteOverride, domain.USD, fx, now)
	return q, cfg.MarginFloorBPS, err
}

func (s *Server) handleReferenceSimulation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	model := r.PathValue("id")
	var in referenceSimulationInput
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || len(in.Quantities) == 0 ||
		in.HistoryLimit < 0 || in.HistoryLimit > 1000 {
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
	payload := map[string]any{"snapshot": q, "sample": result, "base_currency": domain.USD}
	if in.HistoryLimit != 0 {
		history, err := s.fullStore.ReferenceReplayUsage(ctx, model, in.HistoryLimit)
		if err != nil {
			priceError(w, err)
			return
		}
		payload["history"] = replayReferenceHistory(q, history, floor)
	}
	writeJSON(w, http.StatusOK, payload)
}

func replayReferenceHistory(q pricing.QuoteSnapshot, history []domain.UsageRecord, floor int64) map[string]any {
	retail, cost := new(big.Int), new(big.Int)
	var lowest *big.Rat
	matched, below, unavailable := 0, 0, 0
	for _, h := range history {
		usage := pricing.Quantities{pricing.Input: h.InputTokens, pricing.Output: h.OutputTokens, pricing.Cached: h.CachedInputTokens,
			pricing.Written: h.CacheWriteTokens, pricing.Reasoning: h.ReasoningTokens, pricing.Calls: 1}
		res, err := q.Replay(usage, nil, floor)
		if err != nil && !errors.Is(err, domain.ErrMarginInversion) {
			unavailable++
			continue
		}
		matched++
		if !res.Allowed {
			below++
		}
		retail.Add(retail, big.NewInt(res.Retail.Total))
		cost.Add(cost, big.NewInt(res.Cost.Total))
		if res.Retail.Total > 0 {
			m := big.NewRat(res.ProfitMicro, res.Retail.Total)
			if lowest == nil || m.Cmp(lowest) < 0 {
				lowest = m
			}
		}
	}
	out := map[string]any{"matched": matched, "below_floor": below, "unavailable": unavailable, "no_samples": len(history) == 0,
		"retail_micro": retail.String(), "cost_micro": cost.String(), "profit_micro": new(big.Int).Sub(retail, cost).String()}
	if lowest != nil {
		out["lowest_margin_bps"] = lowest.Mul(lowest, big.NewRat(10000, 1)).FloatString(6)
	}
	return out
}
