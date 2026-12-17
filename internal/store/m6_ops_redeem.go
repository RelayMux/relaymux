package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ListRedeemCodes returns individual redemption codes joined with batch metadata and redeemer email.
// Only code_hint is exposed; code_hash is never selected.
func (s *Store) ListRedeemCodes(ctx context.Context, f domain.RedeemCodeFilter) ([]domain.RedeemCodeRow, int64, error) {
	limit, offset := normalizePage(f.Limit, f.Offset)
	status := strings.ToLower(strings.TrimSpace(f.Status))
	switch status {
	case "", domain.RedeemCodeStatusUnused, domain.RedeemCodeStatusRedeemed, domain.RedeemCodeStatusRevoked:
	default:
		return nil, 0, fmt.Errorf("%w: redeem code status must be unused, redeemed, or revoked", domain.ErrInvalidConfig)
	}

	conds := make([]string, 0, 2)
	args := make([]any, 0, 2)
	if v := strings.TrimSpace(f.BatchID); v != "" {
		conds = append(conds, "c.batch_id = ?")
		args = append(args, v)
	}
	if status != "" {
		conds = append(conds, "c.status = ?")
		args = append(args, status)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT COUNT(*)
		FROM redeem_codes c
		JOIN redeem_batches b ON b.id = c.batch_id`+where), args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT c.code_hint, c.batch_id, b.kind, b.amount_micro, b.plan_id, c.status,
		       u.email, c.redeemed_at, b.code_expires_at, b.created_at
		FROM redeem_codes c
		JOIN redeem_batches b ON b.id = c.batch_id
		LEFT JOIN users u ON u.id = c.redeemed_by`+
		where+`
		ORDER BY b.created_at DESC, c.batch_id DESC, c.code_hint ASC, c.code_hash ASC
		LIMIT ? OFFSET ?`),
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.RedeemCodeRow{}
	for rows.Next() {
		var (
			row           domain.RedeemCodeRow
			amount        sql.NullInt64
			planID        sql.NullString
			email         sql.NullString
			redeemedAt    any
			codeExpiresAt any
			createdAt     any
		)
		if err := rows.Scan(&row.CodeHint, &row.BatchID, &row.Kind, &amount, &planID, &row.Status,
			&email, &redeemedAt, &codeExpiresAt, &createdAt); err != nil {
			return nil, 0, err
		}
		if amount.Valid {
			v := amount.Int64
			row.AmountMicro = &v
		}
		if planID.Valid {
			v := planID.String
			row.PlanID = &v
		}
		if email.Valid {
			v := email.String
			row.RedeemedByEmail = &v
		}
		row.RedeemedAt = parseNullableSQLTime(redeemedAt)
		row.CodeExpiresAt = parseNullableSQLTime(codeExpiresAt)
		row.CreatedAt = parseSQLTime(createdAt)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// PurgeInvalidRedeemCodes revokes unused codes of expired batches via bounded set-based updates in one audited transaction.
// Expiry is compared in Go from the batch's parsed timestamp using the same semantics as RedeemCode so SQLite and PostgreSQL agree.
func (s *Store) PurgeInvalidRedeemCodes(ctx context.Context, actor domain.Actor, now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, s.rebind(`
		SELECT b.id, b.code_expires_at
		FROM redeem_batches b
		WHERE b.code_expires_at IS NOT NULL
		  AND EXISTS (
		      SELECT 1 FROM redeem_codes c
		      WHERE c.batch_id = b.id AND c.status = 'unused'
		  )
		ORDER BY b.id
	`))
	if err != nil {
		return 0, err
	}
	expiredBatchIDs := []string{}
	for rows.Next() {
		var (
			batchID string
			expRaw  any
		)
		if err := rows.Scan(&batchID, &expRaw); err != nil {
			_ = rows.Close()
			return 0, err
		}
		exp := parseNullableSQLTime(expRaw)
		if exp != nil && !now.Before(*exp) {
			expiredBatchIDs = append(expiredBatchIDs, batchID)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	const batchChunkSize = 200
	var revoked int64
	for start := 0; start < len(expiredBatchIDs); start += batchChunkSize {
		end := start + batchChunkSize
		if end > len(expiredBatchIDs) {
			end = len(expiredBatchIDs)
		}
		chunk := expiredBatchIDs[start:end]
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		res, err := tx.ExecContext(ctx, s.rebind(`
			UPDATE redeem_codes SET status = 'revoked'
			WHERE status = 'unused' AND batch_id IN (`+placeholders+`)
		`), args...)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		revoked += n
	}

	if err := s.audit(ctx, tx, actor, "redeem_codes.purge_invalid", "redeem_codes", map[string]any{
		"revoked": revoked,
	}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return revoked, nil
}
