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

func (s *Store) ActiveReference(ctx context.Context, purpose domain.ReferencePurpose, target string) (domain.ActiveReference, error) {
	return s.activeReferenceFrom(ctx, s.db, purpose, target)
}

func (s *Store) activeReferenceFrom(ctx context.Context, db rowReader, purpose domain.ReferencePurpose, target string) (domain.ActiveReference, error) {
	var out domain.ActiveReference
	var raw string
	q := s.rebind(`SELECT batch_id, binding_json FROM active_price_references WHERE purpose = ? AND target_id = ?`)
	err := db.QueryRowContext(ctx, q, purpose, target).Scan(&out.BatchID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, domain.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	err = json.Unmarshal([]byte(raw), &out.ReferencePublication)
	return out, err
}

func (s *Store) ReferenceBatch(ctx context.Context, id string) (domain.ReferenceBatch, error) {
	b, _, err := s.referenceBatchFrom(ctx, s.db, id)
	return b, err
}

func (s *Store) referenceBatchFrom(ctx context.Context, db rowReader, id string) (domain.ReferenceBatch, domain.Actor, error) {
	b := domain.ReferenceBatch{ID: id}
	var actor domain.Actor
	var raw string
	q := s.rebind(`SELECT actor_id, reason, effective_at, published_at, failure, items_json FROM price_reference_batches WHERE id = ?`)
	err := db.QueryRowContext(ctx, q, id).Scan(&actor.UserID, &b.Reason, &b.EffectiveAt, &b.PublishedAt, &b.Failure, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return b, actor, domain.ErrNotFound
	}
	if err != nil {
		return b, actor, err
	}
	err = json.Unmarshal([]byte(raw), &b.Items)
	return b, actor, err
}

func (s *Store) ActiveReferences(ctx context.Context, purpose domain.ReferencePurpose) (map[string]domain.ActiveReference, error) {
	q := s.rebind(`SELECT target_id, batch_id, binding_json FROM active_price_references WHERE purpose = ?`)
	rows, err := s.db.QueryContext(ctx, q, purpose)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]domain.ActiveReference{}
	for rows.Next() {
		var target, raw string
		var item domain.ActiveReference
		if err := rows.Scan(&target, &item.BatchID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &item.ReferencePublication); err != nil {
			return nil, err
		}
		out[target] = item
	}
	return out, rows.Err()
}

func (s *Store) SubmitReferenceBatch(ctx context.Context, actor domain.Actor, b domain.ReferenceBatch, now, oldest time.Time, validate ReferencePublicationCheck) (domain.ReferenceBatch, error) {
	b = domain.ReferenceBatch{ID: newID("prb"), Reason: strings.TrimSpace(b.Reason), Items: b.Items,
		EffectiveAt: max(now.Unix(), b.EffectiveAt)}
	if b.Reason == "" || len(b.Reason) > 1024 || len(b.Items) == 0 || len(b.Items) > 100 {
		return b, fmt.Errorf("%w: a reason and 1 to 100 bindings are required", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return b, err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(b.Items)
	if err != nil {
		return b, err
	}
	q := s.rebind(`INSERT INTO price_reference_batches (id, actor_id, reason, effective_at, items_json) VALUES (?, ?, ?, ?, ?)`)
	if _, err = tx.ExecContext(ctx, q, b.ID, actor.UserID, b.Reason, b.EffectiveAt, string(raw)); err != nil {
		return b, err
	}
	if err = s.checkReferenceBatch(ctx, tx, b, now, oldest.Unix(), validate); err != nil {
		return b, err
	}
	if b.EffectiveAt == now.Unix() {
		if err = s.publishReferenceBatch(ctx, tx, actor, &b, now.Unix()); err != nil {
			return b, err
		}
	} else if err = s.audit(ctx, tx, actor, "price_reference.schedule", b.ID, b); err != nil {
		return b, err
	}
	if err := tx.Commit(); err != nil {
		return b, err
	}
	if b.PublishedAt != 0 {
		s.invalidateHot(hotProcurementRefs)
	}
	return b, nil
}

func (s *Store) checkReferenceBatch(ctx context.Context, tx *sql.Tx, b domain.ReferenceBatch, now time.Time, oldest int64, validate ReferencePublicationCheck) error {
	// Serialize publication with refresh and review across all replicas. The
	// exact binding and catalog revision are checked again at activation time.
	q := s.rebind(`UPDATE price_reference_sources SET enabled = enabled
		WHERE id = ? AND last_error = '' AND last_success >= ? RETURNING latest_id`)
	var latest string
	if err := tx.QueryRowContext(ctx, q, domain.PriceSourceOpenAIStandard, oldest).Scan(&latest); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: official source is not current", domain.ErrConflict)
		}
		return err
	}
	seen := make(map[[2]string]bool, len(b.Items))
	for _, item := range b.Items {
		key := [2]string{string(item.Purpose), item.TargetID}
		if seen[key] {
			return fmt.Errorf("%w: duplicate target and publication purpose", domain.ErrInvalidConfig)
		}
		seen[key] = true
		if err := s.checkReferenceTarget(ctx, tx, item); err != nil {
			return err
		}
		if item.RestoreID != "" {
			if err := s.checkReferenceRestore(ctx, tx, item); err != nil {
				return err
			}
		} else if item.VersionID != latest {
			return fmt.Errorf("%w: official reference version changed", domain.ErrConflict)
		}
		version, prices, err := s.referenceVersionFrom(ctx, tx, item.VersionID)
		if err != nil {
			return err
		}
		if version.SourceID != domain.PriceSourceOpenAIStandard || version.ReviewedAt == 0 {
			return fmt.Errorf("%w: official reference needs review", domain.ErrConflict)
		}
		if version.EffectiveAt > b.EffectiveAt {
			return fmt.Errorf("%w: official price is not effective by the publication time", domain.ErrConflict)
		}
		if _, err := domain.SelectReference(prices, item.Selector); err != nil {
			return err
		}
		if item.FollowOfficial {
			if item.Purpose != domain.ReferenceProcurement || item.Locked || validate == nil {
				return fmt.Errorf("%w: following official prices requires an unlocked procurement reference and a dispatch price check", domain.ErrInvalidConfig)
			}
			if err := s.checkFollowingReference(ctx, tx, item, prices, now, validate); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) checkReferenceTarget(ctx context.Context, tx *sql.Tx, item domain.ReferencePublication) error {
	var q string
	switch item.Purpose {
	case domain.ReferenceProcurement:
		q = `UPDATE model_routes SET cost_revision = cost_revision WHERE id = ? AND cost_revision = ?`
	case domain.ReferenceRetail:
		q = `UPDATE models SET retail_revision = retail_revision WHERE id = ? AND retail_revision = ?`
	default:
		return fmt.Errorf("%w: unknown reference purpose", domain.ErrInvalidConfig)
	}
	res, err := tx.ExecContext(ctx, s.rebind(q), item.TargetID, item.TargetRevision)
	if err := referenceAffected(res, err, domain.ErrConflict); err != nil {
		return err
	}
	active, err := s.activeReferenceFrom(ctx, tx, item.Purpose, item.TargetID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if active.BatchID != item.PreviousID || active.Locked && !item.Unlock &&
		(!item.Locked || active.VersionID != item.VersionID || active.Selector != item.Selector) {
		return fmt.Errorf("%w: active binding changed or is locked", domain.ErrConflict)
	}
	if active.FollowOfficial && !item.FollowOfficial && !item.Unlock {
		return fmt.Errorf("%w: disabling official price tracking requires an explicit release", domain.ErrConflict)
	}
	return nil
}

func (s *Store) checkReferenceRestore(ctx context.Context, tx *sql.Tx, item domain.ReferencePublication) error {
	previous, _, err := s.referenceBatchFrom(ctx, tx, item.RestoreID)
	if err != nil {
		return err
	}
	if previous.PublishedAt != 0 {
		for _, old := range previous.Items {
			if old.Purpose == item.Purpose && old.TargetID == item.TargetID && old.VersionID == item.VersionID && old.Selector == item.Selector {
				return nil
			}
		}
	}
	return fmt.Errorf("%w: restore requires a previously published binding", domain.ErrConflict)
}

func (s *Store) publishReferenceBatch(ctx context.Context, tx *sql.Tx, actor domain.Actor, b *domain.ReferenceBatch, now int64) error {
	q := s.rebind(`INSERT INTO active_price_references (purpose, target_id, batch_id, version_id, binding_json) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (purpose, target_id) DO UPDATE SET batch_id = excluded.batch_id,
		version_id = excluded.version_id, binding_json = excluded.binding_json`)
	for _, item := range b.Items {
		raw, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, q, item.Purpose, item.TargetID, b.ID, item.VersionID, string(raw)); err != nil {
			return err
		}
	}
	b.PublishedAt = now
	q = s.rebind(`UPDATE price_reference_batches SET published_at = ? WHERE id = ?`)
	if _, err := tx.ExecContext(ctx, q, now, b.ID); err != nil {
		return err
	}
	return s.audit(ctx, tx, actor, "price_reference.publish", b.ID, b)
}

func (s *Store) DueReferenceBatches(ctx context.Context, now time.Time) ([]string, error) {
	q := s.rebind(`SELECT id FROM price_reference_batches WHERE published_at = 0 AND failure = '' AND effective_at <= ?
		ORDER BY effective_at, id LIMIT 50`)
	rows, err := s.db.QueryContext(ctx, q, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) ActivateReferenceBatch(ctx context.Context, id string, now, oldest time.Time, validate ReferencePublicationCheck) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.rebind(`UPDATE price_reference_batches SET published_at = published_at WHERE id = ?
		AND published_at = 0 AND failure = '' AND effective_at <= ?`)
	res, err := tx.ExecContext(ctx, q, id, now.Unix())
	if err := referenceAffected(res, err, domain.ErrNotFound); err != nil {
		return err
	}
	b, actor, err := s.referenceBatchFrom(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := s.checkReferenceBatch(ctx, tx, b, now, oldest.Unix(), validate); err != nil {
		if !errors.Is(err, domain.ErrConflict) && !errors.Is(err, domain.ErrNotFound) && !errors.Is(err, domain.ErrInvalidConfig) && !errors.Is(err, domain.ErrMarginInversion) {
			return err
		}
		b.Failure = err.Error()
		q := s.rebind(`UPDATE price_reference_batches SET failure = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, q, b.Failure, b.ID); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, actor, "price_reference.activation_rejected", b.ID, b); err != nil {
			return err
		}
	} else if err = s.publishReferenceBatch(ctx, tx, actor, &b, now.Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if b.PublishedAt != 0 {
		s.invalidateHot(hotProcurementRefs)
	}
	return nil
}
