package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

type LedgerPreflight struct {
	BaseCurrency domain.Currency                 `json:"base_currency"`
	RatePPM      int64                           `json:"rate_ppm,string"`
	RateSource   string                          `json:"rate_source"`
	Disposition  string                          `json:"disposition"`
	SourceDigest string                          `json:"source_digest"`
	Checks       map[string]int64                `json:"checks"`
	Totals       map[string]LedgerPreflightTotal `json:"totals"`
}

type LedgerPreflightTotal struct {
	Count     int64  `json:"count"`
	CNYMicro  string `json:"cny_micro"`
	USDMicro  string `json:"usd_micro"`
	Remainder string `json:"remainder_numerator"`
}

// ReadLedgerPreflight opens only a read-only connection and never runs schema
// migrations. It can inspect an existing local copy before a cutover attempt.
func ReadLedgerPreflight(ctx context.Context, driver Driver, dsn string, rate int64, source string) (LedgerPreflight, error) {
	driver, err := ParseDriver(string(driver))
	if err != nil {
		return LedgerPreflight{}, err
	}
	if strings.TrimSpace(dsn) == "" || dsn == ":memory:" || rate < domain.FXMinPPM || rate > domain.FXMaxPPM ||
		strings.TrimSpace(source) == "" || len(source) > 128 {
		return LedgerPreflight{}, fmt.Errorf("%w: database, approved R0 and source required", domain.ErrInvalidConfig)
	}
	db, err := openReadOnlyLedger(driver, dsn)
	if err != nil {
		return LedgerPreflight{}, err
	}
	defer db.Close()
	st := &Store{db: db, driver: driver}
	return st.ledgerPreflight(ctx, rate, source)
}

func openReadOnlyLedger(driver Driver, dsn string) (*sql.DB, error) {
	if driver == DriverPostgres {
		config, err := pgx.ParseConfig(dsn)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid PostgreSQL preflight connection", domain.ErrInvalidConfig)
		}
		config.RuntimeParams["default_transaction_read_only"] = "on"
		return stdlib.OpenDB(*config), nil
	}
	path, err := filepath.Abs(dsn)
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)"}
	return sql.Open("sqlite", u.String())
}

type ledgerPreflightCheck struct{ name, query string }

var ledgerPreflightChecks = []ledgerPreflightCheck{
	{"held_wallets", `SELECT COUNT(*) FROM users WHERE held_micro <> 0`},
	{"held_keys", `SELECT COUNT(*) FROM api_keys WHERE held_micro <> 0`},
	{"held_windows", `SELECT COUNT(*) FROM subscription_window_usage WHERE held_micro <> 0`},
	{"active_holds", `SELECT COUNT(*) FROM holds WHERE status = 'held'`},
	{"pending_usage", `SELECT COUNT(*) FROM holds WHERE pending_usage_json IS NOT NULL AND pending_usage_json <> ''`},
	{"pending_attempts", `SELECT COUNT(*) FROM supplier_attempts WHERE status = 'pending'`},
	{"unknown_attempts", `SELECT COUNT(*) FROM supplier_attempts WHERE status = 'unknown'`},
	{"active_tasks", `SELECT COUNT(*) FROM async_tasks WHERE status IN ('queued','submitting','in_progress')`},
	{"ledger_entries", `SELECT COUNT(*) FROM ledger_entries`},
	{"usage_records", `SELECT COUNT(*) FROM usage_records`},
	{"payment_orders", `SELECT COUNT(*) FROM payment_orders`},
	{"incorrect_source_generation", `SELECT (SELECT COUNT(*) FROM ledger_entries WHERE ledger_generation<>1)+(SELECT COUNT(*) FROM usage_records WHERE ledger_generation<>1)+(SELECT COUNT(*) FROM holds WHERE ledger_generation<>1)+(SELECT COUNT(*) FROM supplier_attempts WHERE ledger_generation<>1)+(SELECT COUNT(*) FROM redeem_batches WHERE ledger_generation<>1)`},
	{"non_cny_orders", `SELECT COUNT(*) FROM payment_orders WHERE currency <> 'CNY'`},
	{"wallet_and_debt", `SELECT COUNT(*) FROM users u JOIN user_debts d ON d.user_id = u.id WHERE u.balance_micro > 0 AND d.debt_micro > 0`},
	{"plans", `SELECT COUNT(*) FROM subscription_plans`},
	{"subscriptions", `SELECT COUNT(*) FROM user_subscriptions WHERE status IN ('active','scheduled')`},
	{"unused_codes", `SELECT COUNT(*) FROM redeem_codes WHERE status = 'unused'`},
	{"keys_with_budget", `SELECT COUNT(*) FROM api_keys WHERE budget_micro IS NOT NULL OR spent_micro > 0`},
	{"custom_retail", `SELECT COUNT(*) FROM models WHERE billing_mode = 'items'`},
	{"redeem_batches", `SELECT COUNT(*) FROM redeem_batches`},
}

type ledgerPreflightAmount struct {
	name  string
	query string
	up    bool
}

var ledgerPreflightAmounts = []ledgerPreflightAmount{
	{"wallet", `SELECT id, balance_micro FROM users ORDER BY id`, true},
	{"debt", `SELECT user_id, debt_micro FROM user_debts ORDER BY user_id`, false},
	{"unused_wallet_code", `SELECT c.code_hash,b.amount_micro FROM redeem_codes c JOIN redeem_batches b ON c.batch_id=b.id WHERE c.status='unused' AND b.kind='wallet' ORDER BY c.code_hash`, true},
	{"pending_topup", `SELECT id, amount_micro FROM payment_orders WHERE status = 'pending' AND currency = 'CNY' AND kind = 'topup' ORDER BY id`, true},
	{"key_budget", `SELECT id, budget_micro FROM api_keys WHERE budget_micro IS NOT NULL ORDER BY id`, false},
}

func (s *Store) ledgerPreflight(ctx context.Context, rate int64, source string) (LedgerPreflight, error) {
	var report LedgerPreflight
	err := s.withReadSnapshot(ctx, func(db sqlQueryer) error {
		var err error
		report, err = s.preflightSnapshot(ctx, db, rate, source)
		return err
	})
	return report, err
}

func (s *Store) preflightSnapshot(ctx context.Context, db sqlQueryer, rate int64, source string) (LedgerPreflight, error) {
	report := LedgerPreflight{RatePPM: rate, RateSource: source, Disposition: "inventory_only", Checks: map[string]int64{}, Totals: map[string]LedgerPreflightTotal{}}
	err := func() error {
		cfg, err := loadCommerce(ctx, db)
		if err != nil {
			return err
		}
		report.BaseCurrency = cfg.BaseCurrency
		for _, item := range ledgerPreflightChecks {
			var count int64
			if err := db.QueryRowContext(ctx, item.query).Scan(&count); err != nil {
				return fmt.Errorf("preflight %s: %w", item.name, err)
			}
			report.Checks[item.name] = count
		}
		hash := sha256.New()
		encode := json.NewEncoder(hash)
		for _, item := range ledgerPreflightAmounts {
			totals, err := ledgerAmountTotals(ctx, db, item, report.BaseCurrency, rate, encode)
			if err != nil {
				return fmt.Errorf("preflight %s: %w", item.name, err)
			}
			report.Totals[item.name] = totals
		}
		if cfg.BaseCurrency == domain.CNY {
			if err := previewKeyAllowances(ctx, db, rate, &report); err != nil {
				return err
			}
		}
		switch {
		case cfg.BaseCurrency == domain.USD:
			report.Disposition = "already_usd"
		case cfg.BaseCurrency == "" && report.Totals["wallet"].Count == 0 && report.Checks["ledger_entries"] == 0 && report.Checks["payment_orders"] == 0 && report.Checks["plans"] == 0 && report.Checks["redeem_batches"] == 0 && report.Checks["usage_records"] == 0:
			report.Disposition = "empty_installation"
		case cfg.BaseCurrency != domain.CNY:
			report.Disposition = "unclassified_currency"
		case report.Checks["non_cny_orders"] > 0 || report.Checks["incorrect_source_generation"] > 0:
			report.Disposition = "mixed_currency"
		case report.Checks["wallet_and_debt"] > 0:
			report.Disposition = "wallet_and_debt_review"
		default:
			for _, check := range []string{"held_wallets", "held_keys", "held_windows", "active_holds", "pending_usage", "pending_attempts", "active_tasks"} {
				if report.Checks[check] > 0 {
					report.Disposition = "drain_required"
					break
				}
			}
		}
		if err := encode.Encode(report); err != nil {
			return err
		}
		if err := ledgerManifest(ctx, db, encode); err != nil {
			return err
		}
		report.SourceDigest = hex.EncodeToString(hash.Sum(nil))
		return nil
	}()
	return report, err
}

func ledgerAmountTotals(ctx context.Context, db sqlQueryer, item ledgerPreflightAmount, currency domain.Currency, rate int64, digest *json.Encoder) (LedgerPreflightTotal, error) {
	var total LedgerPreflightTotal
	rows, err := db.QueryContext(ctx, item.query)
	if err != nil {
		return total, err
	}
	defer rows.Close()
	cny, usd, remainder := new(big.Int), new(big.Int), new(big.Int)
	for rows.Next() {
		var id string
		var value int64
		if err := rows.Scan(&id, &value); err != nil {
			return total, err
		}
		total.Count++
		if err := digest.Encode([]any{item.name, id, value}); err != nil {
			return total, err
		}
		if currency != domain.CNY {
			continue
		}
		target, rem, err := convertLedgerMicro(value, rate, item.up)
		if err != nil {
			return total, err
		}
		cny.Add(cny, big.NewInt(value))
		usd.Add(usd, big.NewInt(target))
		remainder.Add(remainder, big.NewInt(rem))
	}
	if currency == domain.CNY {
		total.CNYMicro, total.USDMicro, total.Remainder = cny.String(), usd.String(), remainder.String()
	}
	return total, rows.Err()
}

func convertLedgerMicro(value, rate int64, up bool) (int64, int64, error) {
	if value < 0 || rate <= 0 {
		return 0, 0, domain.ErrInvalidConfig
	}
	num := new(big.Int).Mul(big.NewInt(value), big.NewInt(domain.FXScale))
	remainder := new(big.Int)
	num.QuoRem(num, big.NewInt(rate), remainder)
	rem := remainder.Int64()
	if up && rem != 0 {
		num.Add(num, big.NewInt(1))
		rem -= rate
	}
	if !num.IsInt64() {
		return 0, 0, domain.ErrInvalidConfig
	}
	return num.Int64(), rem, nil
}
