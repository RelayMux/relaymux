package api

import (
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func computeBillingPeriod(r *http.Request) string {
	if period := r.URL.Query().Get("period"); period != "" {
		return period
	}
	return time.Now().UTC().Format("2006-01")
}

func (s *Server) handleAdminComputeBilling(w http.ResponseWriter, r *http.Request) {
	out, err := s.compute.ComputeBillingOverview(r.Context(), computeBillingPeriod(r))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminConnectionBilling(w http.ResponseWriter, r *http.Request) {
	s.writeConnectionBilling(w, r, computeBillingPeriod(r), false)
}

func (s *Server) handleAdminSyncConnectionBilling(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Period string `json:"period"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeProtocolError(w, "", http.StatusBadRequest, "invalid_request", "invalid compute billing payload", "")
		return
	}
	if body.Period == "" {
		body.Period = computeBillingPeriod(r)
	}
	if err := s.compute.SyncComputeBilling(r.Context(), adminActor(r), r.PathValue("id"), body.Period); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	s.writeConnectionBilling(w, r, body.Period, true)
}

func (s *Server) writeConnectionBilling(w http.ResponseWriter, r *http.Request, period string, syncing bool) {
	conns, err := s.fullStore.ListComputeConnections(r.Context())
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	id := r.PathValue("id")
	var target *domain.ComputeConnection
	for i := range conns {
		if conns[i].ID == id {
			target = &conns[i]
			break
		}
	}
	if target == nil {
		writeDomainError(w, "", domain.ErrNotFound, "")
		return
	}
	snapshots, err := s.compute.ComputeBillingConnections(r.Context(), period, conns)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	bill, ok := snapshots[id]
	if !ok {
		writeDomainError(w, "", domain.ErrUnsupportedAction, "")
		return
	}
	count := 0
	for _, other := range snapshots {
		if bill.BillingAccountID != "" && bill.BillingAccountID == other.BillingAccountID && bill.Driver == other.Driver {
			count++
		}
	}
	status := http.StatusOK
	payload := map[string]any{"snapshot": bill, "account_connection_count": count}
	if syncing && bill.SyncState == domain.BillingFailed {
		status = http.StatusBadGateway
		payload["error"] = map[string]string{"code": "compute_billing_sync_failed", "message": bill.LastError}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, payload)
}
