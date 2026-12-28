package store

import (
	"context"
	"encoding/json"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
)

type SupplierInvoice struct {
	RequestID   string `json:"request_id"`
	Attempt     int    `json:"attempt"`
	ActualUSD   int64  `json:"actual_usd_micro,string"`
	TaxUSD      int64  `json:"tax_usd_micro,string"`
	RoundingUSD int64  `json:"rounding_usd_micro,string"`
}

type RolloutReconciliation struct {
	Invoice   SupplierInvoice `json:"invoice"`
	Estimated int64           `json:"estimated_usd_micro,string"`
	Variance  string          `json:"unexplained_usd_micro"`
	State     string          `json:"state"`
}

func (s *Store) ReconcileReferenceRollout(ctx context.Context, id string, actor domain.Actor, invoice SupplierInvoice) (RolloutReconciliation, error) {
	out := RolloutReconciliation{Invoice: invoice}
	if invoice.ActualUSD <= 0 || invoice.TaxUSD < 0 || invoice.RoundingUSD < -1 || invoice.RoundingUSD > 1 || actor.UserID == "" {
		return out, domain.ErrInvalidConfig
	}
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	stmt := `SELECT a.cost_micro,a.cost_snapshot_json,m.revision FROM supplier_attempts a
 JOIN usage_records u ON u.request_id=a.request_id
 JOIN reference_rollout_models m ON m.model_id=u.model_id
 WHERE a.request_id=? AND a.attempt=? AND a.status='settled' AND m.rollout_id=?`
	var raw string
	var revision int64
	if err := tx.QueryRowContext(ctx, s.rebind(stmt), invoice.RequestID, invoice.Attempt, id).Scan(&out.Estimated, &raw, &revision); err != nil {
		return out, err
	}
	var snapshot struct {
		Reference struct {
			PlanRevision int64 `json:"plan_revision"`
		} `json:"reference"`
	}
	if err := json.Unmarshal([]byte(raw), &snapshot); err != nil || snapshot.Reference.PlanRevision != revision {
		return out, domain.ErrConflict
	}
	difference := big.NewInt(invoice.ActualUSD)
	for _, amount := range []int64{out.Estimated, invoice.TaxUSD, invoice.RoundingUSD} {
		difference.Sub(difference, big.NewInt(amount))
	}
	out.Variance = difference.String()
	out.State = "confirmed"
	if difference.Sign() != 0 {
		out.State = "paused"
	}
	data, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	result, err := tx.ExecContext(ctx, s.rebind("UPDATE reference_rollouts SET reconciliation=?,state=? WHERE id=? AND state='observing'"), string(data), out.State, id)
	if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
		return out, err
	}
	if err := s.audit(ctx, tx, actor, "reference_plan.reconcile", id, out); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) RevertReferenceRollout(ctx context.Context, id string, actor domain.Actor, reason string) error {
	if actor.UserID == "" || reason == "" {
		return domain.ErrInvalidConfig
	}
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, s.rebind("UPDATE reference_rollouts SET state='reverted' WHERE id=? AND state IN ('observing','paused','confirmed')"), id)
	if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, s.rebind("SELECT model_id,revision,previous_revision FROM reference_rollout_models WHERE rollout_id=? ORDER BY model_id"), id)
	if err != nil {
		return err
	}
	var models []RolloutModel
	for rows.Next() {
		var model RolloutModel
		if err := rows.Scan(&model.ModelID, &model.Revision, &model.Previous); err != nil {
			rows.Close()
			return err
		}
		models = append(models, model)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(models) == 0 {
		return domain.ErrConflict
	}
	for _, model := range models {
		if err := s.checkReferencePlanRevision(ctx, tx, model.ModelID, model.Revision); err != nil {
			return err
		}
		if err := s.switchReferencePlan(ctx, tx, model.ModelID, model.Previous); err != nil {
			return err
		}
	}
	if err := s.audit(ctx, tx, actor, "reference_plan.revert", id, map[string]any{"reason": reason, "models": models}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateHot(hotRefPlan)
	return nil
}
