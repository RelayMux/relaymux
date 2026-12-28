package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/RelayMux/relaymux/internal/domain"
)

type LedgerCurrency struct {
	OpenedAt   int64           `json:"opened_at,omitempty"`
	Generation int64           `json:"generation,string"`
	Currency   domain.Currency `json:"currency"`
	BatchID    string          `json:"batch_id,omitempty"`
	RatePPM    int64           `json:"rate_ppm,string,omitempty"`
	RateSource string          `json:"rate_source,omitempty"`
}

func (l LedgerCurrency) EventCurrency(generation int64) (domain.Currency, error) {
	if generation == l.Generation {
		return l.Currency, nil
	}
	if generation == 1 && l.Generation == 2 && l.BatchID != "" {
		return domain.CNY, nil
	}
	return "", fmt.Errorf("%w: unknown ledger generation", domain.ErrConflict)
}

func (s *Store) LedgerCurrency(ctx context.Context) (LedgerCurrency, error) {
	return readHotConfig(ctx, s.hot, hotLedgerCurrency, hotKey{}, nil, func() (LedgerCurrency, error) {
		return s.ledgerCurrencyFrom(ctx, s.db)
	})
}

func (s *Store) ledgerCurrencyFrom(ctx context.Context, db rowReader) (LedgerCurrency, error) {
	var out LedgerCurrency
	var currency, source domain.Currency
	var data string
	var revision int64
	q := `SELECT m.generation, COALESCE(e.currency,''), COALESCE(e.batch_id,''),
		COALESCE(e.rate_ppm,0), COALESCE(e.rate_source,''),COALESCE(e.opened_at,0), COALESCE(first_epoch.currency,''), COALESCE(c.value_json,''), COALESCE(c.revision,0) FROM ledger_maintenance m
 LEFT JOIN settings c ON c.key='commerce' LEFT JOIN ledger_currency_epochs first_epoch ON first_epoch.generation=1
		LEFT JOIN ledger_currency_epochs e ON e.generation=m.generation WHERE m.id=1`
	if err := db.QueryRowContext(ctx, q).Scan(&out.Generation, &currency, &out.BatchID, &out.RatePPM, &out.RateSource, &out.OpenedAt, &source, &data, &revision); err != nil {
		return out, err
	}
	if data == "" && out.Generation == 1 && currency == "" {
		return out, nil
	}
	cfg, err := decodeCommerce(data, revision)
	if err != nil {
		return out, err
	}
	out.Currency = cfg.BaseCurrency
	if out.Generation == 1 && currency == "" {
		return out, nil
	}
	if currency != out.Currency || !currency.Valid() || out.Generation > 2 {
		return out, fmt.Errorf("%w: inconsistent ledger currency and generation", domain.ErrConflict)
	}
	if out.Generation == 2 && source != domain.CNY {
		return out, domain.ErrConflict
	}
	return out, nil
}

type ledgerExpectationKey struct{}

func WithLedgerExpectation(ctx context.Context, generation int64, currency domain.Currency) context.Context {
	return context.WithValue(ctx, ledgerExpectationKey{}, LedgerCurrency{Generation: generation, Currency: currency})
}

func (s *Store) checkLedgerExpectation(ctx context.Context, db rowReader) error {
	expected, ok := ctx.Value(ledgerExpectationKey{}).(LedgerCurrency)
	if !ok {
		return nil
	}
	actual, err := s.ledgerCurrencyFrom(ctx, db)
	if err != nil {
		return err
	}
	if expected.Generation == 0 && actual.Generation == 1 {
		return nil
	}
	if expected.Generation != actual.Generation || expected.Currency != actual.Currency {
		return fmt.Errorf("%w: ledger currency or generation changed, refresh before retrying", domain.ErrConflict)
	}
	return nil
}

func (s *Store) beginLedgerWrite(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}
