package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// RedeemCodeRecord holds the pre-hashed code and display hint stored at batch creation.
type RedeemCodeRecord struct {
	CodeHash string
	CodeHint string
}

// CreateRedeemBatch persists a batch of pre-hashed redemption codes inside a single audited tx.
func (s *Store) CreateRedeemBatch(ctx context.Context, actor domain.Actor, b domain.RedeemBatch, codes []RedeemCodeRecord) (domain.RedeemBatch, error) {
	if len(codes) == 0 || len(codes) != b.CodeCount {
		return domain.RedeemBatch{}, fmt.Errorf("%w: code count mismatch", domain.ErrInvalidConfig)
	}
	if b.Kind != "wallet" && b.Kind != "plan" {
		return domain.RedeemBatch{}, fmt.Errorf("%w: batch kind must be wallet or plan", domain.ErrInvalidConfig)
	}
	if b.Kind == "wallet" && (b.AmountMicro == nil || *b.AmountMicro <= 0 || b.PlanID != nil) {
		return domain.RedeemBatch{}, fmt.Errorf("%w: wallet batch requires positive amount_micro", domain.ErrInvalidConfig)
	}
	if b.Kind == "plan" && (b.PlanID == nil || strings.TrimSpace(*b.PlanID) == "" || b.AmountMicro != nil) {
		return domain.RedeemBatch{}, fmt.Errorf("%w: plan batch requires plan_id", domain.ErrInvalidConfig)
	}
	if b.ID == "" {
		b.ID = newID("rdb")
	}
	now := time.Now().UTC()
	b.CreatedAt = now

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.RedeemBatch{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if b.Kind == "plan" {
		var rev int64
		var enabled bool
		err := tx.QueryRowContext(ctx, s.rebind(`
			SELECT revision, enabled FROM subscription_plans WHERE id = ? ORDER BY revision DESC LIMIT 1
		`), strings.TrimSpace(*b.PlanID)).Scan(&rev, &enabled)
		if err == sql.ErrNoRows {
			return domain.RedeemBatch{}, domain.ErrNotFound
		}
		if err != nil {
			return domain.RedeemBatch{}, err
		}
		if !enabled {
			return domain.RedeemBatch{}, fmt.Errorf("%w: target plan is disabled", domain.ErrInvalidConfig)
		}
		b.PlanRevision = &rev
	}

	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO redeem_batches (id, kind, amount_micro, plan_id, plan_revision, code_count, code_expires_at, created_at, ledger_generation)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, (SELECT generation FROM ledger_maintenance WHERE id=1))
	`), b.ID, b.Kind, b.AmountMicro, b.PlanID, b.PlanRevision, b.CodeCount, s.nullableTimeParam(b.CodeExpiresAt), s.nowParam(now))
	if err != nil {
		return domain.RedeemBatch{}, classifyDBErr(err)
	}
	for _, c := range codes {
		if _, err := tx.ExecContext(ctx, s.rebind(`
			INSERT INTO redeem_codes (code_hash, batch_id, code_hint, status)
			VALUES (?, ?, ?, 'unused')
		`), c.CodeHash, b.ID, c.CodeHint); err != nil {
			return domain.RedeemBatch{}, classifyDBErr(err)
		}
	}
	if err := s.audit(ctx, tx, actor, "redeem_batch.create", b.ID, map[string]any{
		"kind":       b.Kind,
		"code_count": b.CodeCount,
		"plan_id":    b.PlanID,
	}); err != nil {
		return domain.RedeemBatch{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RedeemBatch{}, err
	}
	return b, nil
}

// ListRedeemBatches returns all redemption batches along with redeemed and revoked counts.
func (s *Store) ListRedeemBatches(ctx context.Context) ([]domain.RedeemBatch, error) {
	q := `
		SELECT b.id, b.kind, b.amount_micro, b.plan_id, b.plan_revision, b.code_count, b.code_expires_at, b.created_at,
		       COALESCE(SUM(CASE WHEN c.status = 'redeemed' THEN 1 ELSE 0 END), 0),
		       COALESCE(SUM(CASE WHEN c.status = 'revoked' THEN 1 ELSE 0 END), 0)
		FROM redeem_batches b
		LEFT JOIN redeem_codes c ON c.batch_id = b.id
		GROUP BY b.id, b.kind, b.amount_micro, b.plan_id, b.plan_revision, b.code_count, b.code_expires_at, b.created_at
		ORDER BY b.created_at DESC, b.id DESC
	`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.RedeemBatch{}
	for rows.Next() {
		var (
			b         domain.RedeemBatch
			amt, pRev sql.NullInt64
			planID    sql.NullString
			expAt, ca any
		)
		if err := rows.Scan(&b.ID, &b.Kind, &amt, &planID, &pRev, &b.CodeCount, &expAt, &ca, &b.RedeemedCount, &b.RevokedCount); err != nil {
			return nil, err
		}
		if amt.Valid {
			v := amt.Int64
			b.AmountMicro = &v
		}
		if planID.Valid {
			v := planID.String
			b.PlanID = &v
		}
		if pRev.Valid {
			v := pRev.Int64
			b.PlanRevision = &v
		}
		b.CodeExpiresAt = parseNullableSQLTime(expAt)
		b.CreatedAt = parseSQLTime(ca)
		out = append(out, b)
	}
	return out, rows.Err()
}

// RevokeRedeemBatch marks all remaining unused codes in a batch as revoked inside an audited tx.
func (s *Store) RevokeRedeemBatch(ctx context.Context, actor domain.Actor, batchID string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var exists string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM redeem_batches WHERE id = ?`), strings.TrimSpace(batchID)).Scan(&exists); err != nil {
		if err == sql.ErrNoRows {
			return 0, domain.ErrNotFound
		}
		return 0, err
	}
	res, err := tx.ExecContext(ctx, s.rebind(`UPDATE redeem_codes SET status = 'revoked' WHERE batch_id = ? AND status = 'unused'`), exists)
	if err != nil {
		return 0, err
	}
	revoked, _ := res.RowsAffected()
	if err := s.audit(ctx, tx, actor, "redeem_batch.revoke", exists, map[string]any{"revoked_count": revoked}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return revoked, nil
}

// RedeemCode atomically transitions a single unused code to redeemed and applies its wallet credit or plan grant.
// Unknown, used, revoked, or expired codes all return domain.ErrInvalidRedeemCode to prevent enumeration.
func (s *Store) RedeemCode(ctx context.Context, userID, codeHash string, now time.Time) (domain.RedeemResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.RedeemResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	out, _, err := s.redeemCodeTx(ctx, tx, domain.Actor{UserID: strings.TrimSpace(userID)}, userID, codeHash, now, false)
	if err != nil {
		return domain.RedeemResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RedeemResult{}, err
	}
	return out, nil
}

// AdminRedeemCode redeems a code on behalf of userID inside an audited transaction.
// Missing target users return domain.ErrNotFound before any code mutation occurs.
func (s *Store) AdminRedeemCode(ctx context.Context, actor domain.Actor, userID, codeHash string, now time.Time) (domain.RedeemResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.RedeemResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	out, _, err := s.redeemCodeTx(ctx, tx, actor, userID, codeHash, now, true)
	if err != nil {
		return domain.RedeemResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RedeemResult{}, err
	}
	return out, nil
}

func (s *Store) redeemCodeTx(ctx context.Context, tx *sql.Tx, actor domain.Actor, userID, codeHash string, now time.Time, writeAdminAudit bool) (domain.RedeemResult, string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.RedeemResult{}, "", domain.ErrNotFound
	}
	userLock := s.rebind(`SELECT id FROM users WHERE id = ?`)
	if s.driver == DriverPostgres {
		userLock += ` FOR UPDATE`
	}
	var existingUserID string
	if err := tx.QueryRowContext(ctx, userLock, userID).Scan(&existingUserID); err != nil {
		if err == sql.ErrNoRows {
			return domain.RedeemResult{}, "", domain.ErrNotFound
		}
		return domain.RedeemResult{}, "", err
	}

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE redeem_codes
		SET status = 'redeemed', redeemed_by = ?, redeemed_at = ?
		WHERE code_hash = ? AND status = 'unused'
	`), userID, s.nowParam(now), codeHash)
	if err != nil {
		return domain.RedeemResult{}, "", classifyDBErr(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return domain.RedeemResult{}, "", err
	} else if n != 1 {
		return domain.RedeemResult{}, "", domain.ErrInvalidRedeemCode
	}

	var (
		codeHint      string
		batchID, kind string
		amt, planRev  sql.NullInt64
		planID        sql.NullString
		expRaw        any
	)
	err = tx.QueryRowContext(ctx, s.rebind(`
		SELECT c.code_hint, b.id, b.kind, COALESCE(m.amount_micro,b.amount_micro), b.plan_id, COALESCE(m.plan_revision,b.plan_revision), b.code_expires_at
		FROM redeem_codes c
		JOIN redeem_batches b ON b.id = c.batch_id
		JOIN ledger_maintenance l ON l.id = 1
		LEFT JOIN migrated_redemptions m ON m.batch_id = b.id AND m.ledger_generation = l.generation
		WHERE c.code_hash = ? AND (b.ledger_generation = l.generation OR m.batch_id IS NOT NULL)
	`), codeHash).Scan(&codeHint, &batchID, &kind, &amt, &planID, &planRev, &expRaw)
	if err == sql.ErrNoRows {
		return domain.RedeemResult{}, "", domain.ErrInvalidRedeemCode
	}
	if err != nil {
		return domain.RedeemResult{}, "", err
	}
	if exp := parseNullableSQLTime(expRaw); exp != nil && !now.Before(*exp) {
		return domain.RedeemResult{}, "", domain.ErrInvalidRedeemCode
	}

	out := domain.RedeemResult{Kind: kind}
	switch kind {
	case "wallet":
		balanceActor := actor
		if balanceActor.UserID == "" {
			balanceActor = domain.Actor{UserID: userID}
		}
		adj, err := s.adjustBalanceTx(ctx, tx, balanceActor, userID, amt.Int64, "redeem", "redeem batch "+batchID, "redeem:"+codeHash)
		if err != nil {
			return domain.RedeemResult{}, "", err
		}
		out.AmountMicro = amt.Int64
		out.BalanceAfterMicro = adj.BalanceAfterMicro
		out.RepaidDebtMicro = adj.RepaidDebtMicro
		out.RemainingDebt = adj.RemainingDebt
	case "plan":
		fulfilled, err := s.fulfilPlanDetailsTx(ctx, tx, userID, planID.String, planRev.Int64, "redeem", codeHash, now, true)
		if err != nil {
			return domain.RedeemResult{}, "", err
		}
		startsAt := fulfilled.Sub.StartsAt
		expiresAt := fulfilled.Sub.ExpiresAt
		out.PlanID = fulfilled.Plan.ID
		out.PlanName = fulfilled.Plan.Name
		out.SubscriptionID = fulfilled.Sub.ID
		out.SubscriptionStatus = fulfilled.Sub.Status
		out.StartsAt = &startsAt
		out.ExpiresAt = &expiresAt
		out.QuotaUnit = fulfilled.Plan.QuotaUnit
		out.QuotaTotal = fulfilled.Plan.QuotaTotal
		out.Quota5hMicro = fulfilled.Plan.Quota5hMicro
		out.Quota7dMicro = fulfilled.Plan.Quota7dMicro
		out.StackingMode = fulfilled.Plan.StackingMode
	default:
		return domain.RedeemResult{}, "", domain.ErrInvalidRedeemCode
	}

	if writeAdminAudit {
		detail := map[string]any{
			"batch_id":  batchID,
			"code_hint": codeHint,
			"kind":      out.Kind,
		}
		if out.AmountMicro > 0 {
			detail["amount_micro"] = out.AmountMicro
		}
		if out.PlanID != "" {
			detail["plan_id"] = out.PlanID
		}
		if out.SubscriptionID != "" {
			detail["subscription_id"] = out.SubscriptionID
			detail["subscription_status"] = out.SubscriptionStatus
		}
		if err := s.audit(ctx, tx, actor, "user.redeem_code", userID, detail); err != nil {
			return domain.RedeemResult{}, "", err
		}
	}

	return out, codeHint, nil
}
