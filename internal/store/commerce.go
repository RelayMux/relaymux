package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadCommerce(ctx context.Context, db rowReader) (domain.CommerceSettings, error) {
	var cfg domain.CommerceSettings
	var data string
	var revision int64
	err := db.QueryRowContext(ctx, "SELECT value_json, revision FROM settings WHERE key = 'commerce'").Scan(&data, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	return decodeCommerce(data, revision)
}

func decodeCommerce(data string, revision int64) (domain.CommerceSettings, error) {
	var cfg domain.CommerceSettings
	if err := json.Unmarshal([]byte(data), &cfg); err != nil {
		return cfg, fmt.Errorf("decode commerce settings: %w", err)
	}
	cfg.Revision = revision
	return cfg, cfg.Validate()
}

func (s *Store) CommerceSettings(ctx context.Context) (domain.CommerceSettings, error) {
	return readHotConfig(ctx, s.hot, hotCommerce, hotKey{}, nil, func() (domain.CommerceSettings, error) {
		return loadCommerce(ctx, s.db)
	})
}

// SaveCommerceSettings applies an optimistic revision and the audit record in one transaction.
// The first explicit selection labels existing M1 balances without converting them.
func (s *Store) SaveCommerceSettings(ctx context.Context, a domain.Actor, cfg domain.CommerceSettings) (domain.CommerceSettings, error) {
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return cfg, err
	}
	defer tx.Rollback()
	old, err := loadCommerce(ctx, tx)
	if err != nil {
		return cfg, err
	}
	if old.Revision != cfg.Revision {
		return cfg, domain.ErrConflict
	}
	if old.Revision > 0 && cfg.BaseCurrency != old.BaseCurrency {
		// Serialize a denomination change with the first ledger write on PostgreSQL.
		if s.driver == DriverPostgres {
			if _, err = tx.ExecContext(ctx, "LOCK TABLE ledger_entries, users, payment_orders IN SHARE ROW EXCLUSIVE MODE"); err != nil {
				return cfg, err
			}
		}
		var locked bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_entries)
   OR EXISTS(SELECT 1 FROM users WHERE balance_micro <> 0 OR held_micro <> 0)
   OR EXISTS(SELECT 1 FROM payment_orders)`).Scan(&locked)
		if err != nil {
			return cfg, err
		}
		if locked {
			return cfg, fmt.Errorf("%w: ledger denomination is locked", domain.ErrConflict)
		}
	}
	cfg.Revision++
	data, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	result, err := tx.ExecContext(ctx, s.rebind(`
   INSERT INTO settings (key,value_json,revision,updated_by,updated_at) VALUES ('commerce',?,?,?,?)
   ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,revision=excluded.revision,
    updated_by=excluded.updated_by,updated_at=excluded.updated_at WHERE settings.revision=?`),
		string(data), cfg.Revision, a.UserID, s.nowParam(time.Now()), old.Revision)
	if err != nil {
		return cfg, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return cfg, err
	}
	if n != 1 {
		return cfg, domain.ErrConflict
	}
	if err = s.audit(ctx, tx, a, "settings.update", "commerce", map[string]domain.CommerceSettings{"before": old, "after": cfg}); err != nil {
		return cfg, err
	}
	err = tx.Commit()
	if err == nil {
		s.invalidateHot(hotCommerce, hotLedgerCurrency)
	}
	return cfg, err
}

func (s *Store) audit(ctx context.Context, tx *sql.Tx, a domain.Actor, action, target string, detail any) error {
	if a.UserID == "" {
		return fmt.Errorf("%w: audit actor required", domain.ErrInvalidConfig)
	}
	data, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`
  INSERT INTO admin_audit_logs(id,actor_user_id,action,target,detail_json,ip,created_at)
  VALUES(?,?,?,?,?,?,?)`), newID("aud"), a.UserID, action, target, string(data), a.IP, s.nowParam(time.Now()))
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, limit int) ([]domain.AuditEntry, error) {
	if limit < 1 || limit > 200 {
		return nil, domain.ErrInvalidConfig
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
  SELECT id,actor_user_id,action,target,detail_json,ip,created_at FROM admin_audit_logs
  ORDER BY created_at DESC,id DESC LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []domain.AuditEntry{}
	for rows.Next() {
		var e domain.AuditEntry
		var created any
		var data string
		if err = rows.Scan(&e.ID, &e.ActorID, &e.Action, &e.Target, &data, &e.IP, &created); err != nil {
			return nil, err
		}
		e.CreatedAt = parseSQLTime(created)
		e.Detail = json.RawMessage(data)
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s *Store) RecordFX(ctx context.Context, a domain.Actor, q domain.FXQuote) (domain.FXQuote, error) {
	if err := q.Validate(); err != nil {
		return q, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return q, err
	}
	defer tx.Rollback()
	q.ID = newID("fx")
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO fx_rates(id,pair,rate_ppm,source,quoted_at,fetched_at)
  VALUES(?,'USD/CNY',?,?,?,?)`), q.ID, q.RatePPM, q.Source, s.nowParam(q.QuotedAt), s.nowParam(q.FetchedAt))
	if err != nil {
		return q, err
	}
	if err = s.audit(ctx, tx, a, "fx.sync", "USD/CNY", q); err != nil {
		return q, err
	}
	err = tx.Commit()
	if err == nil {
		// The current exchange quote and base-currency settings form the pricing inputs.
		s.invalidateHot(hotFX, hotCommerce, hotLedgerCurrency)
	}
	return q, err
}

type cachedFX struct {
	found bool
	quote domain.FXQuote
}

func (s *Store) LatestFX(ctx context.Context) (domain.FXQuote, error) {
	hit, err := readHotConfig(ctx, s.hot, hotFX, hotKey{}, nil, func() (cachedFX, error) {
		q, err := s.latestFX(ctx)
		if errors.Is(err, domain.ErrNotFound) {
			return cachedFX{found: false}, nil
		}
		if err != nil {
			return cachedFX{}, err
		}
		return cachedFX{found: true, quote: q}, nil
	})
	if err != nil {
		return domain.FXQuote{}, err
	}
	if !hit.found {
		return domain.FXQuote{}, domain.ErrNotFound
	}
	return hit.quote, nil
}

func (s *Store) latestFX(ctx context.Context) (domain.FXQuote, error) {
	return latestFXFrom(ctx, s.db)
}

func latestFXFrom(ctx context.Context, db rowReader) (domain.FXQuote, error) {
	var q domain.FXQuote
	var quoted, fetched any
	err := db.QueryRowContext(ctx, `SELECT id,rate_ppm,source,quoted_at,fetched_at FROM fx_rates
  WHERE pair='USD/CNY' ORDER BY quoted_at DESC, fetched_at DESC,id DESC LIMIT 1`).Scan(&q.ID, &q.RatePPM, &q.Source, &quoted, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return q, domain.ErrNotFound
	}
	if err != nil {
		return q, err
	}
	q.QuotedAt = parseSQLTime(quoted)
	q.FetchedAt = parseSQLTime(fetched)
	return q, q.Validate()
}
