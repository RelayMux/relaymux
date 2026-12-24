package api

import (
	"context"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/pricingsync"
)

type referenceRisk struct {
	RouteID        string `json:"route_id"`
	ModelID        string `json:"model_id"`
	CurrentVersion string `json:"current_version"`
	OfficialRaise  bool   `json:"official_raise"`
	Change         string `json:"change"`
	Assessment     string `json:"assessment"`
	DispatchPaused bool   `json:"dispatch_paused,omitempty"`
}

func (s *Server) logReferenceIncrease(ctx context.Context, source string) {
	state, err := s.fullStore.ReferenceSource(ctx, source)
	if err != nil {
		s.logger.Error("risk check could not read reference source", "source", source, "error", err)
		return
	}
	version, prices, err := s.fullStore.ReferenceVersion(ctx, state.LatestID)
	if err != nil {
		s.logger.Error("risk check could not read reference version", "source", source, "error", err)
		return
	}
	risks, err := s.referenceRiskPreview(ctx, version, prices)
	if err != nil {
		s.logger.Error("risk check could not assess affected procurement", "version", version.ID, "error", err)
		return
	}
	for _, risk := range risks {
		if risk.OfficialRaise {
			s.logger.Warn("supplier price increase assessment", "version", version.ID, "model_id", risk.ModelID,
				"route_id", risk.RouteID, "assessment", risk.Assessment)
		}
	}
}

func (s *Server) referenceDiscoveryConflicts(ctx context.Context, version domain.ReferenceVersion, rows []domain.ReferencePrice) ([]domain.ReferenceKey, error) {
	conflicts := []domain.ReferenceKey{}
	if version.SourceID != domain.PriceSourceOpenAIStandard {
		return conflicts, nil
	}
	state, err := s.fullStore.ReferenceSource(ctx, domain.PriceSourceLiteLLM)
	if err != nil || state.LatestID == "" {
		return conflicts, err
	}
	_, discovery, err := s.fullStore.ReferenceVersion(ctx, state.LatestID)
	if err != nil {
		return nil, err
	}
	type meter struct{ vendor, model, meter, unit string }
	indexed := make(map[meter]domain.ReferencePrice)
	for _, row := range discovery {
		if row.State == "priced" && (row.Modality == "chat" || row.Modality == "text") && row.Currency == domain.USD {
			indexed[meter{row.Vendor, row.Model, row.Meter, row.Unit}] = row
		}
	}
	for _, row := range rows {
		if row.State != "priced" || row.Modality != "text" || row.Currency != domain.USD || row.Context != "" || row.Retention != 0 {
			continue
		}
		if other, ok := indexed[meter{row.Vendor, row.Model, row.Meter, row.Unit}]; ok && domain.CompareReferenceRate(row, other) != 0 {
			conflicts = append(conflicts, row.ReferenceKey)
		}
	}
	return conflicts, nil
}

func (s *Server) referenceRiskPreview(ctx context.Context, revision domain.ReferenceVersion, prices []domain.ReferencePrice) ([]referenceRisk, error) {
	out := []referenceRisk{}
	if revision.SourceID != domain.PriceSourceOpenAIStandard {
		return out, nil
	}
	active, err := s.fullStore.ActiveReferences(ctx, domain.ReferenceProcurement)
	if err != nil || len(active) == 0 {
		return out, err
	}
	routes, err := s.fullStore.ListAllRoutes(ctx)
	if err != nil {
		return out, err
	}
	now := time.Now().UTC()
	priorRows := map[string][]domain.ReferencePrice{}
	for _, route := range routes {
		binding, ok := active[route.ID]
		if !ok || binding.VersionID == revision.ID {
			continue
		}
		prior, ok := priorRows[binding.VersionID]
		if !ok {
			_, prior, err = s.fullStore.ReferenceVersion(ctx, binding.VersionID)
			if err != nil {
				return nil, err
			}
			priorRows[binding.VersionID] = prior
		}
		old, err := domain.SelectReference(prior, binding.Selector)
		if err != nil {
			return nil, err
		}
		risk := referenceRisk{RouteID: route.ID, ModelID: route.ModelID, CurrentVersion: binding.VersionID, Assessment: "unverified_contract"}
		if route.Enabled && binding.FollowOfficial {
			if err := s.fullStore.CheckReferenceDispatch(ctx, route, now); err != nil {
				if !errors.Is(err, domain.ErrReferenceIncrease) {
					return nil, err
				}
				risk.DispatchPaused = true
			}
		}
		candidate, err := domain.SelectReference(prices, binding.Selector)
		if err != nil {
			risk.Change = "mapping_review"
			out = append(out, risk)
			continue
		}
		_, diff := pricingsync.CompareReferences(old, candidate)
		switch {
		case diff.Raised > 0:
			risk.OfficialRaise = true
			risk.Change = "increase"
		case diff.Removed > 0 || diff.Changed > 0 || diff.Added > 0:
			risk.Change = "mapping_review"
		case diff.Lowered > 0:
			risk.Change = "decrease"
		default:
			continue
		}
		if binding.Locked {
			risk.Assessment = "locked_reference"
		} else if risk.OfficialRaise {
			result, err := s.assessReferenceIncrease(ctx, route, binding, prices, now)
			if err != nil {
				return nil, err
			}
			risk.Assessment = result
		}
		out = append(out, risk)
	}
	return out, nil
}

func (s *Server) assessReferenceIncrease(ctx context.Context, route domain.ModelRoute, binding domain.ActiveReference, rows []domain.ReferencePrice, now time.Time) (string, error) {
	draft, err := s.fullStore.ReferenceContractDraft(ctx, route.ProviderID, now.Unix())
	if errors.Is(err, domain.ErrNotFound) {
		return "unverified_contract", nil
	}
	if err != nil {
		return "", err
	}
	contract, err := pricing.DecodeReferenceContract(string(draft.Contract))
	if err != nil {
		return "", err
	}
	if !contract.FollowsOfficial {
		return "fixed_contract", nil
	}
	book, err := pricing.ReferenceBook(rows, binding.Selector)
	if err != nil {
		return "unmeasurable", nil
	}
	model, err := s.fullStore.GetModel(ctx, route.ModelID)
	if err != nil {
		return "", err
	}
	pc, err := s.prices(ctx, model)
	if err != nil {
		return "", err
	}
	cost, ppm, err := contract.Purchase(book, "", pc.Cfg.BaseCurrency, pc.FX, now)
	if err != nil {
		return "cost_unavailable", nil
	}
	if err := cost.GuardWithMultiplier(pc.Retail, pc.Cfg.MarginFloorBPS, ppm); err != nil {
		if errors.Is(err, domain.ErrMarginInversion) {
			return "below_margin_floor", nil
		}
		return "incompatible_meters", nil
	}
	return "above_margin_floor", nil
}
