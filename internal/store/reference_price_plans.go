package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ReferencePricePlan struct {
	ModelID       string          `json:"model_id"`
	Revision      int64           `json:"revision"`
	ModelRevision int64           `json:"model_revision"`
	Reason        string          `json:"reason"`
	CreatedAt     int64           `json:"created_at"`
	Content       json.RawMessage `json:"content"`
}

func (p ReferencePricePlan) Digest() string {
	return fmt.Sprintf("%x", sha256.Sum256(p.Content))
}

func scanReferencePricePlan(row *sql.Row) (ReferencePricePlan, error) {
	var out ReferencePricePlan
	var raw string
	err := row.Scan(&out.ModelID, &out.Revision, &out.ModelRevision, &out.Reason, &out.CreatedAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, domain.ErrNotFound
	}
	out.Content = json.RawMessage(raw)
	return out, err
}

const referencePlanColumns = `p.model_id, p.revision, p.model_revision, p.reason, p.created_at, p.content_json`

func (s *Store) LatestReferencePricePlan(ctx context.Context, modelID string) (ReferencePricePlan, error) {
	q := s.rebind(`SELECT ` + referencePlanColumns + ` FROM reference_price_plans p WHERE model_id = ? ORDER BY revision DESC LIMIT 1`)
	return scanReferencePricePlan(s.db.QueryRowContext(ctx, q, modelID))
}

func (s *Store) ActiveReferencePricePlan(ctx context.Context, modelID string) (ReferencePricePlan, error) {
	hit, err := readHotConfig(ctx, s.hot, hotRefPlan, hotKey{id: modelID}, cloneHotRefPlan, func() (cachedRefPlan, error) {
		q := s.rebind(`SELECT ` + referencePlanColumns + ` FROM active_reference_price_plans a
			JOIN reference_price_plans p ON p.model_id = a.model_id AND p.revision = a.revision WHERE a.model_id = ?`)
		plan, err := scanReferencePricePlan(s.db.QueryRowContext(ctx, q, modelID))
		if errors.Is(err, domain.ErrNotFound) {
			return cachedRefPlan{found: false}, nil
		}
		if err != nil {
			return cachedRefPlan{}, err
		}
		return cachedRefPlan{found: true, plan: plan}, nil
	})
	if err != nil {
		return ReferencePricePlan{}, err
	}
	if !hit.found {
		return ReferencePricePlan{}, domain.ErrNotFound
	}
	return hit.plan, nil
}

func (s *Store) checkReferencePlanRevision(ctx context.Context, tx *sql.Tx, modelID string, expected int64) error {
	var revision int64
	q := s.rebind(`SELECT COALESCE((SELECT revision FROM active_reference_price_plans WHERE model_id = ?), 0)`)
	if err := tx.QueryRowContext(ctx, q, modelID).Scan(&revision); err != nil {
		return err
	}
	if revision != expected {
		return fmt.Errorf("%w: active price plan changed before the hold", domain.ErrConflict)
	}
	return nil
}

// StageReferencePricePlan stores a reviewed proposal and leaves activation to
// cutover approval. Reference bindings and catalog versions are checked under
// the same locks used by reference publication.
func (s *Store) StageReferencePricePlan(ctx context.Context, actor domain.Actor, expected int64, plan ReferencePricePlan, routeRevisions map[string]int64, pins []domain.ActiveReference) (ReferencePricePlan, error) {
	plan.Reason = strings.TrimSpace(plan.Reason)
	if plan.Reason == "" || len(plan.Reason) > 1024 || expected < 0 || !json.Valid(plan.Content) {
		return plan, domain.ErrInvalidConfig
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return plan, err
	}
	defer tx.Rollback()
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return plan, err
	}
	if len(pins) > 0 {
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE price_reference_sources SET enabled = enabled WHERE id = ?`), domain.PriceSourceOpenAIStandard); err != nil {
			return plan, err
		}
	}
	q := s.rebind(`UPDATE models SET retail_revision = retail_revision WHERE id = ? AND retail_revision = ?`)
	result, err := tx.ExecContext(ctx, q, plan.ModelID, plan.ModelRevision)
	if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
		return plan, err
	}
	ids := make([]string, 0, len(routeRevisions))
	for id := range routeRevisions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	q = s.rebind(`UPDATE model_routes SET cost_revision = cost_revision WHERE id = ? AND model_id = ? AND cost_revision = ?`)
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, q, id, plan.ModelID, routeRevisions[id])
		if err := referenceAffected(result, err, domain.ErrConflict); err != nil {
			return plan, err
		}
	}
	for _, pin := range pins {
		active, err := s.activeReferenceFrom(ctx, tx, pin.Purpose, pin.TargetID)
		if err != nil {
			return plan, err
		}
		if active != pin {
			return plan, fmt.Errorf("%w: reference binding changed for %s", domain.ErrConflict, pin.TargetID)
		}
	}
	var latest int64
	q = s.rebind(`SELECT COALESCE(MAX(revision), 0) FROM reference_price_plans WHERE model_id = ?`)
	if err := tx.QueryRowContext(ctx, q, plan.ModelID).Scan(&latest); err != nil {
		return plan, err
	}
	if expected != latest {
		return plan, fmt.Errorf("%w: latest pricing proposal revision is %d", domain.ErrConflict, latest)
	}
	plan.Revision, plan.CreatedAt = latest+1, time.Now().UTC().Unix()
	q = s.rebind(`INSERT INTO reference_price_plans (model_id, revision, model_revision, actor_id, reason, created_at, content_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, plan.ModelID, plan.Revision, plan.ModelRevision, actor.UserID, plan.Reason, plan.CreatedAt, string(plan.Content)); err != nil {
		return plan, err
	}
	if err := s.audit(ctx, tx, actor, "reference_plan.stage", plan.ModelID, map[string]any{"revision": plan.Revision, "reason": plan.Reason}); err != nil {
		return plan, err
	}
	return plan, tx.Commit()
}
