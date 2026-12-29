package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ProvisionWithRedeemCodeInput supplies pre-generated credentials and optional tier/key parameters
// for atomic zero-ghost-user provisioning backed by a redemption code.
type ProvisionWithRedeemCodeInput struct {
	CodeHash       string
	Email          string
	PasswordHash   string
	TierID         string
	UpdatedBy      string
	KeyName        string
	KeyPrefix      string
	KeyHash        string
	RawSecret      string
	AllowedModels  []string
	AllowedIPs     []string
	RPMLimit       *int
	MaxConcurrency *int
	BudgetMicro    *int64
	KeyExpiresAt   *time.Time
	Now            time.Time
}

// BatchProvisionAccountInput holds the pre-generated identity and virtual key parameters for one batch item.
type BatchProvisionAccountInput struct {
	Email        string
	PasswordHash string
	KeyName      string
	KeyPrefix    string
	KeyHash      string
	RawSecret    string
	SourceRef    string
}

// BatchProvisionInput configures atomic multi-account subscription pre-provisioning.
type BatchProvisionInput struct {
	PlanID          string
	TierID          string
	UpdatedBy       string
	AllowedModels   []string
	AllowedIPs      []string
	RPMLimit        *int
	MaxConcurrency  *int
	BudgetMicro     *int64
	KeyExpiresAt    *time.Time
	SourceRefPrefix string
	Items           []BatchProvisionAccountInput
	Now             time.Time
}

// InspectRedeemCode performs a read-only lookup of a code hash using the exact expiry and
// ledger-generation rules enforced by RedeemCode. Never exposes code_hash or plaintext.
func (s *Store) InspectRedeemCode(ctx context.Context, codeHash string, now time.Time) (domain.RedeemCodeInspection, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	var (
		batchID, codeHint, dbStatus string
		redeemedBy                  sql.NullString
		redeemedEmail               string
		redeemedAtRaw               any
		kind                        string
		batchGen, currentGen        int64
		amt, planRev                sql.NullInt64
		planID                      sql.NullString
		expRaw                      any
		hasMigrated                 int
	)
	err := s.db.QueryRowContext(ctx, s.rebind(`
		SELECT c.batch_id, c.code_hint, c.status, c.redeemed_by, COALESCE(u.email, ''), c.redeemed_at,
		       b.kind, b.ledger_generation, l.generation,
		       COALESCE(m.amount_micro, b.amount_micro),
		       b.plan_id, COALESCE(m.plan_revision, b.plan_revision),
		       b.code_expires_at,
		       CASE WHEN m.batch_id IS NOT NULL THEN 1 ELSE 0 END
		FROM redeem_codes c
		JOIN redeem_batches b ON b.id = c.batch_id
		JOIN ledger_maintenance l ON l.id = 1
		LEFT JOIN migrated_redemptions m ON m.batch_id = b.id AND m.ledger_generation = l.generation
		LEFT JOIN users u ON u.id = c.redeemed_by
		WHERE c.code_hash = ?
	`), codeHash).Scan(
		&batchID, &codeHint, &dbStatus, &redeemedBy, &redeemedEmail, &redeemedAtRaw,
		&kind, &batchGen, &currentGen,
		&amt, &planID, &planRev, &expRaw, &hasMigrated,
	)
	if err == sql.ErrNoRows {
		return domain.RedeemCodeInspection{Valid: false, Status: "not_found"}, nil
	}
	if err != nil {
		return domain.RedeemCodeInspection{}, err
	}

	exp := parseNullableSQLTime(expRaw)
	out := domain.RedeemCodeInspection{
		BatchID:         batchID,
		CodeHint:        codeHint,
		Kind:            kind,
		CodeExpiresAt:   exp,
		RedeemedByEmail: redeemedEmail,
		RedeemedAt:      parseNullableSQLTime(redeemedAtRaw),
	}
	if redeemedBy.Valid {
		out.RedeemedByUserID = redeemedBy.String
	}
	if amt.Valid {
		v := amt.Int64
		out.AmountMicro = &v
	}
	if kind == "plan" && planID.Valid && planRev.Valid {
		plan, err := s.GetPlanRevision(ctx, planID.String, planRev.Int64)
		if err != nil {
			return domain.RedeemCodeInspection{}, err
		}
		out.PlanID = plan.ID
		out.PlanName = plan.Name
		out.QuotaUnit = plan.QuotaUnit
		out.QuotaTotal = plan.QuotaTotal
		out.Quota5hMicro = plan.Quota5hMicro
		out.Quota7dMicro = plan.Quota7dMicro
		out.StackingMode = plan.StackingMode
		out.DurationDays = plan.DurationDays
	}

	switch dbStatus {
	case domain.RedeemCodeStatusRedeemed, domain.RedeemCodeStatusRevoked:
		out.Status = dbStatus
		out.Valid = false
	case domain.RedeemCodeStatusUnused:
		switch {
		case batchGen != currentGen && hasMigrated == 0:
			out.Status = "ledger_generation_mismatch"
			out.Valid = false
		case exp != nil && !now.Before(*exp):
			out.Status = "expired"
			out.Valid = false
		default:
			out.Status = domain.RedeemCodeStatusUnused
			out.Valid = true
		}
	default:
		out.Status = dbStatus
		out.Valid = false
	}
	return out, nil
}

// RevokeSingleRedeemCode atomically transitions a single unused code to revoked inside an audited tx.
// Redeemed codes return ErrConflict; already-revoked codes succeed idempotently with Revoked=false.
func (s *Store) RevokeSingleRedeemCode(ctx context.Context, actor domain.Actor, codeHash string) (domain.RedeemCodeRevokeResult, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.RedeemCodeRevokeResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	lockQ := s.rebind(`SELECT batch_id, code_hint, status FROM redeem_codes WHERE code_hash = ?`)
	if s.driver == DriverPostgres {
		lockQ += ` FOR UPDATE`
	}
	var batchID, codeHint, status string
	if err := tx.QueryRowContext(ctx, lockQ, codeHash).Scan(&batchID, &codeHint, &status); err != nil {
		if err == sql.ErrNoRows {
			return domain.RedeemCodeRevokeResult{}, domain.ErrNotFound
		}
		return domain.RedeemCodeRevokeResult{}, err
	}

	switch status {
	case domain.RedeemCodeStatusRedeemed:
		return domain.RedeemCodeRevokeResult{}, fmt.Errorf("%w: redeemed code cannot be revoked", domain.ErrConflict)
	case domain.RedeemCodeStatusRevoked:
		return domain.RedeemCodeRevokeResult{
			Revoked:  false,
			BatchID:  batchID,
			CodeHint: codeHint,
			Status:   domain.RedeemCodeStatusRevoked,
		}, nil
	case domain.RedeemCodeStatusUnused:
	default:
		return domain.RedeemCodeRevokeResult{}, fmt.Errorf("%w: redeem code status %q cannot be revoked", domain.ErrConflict, status)
	}

	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE redeem_codes SET status = 'revoked' WHERE code_hash = ? AND status = 'unused'
	`), codeHash)
	if err != nil {
		return domain.RedeemCodeRevokeResult{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return domain.RedeemCodeRevokeResult{}, err
	} else if n != 1 {
		return domain.RedeemCodeRevokeResult{}, domain.ErrConflict
	}

	if err := s.audit(ctx, tx, actor, "redeem_code.revoke", batchID, map[string]any{
		"batch_id":  batchID,
		"code_hint": codeHint,
	}); err != nil {
		return domain.RedeemCodeRevokeResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.RedeemCodeRevokeResult{}, err
	}
	return domain.RedeemCodeRevokeResult{
		Revoked:  true,
		BatchID:  batchID,
		CodeHint: codeHint,
		Status:   domain.RedeemCodeStatusRevoked,
	}, nil
}

// ProvisionWithRedeemCode validates and locks the code before creating a user, optional tier override,
// redeeming the code, minting a virtual API key, and recording an audit row in one atomic transaction.
// Invalid, used, revoked, or expired codes roll back cleanly with zero user/key rows created.
func (s *Store) ProvisionWithRedeemCode(ctx context.Context, actor domain.Actor, in ProvisionWithRedeemCodeInput) (domain.HeadlessProvisionResult, error) {
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock the redeem_codes row first so concurrent provisions serialize and invalid codes create zero rows.
	checkQ := s.rebind(`
		SELECT c.status, b.code_expires_at, b.ledger_generation, l.generation,
		       CASE WHEN m.batch_id IS NOT NULL THEN 1 ELSE 0 END
		FROM redeem_codes c
		JOIN redeem_batches b ON b.id = c.batch_id
		JOIN ledger_maintenance l ON l.id = 1
		LEFT JOIN migrated_redemptions m ON m.batch_id = b.id AND m.ledger_generation = l.generation
		WHERE c.code_hash = ?
	`)
	if s.driver == DriverPostgres {
		checkQ += ` FOR UPDATE OF c`
	}
	var (
		codeStatus           string
		expRaw               any
		batchGen, currentGen int64
		hasMigrated          int
	)
	if err := tx.QueryRowContext(ctx, checkQ, in.CodeHash).Scan(&codeStatus, &expRaw, &batchGen, &currentGen, &hasMigrated); err != nil {
		if err == sql.ErrNoRows {
			return domain.HeadlessProvisionResult{}, domain.ErrInvalidRedeemCode
		}
		return domain.HeadlessProvisionResult{}, err
	}
	if codeStatus != domain.RedeemCodeStatusUnused || (batchGen != currentGen && hasMigrated == 0) {
		return domain.HeadlessProvisionResult{}, domain.ErrInvalidRedeemCode
	}
	if exp := parseNullableSQLTime(expRaw); exp != nil && !now.Before(*exp) {
		return domain.HeadlessProvisionResult{}, domain.ErrInvalidRedeemCode
	}

	tierID, err := s.ensureAccessTierExistsTx(ctx, tx, in.TierID)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}

	user, err := s.insertUserTx(ctx, tx, domain.User{
		Email:        in.Email,
		PasswordHash: in.PasswordHash,
		Role:         domain.RoleUser,
		Status:       "active",
		BalanceMicro: 0,
	}, now)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	if tierID != "" {
		if _, err := s.upsertUserTierOverrideTx(ctx, tx, domain.UserTierOverride{
			UserID:    user.ID,
			TierID:    tierID,
			UpdatedBy: in.UpdatedBy,
		}, now); err != nil {
			return domain.HeadlessProvisionResult{}, err
		}
	}

	redeemRes, codeHint, err := s.redeemCodeTx(ctx, tx, actor, user.ID, in.CodeHash, now, false)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	if redeemRes.Kind == "wallet" {
		user.BalanceMicro = redeemRes.BalanceAfterMicro
		user.Version++
	}

	keyRec, err := s.insertAPIKeyTx(ctx, tx, domain.APIKey{
		UserID:         user.ID,
		Name:           in.KeyName,
		KeyPrefix:      in.KeyPrefix,
		KeyHash:        in.KeyHash,
		RawSecret:      in.RawSecret,
		AllowedModels:  in.AllowedModels,
		AllowedIPs:     in.AllowedIPs,
		RPMLimit:       in.RPMLimit,
		MaxConcurrency: in.MaxConcurrency,
		BudgetMicro:    in.BudgetMicro,
		Status:         domain.APIKeyStatusActive,
		ExpiresAt:      in.KeyExpiresAt,
	}, now)
	if err != nil {
		return domain.HeadlessProvisionResult{}, err
	}

	detail := map[string]any{
		"user_id":    user.ID,
		"key_id":     keyRec.ID,
		"key_prefix": keyRec.KeyPrefix,
		"code_hint":  codeHint,
		"kind":       redeemRes.Kind,
	}
	if tierID != "" {
		detail["tier_id"] = tierID
	}
	if redeemRes.PlanID != "" {
		detail["plan_id"] = redeemRes.PlanID
	}
	if redeemRes.SubscriptionID != "" {
		detail["subscription_id"] = redeemRes.SubscriptionID
		detail["subscription_status"] = redeemRes.SubscriptionStatus
	}
	if redeemRes.AmountMicro > 0 {
		detail["amount_micro"] = redeemRes.AmountMicro
	}
	if err := s.audit(ctx, tx, actor, "redeem_code.provision", user.ID, detail); err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.HeadlessProvisionResult{}, err
	}
	s.invalidateHot(hotAuthUser, hotAuthKey, hotUserTierOverride)
	return domain.HeadlessProvisionResult{
		User:   user,
		Key:    keyRec,
		Secret: in.RawSecret,
		Redeem: redeemRes,
	}, nil
}

// BatchProvisionSubscriptions atomically creates isolated user accounts, binds optional access tier,
// grants the latest enabled plan revision, mints one virtual key per user, and writes one summary audit row.
func (s *Store) BatchProvisionSubscriptions(ctx context.Context, actor domain.Actor, in BatchProvisionInput) (domain.BatchProvisionResult, error) {
	if len(in.Items) < 1 || len(in.Items) > 100 {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: count must be between 1 and 100", domain.ErrInvalidConfig)
	}
	planID := strings.TrimSpace(in.PlanID)
	if planID == "" {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: plan_id is required", domain.ErrInvalidConfig)
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	plan, err := scanPlan(tx.QueryRowContext(ctx, s.rebind(`SELECT `+planSelectColumns+` FROM subscription_plans WHERE id = ? ORDER BY revision DESC LIMIT 1`), planID))
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}
	if !plan.Enabled {
		return domain.BatchProvisionResult{}, fmt.Errorf("%w: plan is disabled", domain.ErrInvalidConfig)
	}
	tierID, err := s.ensureAccessTierExistsTx(ctx, tx, in.TierID)
	if err != nil {
		return domain.BatchProvisionResult{}, err
	}

	items := make([]domain.BatchProvisionItem, 0, len(in.Items))
	userIDs := make([]string, 0, len(in.Items))
	for _, spec := range in.Items {
		user, err := s.insertUserTx(ctx, tx, domain.User{
			Email:        spec.Email,
			PasswordHash: spec.PasswordHash,
			Role:         domain.RoleUser,
			Status:       "active",
			BalanceMicro: 0,
		}, now)
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		if tierID != "" {
			if _, err := s.upsertUserTierOverrideTx(ctx, tx, domain.UserTierOverride{
				UserID:    user.ID,
				TierID:    tierID,
				UpdatedBy: in.UpdatedBy,
			}, now); err != nil {
				return domain.BatchProvisionResult{}, err
			}
		}
		fulfilled, err := s.fulfilPlanDetailsTx(ctx, tx, user.ID, plan.ID, plan.Revision, "admin", spec.SourceRef, now, false)
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		keyRec, err := s.insertAPIKeyTx(ctx, tx, domain.APIKey{
			UserID:         user.ID,
			Name:           spec.KeyName,
			KeyPrefix:      spec.KeyPrefix,
			KeyHash:        spec.KeyHash,
			RawSecret:      spec.RawSecret,
			AllowedModels:  in.AllowedModels,
			AllowedIPs:     in.AllowedIPs,
			RPMLimit:       in.RPMLimit,
			MaxConcurrency: in.MaxConcurrency,
			BudgetMicro:    in.BudgetMicro,
			Status:         domain.APIKeyStatusActive,
			ExpiresAt:      in.KeyExpiresAt,
		}, now)
		if err != nil {
			return domain.BatchProvisionResult{}, err
		}
		userIDs = append(userIDs, user.ID)
		items = append(items, domain.BatchProvisionItem{
			UserID:         user.ID,
			Email:          user.Email,
			KeyID:          keyRec.ID,
			KeyPrefix:      keyRec.KeyPrefix,
			Secret:         spec.RawSecret,
			SubscriptionID: fulfilled.Sub.ID,
			ExpiresAt:      fulfilled.Sub.ExpiresAt,
		})
	}

	detail := map[string]any{
		"plan_id":           plan.ID,
		"plan_revision":     plan.Revision,
		"count":             len(items),
		"source_ref_prefix": in.SourceRefPrefix,
		"user_ids":          userIDs,
	}
	if tierID != "" {
		detail["tier_id"] = tierID
	}
	if err := s.audit(ctx, tx, actor, "subscription.batch_provision", plan.ID, detail); err != nil {
		return domain.BatchProvisionResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.BatchProvisionResult{}, err
	}
	s.invalidateHot(hotAuthUser, hotAuthKey, hotUserTierOverride)
	return domain.BatchProvisionResult{
		PlanID:   plan.ID,
		PlanName: plan.Name,
		Count:    len(items),
		Items:    items,
	}, nil
}
