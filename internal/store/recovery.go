package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type pendingUsage struct {
	GenerationMS int `json:"generation_ms,omitempty"`
	// UsageRecord deliberately omits these fields from public JSON.
	SessionSource string               `json:"session_source,omitempty"`
	ReplayUsage   json.RawMessage      `json:"replay_usage,omitempty"`
	Cost          *domain.SupplierCost `json:"cost,omitempty"`
	Record        domain.UsageRecord   `json:"record"`
	Release       bool                 `json:"release"`
}

// Freeze final quantities before settling. A duplicate cannot overwrite an
// earlier delivery, switch the funding source or turn a debit into a release.
func (s *Store) FinalizeUsage(ctx context.Context, rec domain.UsageRecord, release bool) error {
	return s.FinalizePurchase(ctx, rec, release, nil)
}

func (s *Store) FinalizePurchase(ctx context.Context, rec domain.UsageRecord, release bool, cost *domain.SupplierCost) error {
	if !domain.ValidSessionSource(rec.SessionSource) || rec.ChargeMicro < 0 || release && (rec.ChargeMicro != 0 || cost != nil) || cost != nil && (cost.Attempt < 1 || cost.CostMicro < 0 || cost.OriginalMicro < 0) {
		return domain.ErrInvalidConfig
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	pending := pendingUsage{GenerationMS: rec.GenerationMS, Record: rec, SessionSource: rec.SessionSource, ReplayUsage: rec.ReplayUsage, Release: release, Cost: cost}
	raw, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, s.rebind(`
  UPDATE holds SET pending_usage_json=?,updated_at=?
  WHERE request_id=? AND user_id=? AND api_key_id=? AND model_id=?
   AND status='held' AND pending_usage_json IS NULL`),
		string(raw), s.nowParam(time.Now()), rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var status string
		var data string
		err = s.db.QueryRowContext(ctx, s.rebind(`
   SELECT status,COALESCE(pending_usage_json,'') FROM holds
   WHERE request_id=? AND user_id=? AND api_key_id=? AND model_id=?`),
			rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID).Scan(&status, &data)
		if err != nil {
			return err
		}
		if status != "held" {
			return nil
		}
		pending = pendingUsage{}
		if err = json.Unmarshal([]byte(data), &pending); err != nil {
			return err
		}
	}
	return s.applyPending(ctx, pending)
}

func (s *Store) applyPending(ctx context.Context, p pendingUsage) error {
	p.Record.GenerationMS = p.GenerationMS
	rec := p.Record
	if p.Release {
		_, err := s.release(ctx, rec.RequestID, rec.ErrorCode, &p)
		return err
	}
	_, err := s.settle(ctx, rec.RequestID, rec.ChargeMicro, "inference "+rec.ModelID, &p)
	return err
}

// Close rows before replay. The SQLite pool permits only one connection.
func (s *Store) RecoverUsage(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT request_id,pending_usage_json FROM holds
 WHERE status='held' AND pending_usage_json IS NOT NULL ORDER BY updated_at,request_id LIMIT 100`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var batch []pendingUsage
	var failures []error
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		var p pendingUsage
		if err := json.Unmarshal([]byte(data), &p); err != nil || p.Record.RequestID != id || p.Record.ChargeMicro < 0 || p.Release && p.Record.ChargeMicro != 0 {
			failures = append(failures, fmt.Errorf("invalid pending usage for %s", id))
			continue
		}
		batch = append(batch, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, p := range batch {
		if err := s.applyPending(ctx, p); err != nil {
			failures = append(failures, fmt.Errorf("replay %s: %w", p.Record.RequestID, err))
		}
	}
	return errors.Join(failures...)
}
