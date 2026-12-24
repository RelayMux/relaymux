package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func (s *Server) handleReferenceContractDraft(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	provider := r.PathValue("id")
	if r.Method == http.MethodGet {
		draft, err := s.fullStore.ReferenceContractDraft(ctx, provider, 0)
		if errors.Is(err, domain.ErrNotFound) {
			if _, err = s.fullStore.GetProvider(ctx, provider, false); err == nil {
				draft.Contract = json.RawMessage(`{"mode":"usd","currency":"USD","multiplier":"1"}`)
			}
		}
		if err != nil {
			writeDomainError(w, "", err, "")
			return
		}
		writeJSON(w, http.StatusOK, draft)
		return
	}
	var draft store.ReferenceContractDraft
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&draft) != nil || dec.Decode(new(any)) != io.EOF || draft.Revision < 0 || draft.EffectiveAt < 0 {
		writeDomainError(w, "", domain.ErrInvalidConfig, "")
		return
	}
	contract, err := pricing.DecodeReferenceContract(string(draft.Contract))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	now := time.Now().UTC()
	draft.EffectiveAt = max(now.Unix(), draft.EffectiveAt)
	if err := contract.ValidateDraft(time.Unix(draft.EffectiveAt, 0).UTC()); err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	draft, err = s.fullStore.SaveReferenceContractDraft(ctx, adminActor(r), provider, draft)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeJSON(w, http.StatusOK, draft)
}
