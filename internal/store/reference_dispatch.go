package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type referenceReader interface {
	rowReader
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) CheckReferenceDispatch(ctx context.Context, route domain.ModelRoute, at time.Time) error {
	following, err := s.cachedFollowingProcurementRoutes(ctx)
	if err != nil {
		return err
	}
	if _, ok := following[route.ID]; !ok {
		return nil
	}
	return s.checkReferenceDispatch(ctx, s.db, route.ID, route.CostRevision, at.Unix())
}

func (s *Store) cachedFollowingProcurementRoutes(ctx context.Context) (map[string]struct{}, error) {
	return readHotConfig(ctx, s.hot, hotProcurementRefs, hotKey{}, nil, func() (map[string]struct{}, error) {
		refs, err := s.ActiveReferences(ctx, domain.ReferenceProcurement)
		if err != nil {
			return nil, err
		}
		following := make(map[string]struct{}, len(refs))
		for targetID, ref := range refs {
			if ref.FollowOfficial {
				following[targetID] = struct{}{}
			}
		}
		return following, nil
	})
}

func (s *Store) checkReferenceDispatch(ctx context.Context, db referenceReader, routeID string, revision, at int64) error {
	binding, err := s.activeReferenceFrom(ctx, db, domain.ReferenceProcurement, routeID)
	if errors.Is(err, domain.ErrNotFound) || err == nil && !binding.FollowOfficial {
		return nil
	}
	if err != nil {
		return err
	}
	var current int64
	if err := db.QueryRowContext(ctx, s.rebind("SELECT cost_revision FROM model_routes WHERE id = ?"), routeID).Scan(&current); err != nil {
		return err
	}
	if current != revision || current != binding.TargetRevision {
		return domain.ErrReferenceIncrease
	}
	active, allRows, err := s.referenceVersionFrom(ctx, db, binding.VersionID)
	if err != nil {
		return err
	}
	before, err := domain.SelectReference(allRows, binding.Selector)
	if err != nil {
		return err
	}

	q := s.rebind(`SELECT v.id, v.rows_json FROM price_reference_versions v
		JOIN price_reference_reviews r ON r.version_id = v.id
		JOIN price_reference_sources s ON s.id = v.source_id
		WHERE v.source_id = ? AND r.effective_at BETWEEN ? AND ?
		ORDER BY r.effective_at DESC, CASE WHEN v.id = s.latest_id THEN 0 ELSE 1 END,
			v.observed_at DESC, r.reviewed_at DESC, v.id DESC`)
	rows, err := db.QueryContext(ctx, q, active.SourceID, active.EffectiveAt, at)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		if id == binding.VersionID {
			return nil
		}
		var prices []domain.ReferencePrice
		if err := json.Unmarshal([]byte(raw), &prices); err != nil {
			return err
		}
		after, err := domain.SelectReference(prices, binding.Selector)
		if err != nil {
			continue
		}
		raised, complete := domain.ReferenceIncrease(before, after)
		if raised {
			return domain.ErrReferenceIncrease
		}
		if complete {
			return nil
		}
	}
	return rows.Err()
}
