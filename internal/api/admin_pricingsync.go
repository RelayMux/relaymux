package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricingsync"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Server) handleAdminPricingSyncPreview(w http.ResponseWriter, r *http.Request) {
	var override *pricingsync.SyncConfig
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "unreadable preview payload", "")
		return
	}
	if len(strings.TrimSpace(string(rawBody))) > 0 {
		var cfg pricingsync.SyncConfig
		dec := json.NewDecoder(strings.NewReader(string(rawBody)))
		dec.DisallowUnknownFields()
		if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid pricing sync config payload", "")
			return
		}
		override = &cfg
	}
	res, err := s.pricingsync.Preview(r.Context(), r.PathValue("id"), override)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminPricingSyncApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm bool                    `json:"confirm"`
		Config  *pricingsync.SyncConfig `json:"config,omitempty"`
		Updates []struct {
			RouteID      string `json:"route_id"`
			CostRevision int64  `json:"cost_revision"`
			CostSpecJSON string `json:"cost_spec_json"`
		} `json:"updates"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid pricing sync apply payload", "")
		return
	}
	if !body.Confirm || len(body.Updates) == 0 {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "explicit confirm=true and non-empty updates are required", "")
		return
	}

	ctx := r.Context()
	providerID := strings.TrimSpace(r.PathValue("id"))
	prov, err := s.fullStore.GetProvider(ctx, providerID, false)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}

	var syncCfg pricingsync.SyncConfig
	if strings.TrimSpace(prov.PricingSyncJSON) != "" && prov.PricingSyncJSON != "{}" {
		_ = json.Unmarshal([]byte(prov.PricingSyncJSON), &syncCfg)
	}
	if body.Config != nil {
		syncCfg = *body.Config
	}
	locked := map[string]bool{}
	for _, id := range syncCfg.LockedRoutes {
		locked[strings.TrimSpace(id)] = true
	}

	seen := map[string]bool{}
	patches := make([]store.RouteCostPatch, 0, len(body.Updates))
	for _, upd := range body.Updates {
		routeID := strings.TrimSpace(upd.RouteID)
		if routeID == "" || seen[routeID] || strings.TrimSpace(upd.CostSpecJSON) == "" || upd.CostSpecJSON == "{}" {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "each update needs a unique route_id and complete cost_spec_json", "")
			return
		}
		seen[routeID] = true
		if locked[routeID] {
			writeProtocolError(w, "", http.StatusConflict, "route_locked", fmt.Sprintf("route %s is locked against pricing sync", routeID), "")
			return
		}
		route, err := s.fullStore.GetRoute(ctx, routeID)
		if err != nil {
			priceError(w, err)
			return
		}
		if route.ProviderID != providerID {
			writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "route does not belong to provider", "")
			return
		}
		if route.CostRevision != upd.CostRevision {
			writeDomainError(w, "", domain.ErrConflict, "")
			return
		}
		model, err := s.fullStore.GetModel(ctx, route.ModelID)
		if err != nil {
			priceError(w, err)
			return
		}
		pc, err := s.prices(ctx, model)
		if err != nil {
			priceError(w, err)
			return
		}
		candidate := route
		candidate.CostSpecJSON = upd.CostSpecJSON
		if err := pc.ValidateRoute(candidate, false); err != nil {
			priceError(w, err)
			return
		}
		patches = append(patches, store.RouteCostPatch{
			RouteID:      route.ID,
			CostRevision: upd.CostRevision,
			CostSpecJSON: upd.CostSpecJSON,
		})
	}

	now := time.Now().UTC()
	syncCfg.LastAppliedAt = &now
	syncJSON := prov.PricingSyncJSON
	if raw, err := json.Marshal(syncCfg); err == nil {
		syncJSON = string(raw)
	}

	applied, err := s.fullStore.ApplySyncedRoutes(ctx, adminActor(r), providerID, patches, syncJSON)
	if err != nil {
		priceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider_id":   providerID,
		"applied_count": applied,
		"applied_at":    now,
	})
}
