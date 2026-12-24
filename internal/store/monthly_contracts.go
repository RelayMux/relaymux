package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type monthlyTerms struct {
	Currency  domain.Currency `json:"currency"`
	Amount    int64           `json:"monthly_fee_micro"`
	FixedRate int64           `json:"fixed_rate_ppm"`
}

func (s *Store) syncMonthlyContract(ctx context.Context, tx *sql.Tx, route domain.ModelRoute, at time.Time) error {
	var terms monthlyTerms
	if err := json.Unmarshal([]byte(route.CostSpecJSON), &terms); err != nil {
		return domain.ErrInvalidConfig
	}
	if len(route.MonthlyContractID) > 128 || terms.Amount <= 0 && route.MonthlyContractID != "" {
		return domain.ErrInvalidConfig
	}
	key := "route:" + route.ID
	if route.MonthlyContractID != "" {
		key = "shared:" + route.MonthlyContractID
	}
	var current, currentKey string
	var previous monthlyTerms
	q := s.rebind(`SELECT p.id, p.contract_id, p.currency, p.amount_micro,
		CASE WHEN p.rate_source='fixed' THEN p.rate_ppm ELSE 0 END
		FROM monthly_contract_routes r JOIN monthly_contract_periods p ON p.id=r.period_id WHERE r.route_id=?`)
	err := tx.QueryRowContext(ctx, q, route.ID).Scan(&current, &currentKey, &previous.Currency, &previous.Amount, &previous.FixedRate)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if current != "" && route.Enabled && currentKey == key && previous == terms {
		return nil
	}
	if current != "" {
		if _, err := tx.ExecContext(ctx, s.rebind("DELETE FROM monthly_contract_routes WHERE route_id=?"), route.ID); err != nil {
			return err
		}
		if err := s.closeUnusedMonthlyContracts(ctx, tx, at); err != nil {
			return err
		}
	}
	if !route.Enabled || terms.Amount == 0 {
		return nil
	}
	if !terms.Currency.Valid() || terms.Amount < 0 {
		return domain.ErrInvalidConfig
	}
	// One supplier may have multiple independent contracts. Only routes
	// explicitly sharing a contract ID can share an invoice.
	if _, err := tx.ExecContext(ctx, s.rebind("UPDATE providers SET name=name WHERE id=?"), route.ProviderID); err != nil {
		return err
	}
	var period string
	var live monthlyTerms
	q = s.rebind(`SELECT id,currency,amount_micro,CASE WHEN rate_source='fixed' THEN rate_ppm ELSE 0 END
		FROM monthly_contract_periods WHERE provider_id=? AND contract_id=? AND ends_at=0`)
	err = tx.QueryRowContext(ctx, q, route.ProviderID, key).Scan(&period, &live.Currency, &live.Amount, &live.FixedRate)
	if errors.Is(err, sql.ErrNoRows) {
		period, err = s.openMonthlyPeriod(ctx, tx, route.ProviderID, key, terms, at)
	} else if err == nil && live != terms {
		return fmt.Errorf("%w: shared monthly contract has different terms", domain.ErrConflict)
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind("INSERT INTO monthly_contract_routes(route_id,period_id) VALUES (?,?)"), route.ID, period)
	return err
}

func (s *Store) openMonthlyPeriod(ctx context.Context, tx *sql.Tx, provider, key string, terms monthlyTerms, at time.Time) (string, error) {
	epoch, err := s.ledgerCurrencyFrom(ctx, tx)
	if err != nil || !epoch.Currency.Valid() {
		if err == nil {
			err = domain.ErrInvalidConfig
		}
		return "", err
	}
	amount, rate, source, fxID := terms.Amount, terms.FixedRate, "same_currency", ""
	if terms.Currency != epoch.Currency {
		source = "fixed"
		if rate == 0 {
			fx, err := latestFXFrom(ctx, tx)
			if err != nil {
				return "", err
			}
			if fx.Stale(at) || fx.QuotedAt.After(at) {
				return "", fmt.Errorf("%w: current exchange rate required for monthly contract", domain.ErrInvalidConfig)
			}
			rate, source, fxID = fx.RatePPM, fx.Source, fx.ID
		}
		if rate < domain.FXMinPPM || rate > domain.FXMaxPPM {
			return "", domain.ErrInvalidConfig
		}
		num, den := rate, domain.FXScale
		if terms.Currency == domain.CNY {
			num, den = den, num
		}
		value := new(big.Int).Mul(big.NewInt(terms.Amount), big.NewInt(num))
		value.Add(value, big.NewInt(den-1)).Quo(value, big.NewInt(den))
		if !value.IsInt64() {
			return "", domain.ErrInvalidConfig
		}
		amount = value.Int64()
	} else if rate != 0 {
		return "", domain.ErrInvalidConfig
	}
	id := newID("monthly")
	q := s.rebind(`INSERT INTO monthly_contract_periods
		(id,provider_id,contract_id,revision,starts_at,currency,amount_micro,accounting_currency,accounting_micro,
		rate_ppm,rate_source,fx_id,ledger_generation)
		VALUES (?,?,?,(SELECT COALESCE(MAX(revision),0)+1 FROM monthly_contract_periods WHERE provider_id=? AND contract_id=?),
		?,?,?,?,?,?,?,?,?)`)
	_, err = tx.ExecContext(ctx, q, id, provider, key, provider, key, at.Unix(), terms.Currency, terms.Amount,
		epoch.Currency, amount, rate, source, fxID, epoch.Generation)
	return id, err
}

func (s *Store) closeUnusedMonthlyContracts(ctx context.Context, tx *sql.Tx, at time.Time) error {
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE monthly_contract_periods SET ends_at=CASE WHEN starts_at >= ? THEN starts_at + 1 ELSE ? END
		WHERE ends_at=0 AND NOT EXISTS (SELECT 1 FROM monthly_contract_routes WHERE period_id=monthly_contract_periods.id)`), at.Unix(), at.Unix())
	return err
}

func (s *Store) deleteCatalogWithMonthly(ctx context.Context, query, id string, afterDelete func(context.Context, *sql.Tx, string) error) error {
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, query, id)
	if err := referenceAffected(res, err, domain.ErrNotFound); err != nil {
		return err
	}
	if err := s.closeUnusedMonthlyContracts(ctx, tx, time.Now().UTC()); err != nil {
		return err
	}
	if afterDelete != nil {
		if err := afterDelete(ctx, tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) MonthlyContractRoutes(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT route_id FROM monthly_contract_routes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

type MonthlyCharge struct {
	ProviderID  string
	Currency    domain.Currency
	AmountMicro int64
	At          time.Time
}

// Fixed monthly fees are prepaid for each 30-day term. Reporting puts the
// charge on the start of the term, using the version's original FX snapshot.
func (s *Store) MonthlyCharges(ctx context.Context, since, until time.Time) ([]MonthlyCharge, error) {
	q := s.rebind(`SELECT provider_id,accounting_currency,accounting_micro,starts_at,ends_at
		FROM monthly_contract_periods WHERE starts_at < ? AND (ends_at=0 OR ends_at > ?) ORDER BY starts_at,id`)
	rows, err := s.db.QueryContext(ctx, q, until.Unix()+1, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	const month = 30 * 86400
	charges := []MonthlyCharge{}
	for rows.Next() {
		var charge MonthlyCharge
		var start, end int64
		if err := rows.Scan(&charge.ProviderID, &charge.Currency, &charge.AmountMicro, &start, &end); err != nil {
			return nil, err
		}
		if start < since.Unix() {
			start += (since.Unix() - start + month - 1) / month * month
		}
		for start <= until.Unix() && (end == 0 || start < end) {
			charge.At = time.Unix(start, 0).UTC()
			charges = append(charges, charge)
			start += month
		}
	}
	return charges, rows.Err()
}
