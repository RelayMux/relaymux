package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Server) handleDataLedgerV2(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	requestID := newRequestID()
	ac, err := s.auth.AuthenticateAPIKey(ctx, r)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	limit := 50
	if r.URL.Query().Has("limit") {
		limit, err = strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit < 1 || limit > 200 {
			writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrInvalidConfig, requestID)
			return
		}
	}
	epoch, err := s.fullStore.LedgerCurrency(ctx)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	rows, err := s.fullStore.ListLedgerEntries(ctx, ac.User.ID, limit)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
		return
	}
	type item struct {
		ID           string        `json:"id"`
		Generation   int64         `json:"generation,string"`
		Type         string        `json:"event_type"`
		CreatedAt    time.Time     `json:"created_at"`
		Delta        explicitMoney `json:"delta"`
		BalanceAfter explicitMoney `json:"balance_after"`
	}
	entries := make([]item, 0, len(rows))
	for _, row := range rows {
		currency, err := epoch.EventCurrency(row.LedgerGeneration)
		if err != nil {
			writeDomainError(w, domain.ProtocolOpenAIChat, err, requestID)
			return
		}
		entries = append(entries, item{ID: row.ID, Generation: row.LedgerGeneration, Type: row.EventType,
			CreatedAt: row.CreatedAt, Delta: explicitMoney{row.DeltaMicro, currency}, BalanceAfter: explicitMoney{row.BalanceAfterMicro, currency}})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-RelayMux-Request-Id", requestID)
	writeJSON(w, http.StatusOK, map[string]any{"ledger": epoch, "entries": entries})
}
