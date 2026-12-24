package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

// Only the final sell book is projected. Reference pins, multipliers and
// supplier schedules remain private to the operator.
func (s *Server) publicRetail(ctx context.Context, m domain.Model, currency domain.Currency) (domain.Model, error) {
	if currency != domain.USD {
		return m, nil
	}
	active, err := s.fullStore.ActiveReferencePricePlan(ctx, m.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	if active.ModelRevision != m.RetailRevision {
		return m, domain.ErrConflict
	}
	var plan pricing.ReferencePlan
	if err := json.Unmarshal(active.Content, &plan); err != nil {
		return m, err
	}
	book, err := plan.RetailBook()
	if err != nil {
		return m, err
	}
	raw, err := json.Marshal(book)
	if err != nil {
		return m, err
	}
	m.BillingMode = domain.BillingItems
	m.InputMicroPer1M, m.OutputMicroPer1M, m.CacheReadMicroPer1M, m.CacheWriteMicroPer1M, m.FixedMicro = 0, 0, 0, 0, 0
	m.RetailSpecJSON = string(raw)
	return m, nil
}
