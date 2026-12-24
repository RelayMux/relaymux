package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) convertCatalog(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, convert RetailConverter, now time.Time) error {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM models ORDER BY id")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		m, err := s.getModelFrom(ctx, tx, id)
		if err != nil {
			return err
		}
		book, hold, err := convert(m, epoch.RatePPM)
		if err != nil {
			return err
		}
		if !json.Valid([]byte(book)) || hold < 0 || m.RetailRevision == math.MaxInt64 {
			return domain.ErrInvalidConfig
		}
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_retail_versions(batch_id,model_id,source_revision,target_revision,original_model,usd_book) VALUES(?,?,?,?,?,?)"), epoch.BatchID, id, m.RetailRevision, m.RetailRevision+1, string(raw), book); err != nil {
			return err
		}
		stmt := `UPDATE models SET billing_mode='items',input_micro_per_1m=0,output_micro_per_1m=0,cache_read_micro_per_1m=0,cache_write_micro_per_1m=0,
 fixed_micro=0,min_hold_micro=?,retail_spec_json=?,retail_revision=retail_revision+1,updated_at=? WHERE id=? AND retail_revision=?`
		result, err := tx.ExecContext(ctx, s.rebind(stmt), hold, book, s.nowParam(now), id, m.RetailRevision)
		if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
			return err
		}
	}
	return s.convertRoutes(ctx, tx, epoch, now)
}

func (s *Store) convertRoutes(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, now time.Time) error {
	rows, err := tx.QueryContext(ctx, "SELECT id,cost_spec_json FROM model_routes ORDER BY id")
	if err != nil {
		return err
	}
	changes := map[string]string{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		if raw == "" || raw == "{}" {
			continue
		}
		var spec map[string]json.RawMessage
		var terms monthlyTerms
		if json.Unmarshal([]byte(raw), &spec) != nil || json.Unmarshal([]byte(raw), &terms) != nil || !terms.Currency.Valid() {
			rows.Close()
			return domain.ErrInvalidConfig
		}
		if terms.Currency == domain.USD {
			if terms.FixedRate == 0 {
				continue
			}
			delete(spec, "fixed_rate_ppm")
		} else {
			if terms.FixedRate != 0 {
				rows.Close()
				return domain.ErrConflict
			}
			spec["fixed_rate_ppm"], err = json.Marshal(epoch.RatePPM)
			if err != nil {
				rows.Close()
				return err
			}
		}
		data, err := json.Marshal(spec)
		if err != nil {
			rows.Close()
			return err
		}
		changes[id] = string(data)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for id, raw := range changes {
		if _, err := tx.ExecContext(ctx, s.rebind("UPDATE model_routes SET cost_spec_json=?,cost_revision=cost_revision+1,updated_at=? WHERE id=?"), raw, s.nowParam(now), id); err != nil {
			return err
		}
	}
	return nil
}
