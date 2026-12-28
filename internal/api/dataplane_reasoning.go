package api

import (
	"context"
	"errors"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
)

// resolveInferenceModelAndReasoning performs exact-match-first model resolution with a controlled
// fallback for the -nothinking virtual suffix on eligible LLM models.
// A disabled explicit model never falls back to suffix stripping.
func (s *Server) resolveInferenceModelAndReasoning(
	ctx context.Context,
	canonReq *protocol.CanonicalRequest,
	op domain.OutboundOperation,
) (model domain.Model, requestedModel string, forceNoThinking bool, ok bool) {
	requestedModel = canonReq.Model
	m, err := s.fullStore.GetModel(ctx, requestedModel)
	if err == nil {
		if !m.Enabled || (m.Modality == domain.ModalityEmbedding) != (op != "") {
			return domain.Model{}, requestedModel, false, false
		}
		return m, requestedModel, false, true
	}
	if !errors.Is(err, domain.ErrNotFound) || op != "" {
		return domain.Model{}, requestedModel, false, false
	}

	baseID, hasSuffix := protocol.ParseNoThinkingSuffix(requestedModel)
	if !hasSuffix {
		return domain.Model{}, requestedModel, false, false
	}
	baseModel, baseErr := s.fullStore.GetModel(ctx, baseID)
	if baseErr != nil || !baseModel.Enabled || baseModel.Modality != domain.ModalityLLM {
		return domain.Model{}, requestedModel, false, false
	}
	if !domain.ModelAllowsNoThinkingSuffix(baseModel.CapabilitiesJSON) {
		return domain.Model{}, requestedModel, false, false
	}
	canonReq.Model = baseModel.ID
	return baseModel, requestedModel, true, true
}
