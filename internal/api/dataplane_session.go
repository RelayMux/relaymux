package api

import (
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/protocol"
	"github.com/RelayMux/relaymux/internal/router"
)

// Resolve before selection; the same immutable seeds are used across failover.
func (s *Server) inferenceRoutes(r *http.Request, model domain.Model, request protocol.CanonicalRequest, keyID string, prices priceContext) ([]router.Candidate, protocol.SessionSeeds, string, error) {
	req := router.SelectRequest{Model: model, Zone: strings.TrimSpace(r.Header.Get("X-RelayMux-Zone")), Evaluate: s.evaluator(r.Context(), prices)}
	var seeds protocol.SessionSeeds
	if request.Embedding != nil {
		req.SessionHash = router.ExtractSessionHash(r.Header, request.PromptCacheKey, request.MetadataUserID, keyID)
	} else {
		seeds = protocol.ResolveSession(r.Header, request, keyID)
		seeds.ApplyAffinity(&req)
	}
	candidates, err := s.router.SelectCandidates(r.Context(), req)
	return candidates, seeds, req.SessionHash, err
}

func bindingHash(hash string, session protocol.OutboundSession) string {
	if session.Source == domain.SourceExplicit || session.Source == domain.SourceFingerprint {
		return hash
	}
	return ""
}
