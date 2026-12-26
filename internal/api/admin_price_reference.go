package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricingsync"
)

const referenceAdminPath = "/api/v1/admin/price-reference"

func (s *Server) registerPriceReferenceRoutes() {
	s.mux.HandleFunc("GET "+referenceAdminPath+"/catalog", s.requireAdmin(s.handleReferenceCatalog))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/sync", s.requireAdmin(s.handleReferenceSync))
	s.mux.HandleFunc("PUT "+referenceAdminPath+"/auto-sync", s.requireAdmin(s.handleReferenceAutoSync))
	s.mux.HandleFunc("GET "+referenceAdminPath+"/match", s.requireAdmin(s.handleReferenceMatch))
	s.mux.HandleFunc("GET "+referenceAdminPath+"/sources", s.requireAdmin(s.handleReferenceSources))
	s.mux.HandleFunc("PUT "+referenceAdminPath+"/sources/{id}", s.requireAdmin(s.handleReferenceConfigure))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/sources/{id}/refresh", s.requireAdmin(s.handleReferenceRefresh))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/sources/{id}/release", s.requireAdmin(s.handleReferenceRelease))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/sources/{id}/dismiss", s.requireAdmin(s.handleReferenceDismiss))
	s.mux.HandleFunc("GET "+referenceAdminPath+"/versions/{id}", s.requireAdmin(s.handleReferencePreview))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/versions/{id}/verify", s.requireAdmin(s.handleReferenceVerify))
	s.mux.HandleFunc("GET "+referenceAdminPath+"/bindings", s.requireAdmin(s.handleReferenceBindings))
	s.mux.HandleFunc("POST "+referenceAdminPath+"/batches", s.requireAdmin(s.handleReferenceSubmitBatch))
	s.mux.HandleFunc("GET "+referenceAdminPath+"/batches/{id}", s.requireAdmin(s.handleReferenceGetBatch))
}

type adminReferenceSource struct {
	pricingsync.ReferenceSource
	State    domain.ReferenceSourceState `json:"state"`
	Stale    bool                        `json:"stale"`
	Versions []domain.ReferenceVersion   `json:"versions"`
}

func (s *Server) loadAdminReferenceSources(ctx context.Context) ([]adminReferenceSource, error) {
	sources := pricingsync.ReferenceSources()
	out := make([]adminReferenceSource, 0, len(sources))
	oldest := time.Now().UTC().Add(-pricingsync.ReferenceMaxAge).Unix()
	for _, src := range sources {
		state, err := s.fullStore.ReferenceSource(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		versions, err := s.fullStore.ReferenceVersions(ctx, src.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, adminReferenceSource{src, state, state.LastSuccess < oldest, versions})
	}
	return out, nil
}

func (s *Server) handleReferenceSources(w http.ResponseWriter, r *http.Request) {
	out, err := s.loadAdminReferenceSources(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": out})
}

func (s *Server) handleReferenceConfigure(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeReferenceBody(w, r, &body) || body.Enabled == nil {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	err := s.fullStore.SetReferenceSourceEnabled(r.Context(), adminActor(r), r.PathValue("id"), *body.Enabled)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReferenceRefresh(w http.ResponseWriter, r *http.Request) {
	if _, err := s.pricingsync.RefreshReferenceDetailed(r.Context(), r.PathValue("id"), s.logger, s.logReferenceIncrease, s.onReferenceActivated); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReferencePreview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	version, prices, err := s.fullStore.ReferenceVersion(ctx, r.PathValue("id"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	against := r.URL.Query().Get("against")
	if against == "" {
		against = version.PreviousID
		state, err := s.fullStore.ReferenceSource(ctx, version.SourceID)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if state.LatestID == version.ID {
			against = state.PreviousID
		}
	}
	var previous []domain.ReferencePrice
	if against != "" {
		var base domain.ReferenceVersion
		base, previous, err = s.fullStore.ReferenceVersion(ctx, against)
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		if base.SourceID != version.SourceID || base.ID == version.ID {
			writeDomainError(w, "", domain.ErrInvalidConfig, "")
			return
		}
	}
	changes, summary := pricingsync.CompareReferences(previous, prices)
	query := r.URL.Query()
	model := strings.ToLower(strings.TrimSpace(query.Get("model")))
	changed := query.Get("changed") == "true"
	matches := changes[:0]
	for _, row := range changes {
		if (!changed || row.Status != "unchanged") && strings.Contains(strings.ToLower(row.Key.Model), model) {
			matches = append(matches, row)
		}
	}
	risks, err := s.referenceRiskPreview(ctx, version, prices)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	conflicts, err := s.referenceDiscoveryConflicts(ctx, version, prices)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	offset, _ := strconv.Atoi(query.Get("offset"))
	offset = min(max(0, offset), len(matches))
	end := min(offset+50, len(matches))
	writeJSON(w, http.StatusOK, map[string]any{"version": version, "against": against, "summary": summary,
		"entries": matches[offset:end], "total": len(matches), "offset": offset, "selectors": referenceSelectors(prices), "risk": risks, "discovery_conflicts": conflicts})
}

func (s *Server) handleReferenceVerify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Digest      string `json:"digest"`
		Reason      string `json:"reason"`
		EffectiveAt int64  `json:"effective_at,omitempty"`
	}
	if !decodeReferenceBody(w, r, &body) {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	since := time.Now().UTC().Add(-pricingsync.ReferenceMaxAge)
	err := s.fullStore.VerifyReferenceEffective(r.Context(), adminActor(r), r.PathValue("id"), body.Digest, body.Reason, since, body.EffectiveAt)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeReferenceBody(w http.ResponseWriter, r *http.Request, payload any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	return d.Decode(payload) == nil && d.Decode(new(any)) == io.EOF
}
