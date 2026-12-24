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
	"github.com/RelayMux/relaymux/internal/pricingsync"
)

func referenceSelectors(rows []domain.ReferencePrice) []domain.ReferenceSelector {
	seen := map[domain.ReferenceSelector]bool{}
	out := []domain.ReferenceSelector{}
	for _, row := range rows {
		sel := row.Selector()
		if !seen[sel] {
			seen[sel] = true
			out = append(out, sel)
		}
	}
	return out
}

type referenceTargetView struct {
	ID       string                  `json:"id"`
	Label    string                  `json:"label"`
	Revision int64                   `json:"revision"`
	Active   *domain.ActiveReference `json:"active,omitempty"`
}

func (s *Server) handleReferenceBindings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	purpose := domain.ReferencePurpose(r.URL.Query().Get("purpose"))
	targets := []referenceTargetView{}
	switch purpose {
	case domain.ReferenceRetail:
		rows, err := s.fullStore.ListModels(ctx, false)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		for _, m := range rows {
			targets = append(targets, referenceTargetView{ID: m.ID, Label: m.DisplayName, Revision: m.RetailRevision})
		}
	case domain.ReferenceProcurement:
		rows, err := s.fullStore.ListAllRoutes(ctx)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		for _, route := range rows {
			targets = append(targets, referenceTargetView{ID: route.ID, Label: route.ModelID + " · " + route.UpstreamModel, Revision: route.CostRevision})
		}
	default:
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	active, err := s.fullStore.ActiveReferences(ctx, purpose)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	for i := range targets {
		if item, ok := active[targets[i].ID]; ok {
			targets[i].Active = &item
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": targets})
}

func (s *Server) handleReferenceSubmitBatch(w http.ResponseWriter, r *http.Request) {
	var b domain.ReferenceBatch
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&b) != nil || decoder.Decode(new(any)) != io.EOF {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	now := time.Now().UTC()
	b, err := s.fullStore.SubmitReferenceBatch(r.Context(), adminActor(r), b, now, now.Add(-pricingsync.ReferenceMaxAge), pricing.ValidateReferencePublication)
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleReferenceGetBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.fullStore.ReferenceBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) activateDueReferenceBatches(ctx context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ids, err := s.fullStore.DueReferenceBatches(ctx, now)
	if err != nil {
		s.logger.Error("list due reference batches", "error", err)
		return
	}
	for _, id := range ids {
		if err := s.fullStore.ActivateReferenceBatch(ctx, id, now, now.Add(-pricingsync.ReferenceMaxAge), pricing.ValidateReferencePublication); err != nil && !errors.Is(err, domain.ErrNotFound) {
			s.logger.Error("activate reference batch", "batch_id", id, "error", err)
		}
	}
}
