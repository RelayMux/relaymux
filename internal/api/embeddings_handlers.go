package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/protocol"
)

func (s *Server) dispatchVertexPredictions(template *http.Request, provider domain.Provider, opts egress.RequestOptions, bodies [][]byte) (*http.Response, error) {
	remaining := int64(maxInferenceBodyBytes)
	predictions := make([]json.RawMessage, 0, len(bodies))
	var last *http.Response
	for _, body := range bodies {
		req, err := http.NewRequestWithContext(template.Context(), template.Method, template.URL.String(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header = template.Header.Clone()
		last, err = s.egress.DoProvider(req, provider, opts)
		if err != nil {
			return nil, err
		}
		if last.StatusCode < 200 || last.StatusCode >= 300 {
			return last, nil
		}
		raw, err := io.ReadAll(io.LimitReader(last.Body, remaining+1))
		_ = last.Body.Close()
		var wire struct {
			Predictions []json.RawMessage `json:"predictions"`
		}
		if err != nil || int64(len(raw)) > remaining ||
			!egress.CloudResponseGuard(provider, last.Request)(string(raw)) ||
			json.Unmarshal(raw, &wire) != nil || len(wire.Predictions) != 1 {
			return nil, fmt.Errorf("invalid Vertex embedding prediction")
		}
		remaining -= int64(len(raw))
		predictions = append(predictions, wire.Predictions[0])
	}
	raw, err := json.Marshal(map[string]any{"predictions": predictions})
	if err != nil {
		return nil, err
	}
	last.Body = io.NopCloser(bytes.NewReader(raw))
	last.ContentLength = int64(len(raw))
	return last, nil
}

func (s *Server) handleOpenAIEmbeddings(w http.ResponseWriter, r *http.Request) {
	s.handleInferenceOperation(w, r, domain.ProtocolOpenAIChat, "", false, domain.OpEmbeddings)
}

func readEmbeddingResponse(resp *http.Response, request protocol.CanonicalRequest, op domain.OutboundOperation, dispatch dispatchPrice, provider domain.Provider) ([]byte, protocol.Usage, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxInferenceBodyBytes+1))
	if err != nil || len(raw) > maxInferenceBodyBytes {
		return nil, protocol.Usage{}, fmt.Errorf("unreadable or oversized embedding response")
	}
	if guard := egress.CloudResponseGuard(provider, resp.Request); guard != nil && !guard(string(raw)) {
		return nil, protocol.Usage{}, fmt.Errorf("invalid cloud embedding response")
	}
	items := dispatch.book.Items
	callsOnly := len(items) == 1 && items[0].Meter == pricing.Calls &&
		len(items[0].Tiers) == 1 && items[0].Tiers[0].Through == 0
	return protocol.RewriteEmbeddingResponse(request, op, raw, callsOnly)
}
