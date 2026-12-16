package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Fulfil the exact revision reserved by an order, code or admin grant. Callers
// validate availability at issuance and commit the source event in the same tx.
func (s *Store) grantPlanTx(ctx context.Context, tx *sql.Tx, userID, planID string, revision int64, source, ref string, now time.Time) (string, error) {
	if userID == "" || planID == "" || revision <= 0 || ref == "" || now.IsZero() || (source != "admin" && source != "redeem" && source != "payment") {
		return "", domain.ErrInvalidConfig
	}
	now = now.UTC()
	var user string
	lock := "SELECT id FROM users WHERE id=?"
	if s.driver == DriverPostgres {
		lock += " FOR UPDATE"
	}
	if err := tx.QueryRowContext(ctx, s.rebind(lock), userID).Scan(&user); err != nil {
		if err == sql.ErrNoRows {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	var days int64
	err := tx.QueryRowContext(ctx, s.rebind("SELECT duration_days FROM subscription_plans WHERE id=? AND revision=?"), planID, revision).Scan(&days)
	if err == sql.ErrNoRows {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if days < 1 || days > 365*10000 {
		return "", fmt.Errorf("%w: invalid duration", domain.ErrInvalidConfig)
	}
	end := now.AddDate(0, 0, int(days))
	if end.Year() > 9999 {
		return "", fmt.Errorf("%w: invalid subscription expiry", domain.ErrInvalidConfig)
	}
	if _, err = tx.ExecContext(ctx, s.rebind("UPDATE user_subscriptions SET status='expired' WHERE user_id=? AND status='active' AND expires_at<=?"), userID, s.nowParam(now)); err != nil {
		return "", err
	}
	id := newID("sub")
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO user_subscriptions
  (id,user_id,plan_id,plan_revision,status,starts_at,expires_at,source,source_ref)
  VALUES(?,?,?,?,'active',?,?,?,?)`), id, userID, planID, revision, s.nowParam(now), s.nowParam(end), source, ref)
	if err != nil {
		return "", classifyDBErr(err)
	}
	return id, nil
}
