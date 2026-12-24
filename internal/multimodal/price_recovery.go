package multimodal

import (
	"context"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

func (s *Service) asyncRetailQuote(ctx context.Context, task domain.AsyncTask, usage pricing.Quantities, opts pricing.Options) (pricing.Quote, error) {
	raw, err := s.store.GetHoldRetailSnapshot(ctx, task.RequestID)
	if err != nil {
		return pricing.Quote{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw != "" && raw != "{}" {
		book, err := pricing.DecodeRetailSnapshot(raw)
		if err != nil {
			return pricing.Quote{}, err
		}
		return book.RetailQuote(usage)
	}
	// Only pre-snapshot tasks use the historical compatibility path.
	model, err := s.store.GetModel(ctx, task.ModelID)
	if err != nil {
		return pricing.Quote{}, err
	}
	book, err := pricing.Retail(model)
	if err != nil {
		return pricing.Quote{}, err
	}
	return book.RetailQuoteWithOptions(usage, opts)
}
