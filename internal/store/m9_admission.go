package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// PinRouteCall shares the route lock with asynchronous admission and drain.
// The expiry bounds crash recovery. Active streams renew it until they exit.
func (s *Store) PinRouteCall(ctx context.Context, id, route string, expires time.Time) (bool, error) {
	published, err := s.cachedPublishedComputeRoutes(ctx)
	if err != nil {
		return false, err
	}
	if _, ok := published[route]; !ok {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	q := `SELECT enabled,drain_state FROM model_routes WHERE id=? AND EXISTS(SELECT 1 FROM compute_deployments WHERE published_route_id=model_routes.id)`
	if s.driver == DriverPostgres {
		q += " FOR UPDATE"
	}
	var enabled bool
	var state domain.RouteDrainState
	err = tx.QueryRowContext(ctx, s.rebind(q), route).Scan(&enabled, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !enabled || state != domain.RouteDrainActive {
		return false, domain.ErrRouteDraining
	}
	if _, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_calls(request_id,route_id,expires_at) VALUES(?,?,?)`), id, route, s.nowParam(expires)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) cachedPublishedComputeRoutes(ctx context.Context) (map[string]struct{}, error) {
	return readHotConfig(ctx, s.hot, hotComputeRouteSet, hotKey{}, nil, func() (map[string]struct{}, error) {
		rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT published_route_id FROM compute_deployments WHERE published_route_id IS NOT NULL AND published_route_id <> ''`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make(map[string]struct{})
		for rows.Next() {
			var routeID string
			if err := rows.Scan(&routeID); err != nil {
				return nil, err
			}
			out[routeID] = struct{}{}
		}
		return out, rows.Err()
	})
}

// RenewRouteCall extends an existing call lease without admitting a new call.
func (s *Store) RenewRouteCall(ctx context.Context, requestID string, expires time.Time) error {
	res, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_calls SET expires_at=? WHERE request_id=?`), s.nowParam(expires), requestID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(domain.ErrNotFound, err)
	}
	return nil
}

func (s *Store) UnpinRouteCall(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`DELETE FROM compute_calls WHERE request_id=?`), id)
	return err
}

type RequestClaim struct{ Key, Payload string }

func NewRequestClaim(apiKeyID, endpoint, key string, payload any) (RequestClaim, error) {
	if key == "" {
		return RequestClaim{}, nil
	}
	if len(key) > 256 || strings.TrimSpace(key) == "" {
		return RequestClaim{}, domain.ErrInvalidConfig
	}
	k, err := domain.ContentDigest([]string{apiKeyID, endpoint, strings.TrimSpace(key)})
	if err != nil {
		return RequestClaim{}, err
	}
	p, err := domain.ContentDigest(payload)
	return RequestClaim{k, p}, err
}

func (s *Store) claimRequest(ctx context.Context, tx *sql.Tx, c RequestClaim, id string) error {
	if c.Key == "" {
		return nil
	}
	res, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO compute_requests(key_hash,payload_hash,request_id) VALUES(?,?,?) ON CONFLICT(key_hash) DO NOTHING`), c.Key, c.Payload, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(domain.ErrConflict, err)
	}
	return nil
}

func (s *Store) PreviousTask(ctx context.Context, c RequestClaim) (domain.AsyncTask, error) {
	var id string
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT t.id FROM compute_requests k JOIN async_tasks t ON t.request_id=k.request_id WHERE k.key_hash=? AND k.payload_hash=?`), c.Key, c.Payload).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AsyncTask{}, domain.ErrConflict
	}
	if err != nil {
		return domain.AsyncTask{}, err
	}
	return s.GetAsyncTask(ctx, id, false)
}
