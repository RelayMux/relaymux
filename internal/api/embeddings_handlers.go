package api

import (
	"fmt"
	"io"
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
)

func (s *Server) handleOpenAIEmbeddings(w http.ResponseWriter, r *http.Request) {
	s.handleInferenceOperation(w, r, domain.ProtocolOpenAIChat, "", false, domain.OpEmbeddings)
}

func readEmbeddingResponse(resp *http.Response, request protocol.CanonicalRequest, op domain.OutboundOperation, dispatch dispatchPrice) ([]byte, protocol.Usage, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxInferenceBodyBytes+1))
	if err != nil || len(raw) > maxInferenceBodyBytes {
		return nil, protocol.Usage{}, fmt.Errorf("unreadable or oversized embedding response")
	}
	items := dispatch.book.Items
	callsOnly := len(items) == 1 && items[0].Meter == pricing.Calls &&
		len(items[0].Tiers) == 1 && items[0].Tiers[0].Through == 0
	return protocol.RewriteEmbeddingResponse(request, op, raw, callsOnly)
}
