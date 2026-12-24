package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ReferencePublicationPrices struct {
	Selector domain.ReferenceSelector
	Rows     []domain.ReferencePrice
	Route    domain.ModelRoute
	Model    domain.Model
	Commerce domain.CommerceSettings
	FX       domain.FXQuote
	Contract ReferenceContractDraft
	At       time.Time
}

type ReferencePublicationCheck func(ReferencePublicationPrices) error

func (s *Store) checkFollowingReference(ctx context.Context, tx *sql.Tx, item domain.ReferencePublication, rows []domain.ReferencePrice, at time.Time, validate ReferencePublicationCheck) error {
	route, err := s.getRouteFrom(ctx, tx, item.TargetID)
	if err != nil {
		return err
	}
	// Hold the retail revision and commerce policy through publication. The
	// catalog version checks have already fenced writes to the selected route.
	if s.driver == DriverPostgres {
		if _, err := tx.ExecContext(ctx, "SELECT 1 FROM settings WHERE key = 'commerce' FOR SHARE"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind("SELECT 1 FROM models WHERE id = ? FOR SHARE"), route.ModelID); err != nil {
			return err
		}
	}
	model, err := s.getModelFrom(ctx, tx, route.ModelID)
	if err != nil {
		return err
	}
	contract, err := s.referenceContractFrom(ctx, tx, route.ProviderID, at.Unix())
	if err != nil {
		return err
	}
	commerce, err := loadCommerce(ctx, tx)
	if err != nil {
		return err
	}
	fx, err := latestFXFrom(ctx, tx)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	return validate(ReferencePublicationPrices{
		Selector: item.Selector, Rows: rows, Route: route, Model: model, Commerce: commerce, FX: fx, Contract: contract, At: at,
	})
}
