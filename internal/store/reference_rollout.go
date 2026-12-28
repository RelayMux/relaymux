package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type RolloutApproval struct {
	ID          string         `json:"id"`
	Mode        string         `json:"mode"`
	PilotID     string         `json:"pilot_id,omitempty"`
	Operator    string         `json:"operator"`
	Reviewer    string         `json:"reviewer"`
	Observation string         `json:"observation"`
	Models      []RolloutModel `json:"models"`
}

type RolloutModel struct {
	ModelID  string `json:"model_id"`
	Revision int64  `json:"revision"`
	Previous int64  `json:"previous_revision"`
	Digest   string `json:"proposal_digest"`
}

type rolloutRoute struct {
	RouteRevision    int64  `json:"route_revision"`
	ContractRevision int64  `json:"contract_revision"`
	Reference        string `json:"reference"`
}

func (s *Store) PublishReferenceRollout(ctx context.Context, a RolloutApproval) error {
	if a.ID == "" || a.Operator == "" || a.Reviewer == "" || a.Operator == a.Reviewer || a.Observation == "" || len(a.Models) == 0 ||
		(a.Mode != "pilot" && a.Mode != "batch") || a.Mode == "pilot" && len(a.Models) != 1 || a.Mode == "batch" && a.PilotID == "" {
		return domain.ErrInvalidConfig
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE ledger_maintenance SET generation=generation WHERE id=1"); err != nil {
		return err
	}
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return err
	}
	epoch, err := s.ledgerCurrencyFrom(ctx, tx)
	if err != nil {
		return err
	}
	if epoch.Currency != domain.USD {
		return domain.ErrConflict
	}
	var previous string
	err = tx.QueryRowContext(ctx, s.rebind("SELECT approval FROM reference_rollouts WHERE id=?"), a.ID).Scan(&previous)
	if err == nil {
		if previous != string(raw) {
			return domain.ErrConflict
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var paused bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM reference_rollouts WHERE state='paused')").Scan(&paused); err != nil {
		return err
	}
	if paused {
		return domain.ErrConflict
	}
	if a.Mode == "batch" {
		var ok bool
		if err := tx.QueryRowContext(ctx, s.rebind("SELECT EXISTS(SELECT 1 FROM reference_rollouts WHERE id=? AND mode='pilot' AND state='confirmed')"), a.PilotID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return domain.ErrConflict
		}
		var pilot string
		if err := tx.QueryRowContext(ctx, s.rebind("SELECT model_id FROM reference_rollout_models WHERE rollout_id=?"), a.PilotID).Scan(&pilot); err != nil {
			return err
		}
		for _, item := range a.Models {
			if item.ModelID == pilot {
				return domain.ErrConflict
			}
		}
	}
	now := time.Now().UTC().Unix()
	if _, err := tx.ExecContext(ctx, s.rebind("INSERT INTO reference_rollouts(id,mode,approval,created_at,state) VALUES(?,?,?,?,'observing')"), a.ID, a.Mode, string(raw), now); err != nil {
		return err
	}
	items := append([]RolloutModel(nil), a.Models...)
	sort.Slice(items, func(i, j int) bool { return items[i].ModelID < items[j].ModelID })
	for _, item := range items {
		if err := s.checkRolloutModel(ctx, tx, item, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind("INSERT INTO reference_rollout_models(rollout_id,model_id,revision,previous_revision) VALUES(?,?,?,?)"), a.ID, item.ModelID, item.Revision, item.Previous); err != nil {
			return err
		}
		if err := s.switchReferencePlan(ctx, tx, item.ModelID, item.Revision); err != nil {
			return err
		}
	}
	if err := s.audit(ctx, tx, domain.Actor{UserID: a.Operator}, "reference_plan.rollout", a.ID, a); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotRefPlan)
	return nil
}

func (s *Store) checkRolloutModel(ctx context.Context, tx *sql.Tx, item RolloutModel, now int64) error {
	if item.ModelID == "" || item.Revision <= 0 || item.Revision == item.Previous {
		return domain.ErrInvalidConfig
	}
	if err := s.checkReferencePlanRevision(ctx, tx, item.ModelID, item.Previous); err != nil {
		return err
	}
	query := s.rebind("SELECT " + referencePlanColumns + " FROM reference_price_plans p WHERE model_id=? ORDER BY revision DESC LIMIT 1")
	plan, err := scanReferencePricePlan(tx.QueryRowContext(ctx, query, item.ModelID))
	if err != nil {
		return err
	}
	if plan.Revision != item.Revision || plan.Digest() != item.Digest {
		return domain.ErrConflict
	}
	result, err := tx.ExecContext(ctx, s.rebind("UPDATE models SET retail_revision=retail_revision WHERE id=? AND retail_revision=? AND enabled"), item.ModelID, plan.ModelRevision)
	if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
		return err
	}
	var inputs struct {
		RetailReference string                  `json:"retail_reference"`
		Routes          map[string]rolloutRoute `json:"routes"`
	}
	if err := json.Unmarshal(plan.Content, &inputs); err != nil {
		return err
	}
	if inputs.RetailReference != "" {
		pin, err := s.activeReferenceFrom(ctx, tx, domain.ReferenceRetail, item.ModelID)
		if err != nil || pin.VersionID != inputs.RetailReference {
			return domain.ErrConflict
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.rebind("SELECT COUNT(*) FROM model_routes WHERE model_id=? AND enabled"), item.ModelID).Scan(&count); err != nil {
		return err
	}
	if count == 0 || count != len(inputs.Routes) {
		return domain.ErrConflict
	}
	for id, cost := range inputs.Routes {
		route, err := s.getRouteFrom(ctx, tx, id)
		if err != nil {
			return err
		}
		if !route.Enabled || route.ModelID != item.ModelID || route.CostRevision != cost.RouteRevision {
			return domain.ErrConflict
		}
		if cost.ContractRevision != 0 {
			draft, err := s.referenceContractFrom(ctx, tx, route.ProviderID, now)
			if err != nil || draft.Revision != cost.ContractRevision {
				return domain.ErrConflict
			}
		}
		if cost.Reference != "" {
			pin, err := s.activeReferenceFrom(ctx, tx, domain.ReferenceProcurement, id)
			if err != nil || pin.VersionID != cost.Reference {
				return domain.ErrConflict
			}
		}
		if err := s.checkReferenceDispatch(ctx, tx, id, cost.RouteRevision, now); err != nil {
			return fmt.Errorf("reference changed: %w", err)
		}
	}
	return nil
}

func (s *Store) switchReferencePlan(ctx context.Context, tx *sql.Tx, model string, revision int64) error {
	if revision == 0 {
		_, err := tx.ExecContext(ctx, s.rebind("DELETE FROM active_reference_price_plans WHERE model_id=?"), model)
		return err
	}
	q := s.rebind("INSERT INTO active_reference_price_plans(model_id,revision) VALUES(?,?) ON CONFLICT(model_id) DO UPDATE SET revision=excluded.revision")
	_, err := tx.ExecContext(ctx, q, model, revision)
	return err
}
