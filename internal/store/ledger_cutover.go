package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type CutoverApproval struct {
	BatchID          string    `json:"batch_id"`
	SourceDigest     string    `json:"source_digest"`
	RatePPM          int64     `json:"rate_ppm,string"`
	RateSource       string    `json:"rate_source"`
	RateAt           time.Time `json:"rate_at"`
	Operator         string    `json:"operator"`
	Reviewer         string    `json:"reviewer"`
	BackupID         string    `json:"backup_id"`
	AllowTinyBudgets bool      `json:"allow_tiny_budgets"`
}

type CutoverReport struct {
	Approval     CutoverApproval `json:"approval"`
	Generation   int64           `json:"generation,string"`
	Source       LedgerPreflight `json:"source"`
	TargetDigest string          `json:"target_digest"`
	VerifiedAt   int64           `json:"verified_at,omitempty"`
}

type RetailConverter func(domain.Model, int64) (string, int64, error)

func (a CutoverApproval) validate() error {
	for _, v := range []string{a.BatchID, a.RateSource, a.Operator, a.Reviewer, a.BackupID} {
		if strings.TrimSpace(v) != v || v == "" || len(v) > 128 {
			return domain.ErrInvalidConfig
		}
	}
	if a.Operator == a.Reviewer || len(a.SourceDigest) != 64 || a.RateAt.IsZero() || a.RateAt.After(time.Now()) || a.RatePPM < domain.FXMinPPM || a.RatePPM > domain.FXMaxPPM {
		return domain.ErrInvalidConfig
	}
	return nil
}

func (s *Store) FrozenLedgerManifest(ctx context.Context, rate int64, source string) (LedgerPreflight, error) {
	var report LedgerPreflight
	err := s.withReadSnapshot(ctx, func(db sqlQueryer) error {
		state, err := readLedgerMaintenance(ctx, db)
		if err != nil {
			return err
		}
		if state.Mode != "frozen" || state.Generation != 1 {
			return domain.ErrLedgerMaintenance
		}
		report, err = s.preflightSnapshot(ctx, db, rate, source)
		return err
	})
	return report, err
}

func (s *Store) cutoverReport(ctx context.Context, db rowReader, batch string) (CutoverReport, error) {
	var report CutoverReport
	var approval, source string
	err := db.QueryRowContext(ctx, s.rebind("SELECT approval,generation,source_report,target_digest,verified_at FROM ledger_cutovers WHERE batch_id=?"), batch).Scan(&approval, &report.Generation, &source, &report.TargetDigest, &report.VerifiedAt)
	if err != nil {
		return report, err
	}
	if err := json.Unmarshal([]byte(approval), &report.Approval); err != nil {
		return report, err
	}
	return report, json.Unmarshal([]byte(source), &report.Source)
}

// Only the transaction holding the maintenance row can make its changes.
// The transient write permission never commits, including on interruption.
func (s *Store) ApplyLedgerCutover(ctx context.Context, a CutoverApproval, convert RetailConverter) (CutoverReport, error) {
	var report CutoverReport
	a.RateAt = a.RateAt.UTC()
	if err := a.validate(); err != nil {
		return report, err
	}
	if convert == nil {
		return report, domain.ErrInvalidConfig
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE ledger_maintenance SET generation=generation WHERE id=1"); err != nil {
		return report, err
	}
	prior, err := s.cutoverReport(ctx, tx, a.BatchID)
	if err == nil {
		if prior.Approval != a {
			return report, domain.ErrConflict
		}
		return prior, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return report, err
	}
	state, err := readLedgerMaintenance(ctx, tx)
	if err != nil {
		return report, err
	}
	if state.Mode != "frozen" || state.Generation != 1 || state.BatchID != a.BatchID {
		return report, domain.ErrLedgerMaintenance
	}
	if err := checkLedgerQuiescent(ctx, tx); err != nil {
		return report, err
	}
	source, err := s.preflightSnapshot(ctx, tx, a.RatePPM, a.RateSource)
	if err != nil {
		return report, err
	}
	if source.SourceDigest != a.SourceDigest || source.Disposition != "inventory_only" || source.Checks["unknown_attempts"] != 0 ||
		source.Checks["key_budget_positive_remainder_below_one_micro"] > 0 && !a.AllowTinyBudgets {
		return report, fmt.Errorf("%w: frozen inventory or approved exceptions differ", domain.ErrConflict)
	}
	report = CutoverReport{Approval: a, Generation: 2, Source: source}
	approval, err := json.Marshal(a)
	if err != nil {
		return report, err
	}
	inventory, err := json.Marshal(source)
	if err != nil {
		return report, err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_cutovers(batch_id,generation,approval,source_report,target_digest) VALUES(?,2,?,?,'')"), a.BatchID, string(approval), string(inventory)); err != nil {
		return report, err
	}
	now := time.Now().UTC()
	epoch := LedgerCurrency{Generation: 2, Currency: domain.USD, BatchID: a.BatchID, RatePPM: a.RatePPM, RateSource: a.RateSource}
	if _, err = tx.ExecContext(ctx, "UPDATE ledger_maintenance SET mode='normal',batch_id='' WHERE id=1"); err != nil {
		return report, err
	}
	if err := s.convertBalances(ctx, tx, epoch, now); err != nil {
		return report, err
	}
	if err := s.convertAllowances(ctx, tx, epoch, now); err != nil {
		return report, err
	}
	plans, err := s.convertPlans(ctx, tx, epoch, now)
	if err != nil {
		return report, err
	}
	if err := s.mapLegacyEntitlements(ctx, tx, epoch, plans); err != nil {
		return report, err
	}
	if err := s.convertCatalog(ctx, tx, epoch, convert, now); err != nil {
		return report, err
	}
	if err := s.switchLedgerCurrency(ctx, tx, epoch, now); err != nil {
		return report, err
	}
	report.TargetDigest, err = targetLedgerDigest(ctx, tx)
	if err != nil {
		return report, err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE ledger_cutovers SET target_digest=? WHERE batch_id=?"), report.TargetDigest, a.BatchID); err != nil {
		return report, err
	}
	if err = s.audit(ctx, tx, domain.Actor{UserID: a.Operator}, "ledger.cutover", a.BatchID, report); err != nil {
		return report, err
	}
	if err = tx.Commit(); err != nil {
		return report, err
	}
	s.invalidateHot(hotCommerce, hotLedgerCurrency, hotModel, hotRoutes, hotFX, hotAuthKey, hotRefPlan, hotProcurementRefs, hotTierTrafficCeilings)
	return report, nil
}

func (s *Store) switchLedgerCurrency(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, now time.Time) error {
	cfg, err := loadCommerce(ctx, tx)
	if err != nil {
		return err
	}
	if cfg.BaseCurrency != domain.CNY {
		return domain.ErrConflict
	}
	cfg.BaseCurrency = domain.USD
	cfg.Revision++
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE settings SET value_json=?,revision=?,updated_at=? WHERE key='commerce'"), string(raw), cfg.Revision, s.nowParam(now)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_currency_epochs(generation,currency,opened_at) VALUES(1,'CNY',?)"), now.Unix()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_currency_epochs(generation,currency,opened_at,batch_id,rate_ppm,rate_source) VALUES(2,'USD',?,?,?,?)"), now.Unix(), epoch.BatchID, epoch.RatePPM, epoch.RateSource); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind("UPDATE ledger_maintenance SET mode='verifying',batch_id=?,generation=2 WHERE id=1"), epoch.BatchID)
	return err
}
