package api

import (
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// handlePublicModelMetrics exposes anonymized 24h storefront telemetry with
// zero raw request counts or upstream topology fields.
func (s *Server) handlePublicModelMetrics(w http.ResponseWriter, r *http.Request) {
	metrics, err := s.fullStore.ListPublicModelMetrics(r.Context(), time.Now().UTC())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	if metrics == nil {
		metrics = []domain.PublicModelMetrics{}
	}
	for i := range metrics {
		if metrics[i].Sparkline24h == nil {
			metrics[i].Sparkline24h = make([]*int64, 24)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"data": metrics})
}
