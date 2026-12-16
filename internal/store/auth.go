package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var c int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&c); err != nil {
		return 0, err
	}
	return c, nil
}

func (s *Store) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	if u.Email == "" || u.PasswordHash == "" {
		return domain.User{}, fmt.Errorf("%w: email and password hash are required", domain.ErrInvalidConfig)
	}
	if u.ID == "" {
		u.ID = newID("usr")
	}
	if u.Role == "" {
		u.Role = domain.RoleUser
	}
	if u.Status == "" {
		u.Status = "active"
	}
	if u.BalanceMicro < 0 {
		return domain.User{}, fmt.Errorf("%w: balance cannot be negative", domain.ErrInvalidConfig)
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO users (id, email, password_hash, role, status, balance_micro, held_micro, version, totp_secret_enc, totp_enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, 0, '', ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q, u.ID, u.Email, u.PasswordHash, string(u.Role), u.Status, u.BalanceMicro, u.TOTPEnabled, s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.User{}, classifyDBErr(err)
	}
	u.CreatedAt = now
	u.UpdatedAt = now
	return u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (domain.User, error) {
	q := s.rebind(`SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users WHERE id = ?`)
	return scanUser(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	q := s.rebind(`SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users WHERE email = ?`)
	return scanUser(s.db.QueryRowContext(ctx, q, strings.ToLower(strings.TrimSpace(email))))
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanUser(sc rowScanner) (domain.User, error) {
	var (
		u      domain.User
		role   string
		ca, ua any
	)
	err := sc.Scan(&u.ID, &u.Email, &u.PasswordHash, &role, &u.Status, &u.BalanceMicro, &u.HeldMicro, &u.Version, &u.TOTPEnabled, &ca, &ua)
	if err == sql.ErrNoRows {
		return domain.User{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.User{}, err
	}
	u.Role = domain.UserRole(role)
	u.CreatedAt = parseSQLTime(ca)
	u.UpdatedAt = parseSQLTime(ua)
	return u, nil
}

func (s *Store) CreateSession(ctx context.Context, sess domain.Session) (domain.Session, error) {
	if sess.ID == "" {
		sess.ID = newID("ses")
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO sessions (id, user_id, token_hash, csrf_token, expires_at, ip_addr, user_agent, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q, sess.ID, sess.UserID, sess.TokenHash, sess.CSRFToken, s.nowParam(sess.ExpiresAt), sess.IPAddr, sess.UserAgent, s.nowParam(now)); err != nil {
		return domain.Session{}, classifyDBErr(err)
	}
	sess.CreatedAt = now
	return sess, nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	q := s.rebind(`SELECT id, user_id, token_hash, csrf_token, expires_at, ip_addr, user_agent, created_at FROM sessions WHERE token_hash = ?`)
	var (
		sess   domain.Session
		ea, ca any
	)
	err := s.db.QueryRowContext(ctx, q, tokenHash).Scan(&sess.ID, &sess.UserID, &sess.TokenHash, &sess.CSRFToken, &ea, &sess.IPAddr, &sess.UserAgent, &ca)
	if err == sql.ErrNoRows {
		return domain.Session{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Session{}, err
	}
	sess.ExpiresAt = parseSQLTime(ea)
	sess.CreatedAt = parseSQLTime(ca)
	return sess, nil
}

func (s *Store) DeleteSessionByTokenHash(ctx context.Context, tokenHash string) error {
	q := s.rebind(`DELETE FROM sessions WHERE token_hash = ?`)
	_, err := s.db.ExecContext(ctx, q, tokenHash)
	return err
}

func (s *Store) CreateAccessTier(ctx context.Context, t domain.AccessTier) (domain.AccessTier, error) {
	t.Slug = strings.ToLower(strings.TrimSpace(t.Slug))
	t.Name = strings.TrimSpace(t.Name)
	if t.Slug == "" || t.Name == "" {
		return domain.AccessTier{}, fmt.Errorf("%w: tier slug and name are required", domain.ErrInvalidConfig)
	}
	if t.ID == "" {
		t.ID = newID("tier")
	}
	if t.RPMLimit <= 0 {
		t.RPMLimit = 60
	}
	if t.MaxConcurrency <= 0 {
		t.MaxConcurrency = 5
	}
	if t.MaxAsyncTasks <= 0 {
		t.MaxAsyncTasks = 5
	}
	now := time.Now().UTC()
	allowedJSON := marshalStringSlice(t.AllowedModels, []string{"*"})
	q := s.rebind(`
		INSERT INTO access_tiers (id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q, t.ID, t.Slug, t.Name, allowedJSON, t.RPMLimit, t.MaxConcurrency, t.MaxAsyncTasks, t.IsDefault, t.SortOrder, s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.AccessTier{}, classifyDBErr(err)
	}
	return s.GetAccessTier(ctx, t.ID)
}

func (s *Store) UpdateAccessTier(ctx context.Context, t domain.AccessTier) (domain.AccessTier, error) {
	if _, err := s.GetAccessTier(ctx, t.ID); err != nil {
		return domain.AccessTier{}, err
	}
	if t.RPMLimit <= 0 {
		t.RPMLimit = 60
	}
	if t.MaxConcurrency <= 0 {
		t.MaxConcurrency = 5
	}
	if t.MaxAsyncTasks <= 0 {
		t.MaxAsyncTasks = 5
	}
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE access_tiers
		SET slug = ?, name = ?, allowed_models_json = ?, rpm_limit = ?, max_concurrency = ?, max_async_tasks = ?, is_default = ?, sort_order = ?, updated_at = ?
		WHERE id = ?
	`)
	if _, err := s.db.ExecContext(ctx, q, strings.ToLower(strings.TrimSpace(t.Slug)), strings.TrimSpace(t.Name),
		marshalStringSlice(t.AllowedModels, []string{"*"}), t.RPMLimit, t.MaxConcurrency, t.MaxAsyncTasks, t.IsDefault, t.SortOrder, s.nowParam(now), t.ID); err != nil {
		return domain.AccessTier{}, classifyDBErr(err)
	}
	return s.GetAccessTier(ctx, t.ID)
}

func (s *Store) GetAccessTier(ctx context.Context, id string) (domain.AccessTier, error) {
	q := s.rebind(`SELECT id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at FROM access_tiers WHERE id = ?`)
	return scanAccessTier(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) GetDefaultAccessTier(ctx context.Context) (domain.AccessTier, error) {
	q := `SELECT id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at FROM access_tiers ORDER BY is_default DESC, sort_order ASC, id ASC LIMIT 1`
	return scanAccessTier(s.db.QueryRowContext(ctx, q))
}

func (s *Store) ListAccessTiers(ctx context.Context) ([]domain.AccessTier, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at FROM access_tiers ORDER BY sort_order ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.AccessTier{}
	for rows.Next() {
		t, err := scanAccessTier(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func scanAccessTier(sc rowScanner) (domain.AccessTier, error) {
	var (
		t           domain.AccessTier
		allowedJSON string
		ca, ua      any
	)
	err := sc.Scan(&t.ID, &t.Slug, &t.Name, &allowedJSON, &t.RPMLimit, &t.MaxConcurrency, &t.MaxAsyncTasks, &t.IsDefault, &t.SortOrder, &ca, &ua)
	if err == sql.ErrNoRows {
		return domain.AccessTier{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AccessTier{}, err
	}
	t.AllowedModels = unmarshalStringSlice(allowedJSON, []string{"*"})
	t.CreatedAt = parseSQLTime(ca)
	t.UpdatedAt = parseSQLTime(ua)
	return t, nil
}

func (s *Store) UpsertUserTierOverride(ctx context.Context, ov domain.UserTierOverride) (domain.UserTierOverride, error) {
	if strings.TrimSpace(ov.UserID) == "" || strings.TrimSpace(ov.TierID) == "" {
		return domain.UserTierOverride{}, fmt.Errorf("%w: user_id and tier_id are required", domain.ErrInvalidConfig)
	}
	if ov.UpdatedBy == "" {
		ov.UpdatedBy = "admin"
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO user_tier_overrides (user_id, tier_id, rpm_limit_override, max_concurrency_override, max_async_tasks_override, bypass_rate_limits, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET
			tier_id = excluded.tier_id,
			rpm_limit_override = excluded.rpm_limit_override,
			max_concurrency_override = excluded.max_concurrency_override,
			max_async_tasks_override = excluded.max_async_tasks_override,
			bypass_rate_limits = excluded.bypass_rate_limits,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at
	`)
	if _, err := s.db.ExecContext(ctx, q, ov.UserID, ov.TierID, ov.RPMLimitOverride, ov.MaxConcurrencyOverride, ov.MaxAsyncTasksOverride, ov.BypassRateLimits, ov.UpdatedBy, s.nowParam(now)); err != nil {
		return domain.UserTierOverride{}, classifyDBErr(err)
	}
	ov.UpdatedAt = now
	return ov, nil
}

func (s *Store) GetUserTierOverride(ctx context.Context, userID string) (domain.UserTierOverride, bool, error) {
	q := s.rebind(`SELECT user_id, tier_id, rpm_limit_override, max_concurrency_override, max_async_tasks_override, bypass_rate_limits, updated_by, updated_at FROM user_tier_overrides WHERE user_id = ?`)
	var (
		ov     domain.UserTierOverride
		rpm    sql.NullInt64
		conc   sql.NullInt64
		asyncT sql.NullInt64
		ua     any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(userID)).Scan(&ov.UserID, &ov.TierID, &rpm, &conc, &asyncT, &ov.BypassRateLimits, &ov.UpdatedBy, &ua)
	if err == sql.ErrNoRows {
		return domain.UserTierOverride{}, false, nil
	}
	if err != nil {
		return domain.UserTierOverride{}, false, err
	}
	if rpm.Valid {
		v := int(rpm.Int64)
		ov.RPMLimitOverride = &v
	}
	if conc.Valid {
		v := int(conc.Int64)
		ov.MaxConcurrencyOverride = &v
	}
	if asyncT.Valid {
		v := int(asyncT.Int64)
		ov.MaxAsyncTasksOverride = &v
	}
	ov.UpdatedAt = parseSQLTime(ua)
	return ov, true, nil
}

func (s *Store) ResolveEffectiveUserLimits(ctx context.Context, userID string) (domain.EffectiveUserLimits, error) {
	ov, hasOv, err := s.GetUserTierOverride(ctx, userID)
	if err != nil {
		return domain.EffectiveUserLimits{}, err
	}
	var tier domain.AccessTier
	if hasOv {
		tier, err = s.GetAccessTier(ctx, ov.TierID)
		if err != nil {
			tier, err = s.GetDefaultAccessTier(ctx)
		}
	} else {
		tier, err = s.GetDefaultAccessTier(ctx)
	}
	if err != nil {
		return domain.EffectiveUserLimits{}, err
	}

	eff := domain.EffectiveUserLimits{
		TierID:           tier.ID,
		TierSlug:         tier.Slug,
		TierName:         tier.Name,
		AllowedModels:    tier.AllowedModels,
		BypassRateLimits: hasOv && ov.BypassRateLimits,
		RPMLimit:         tier.RPMLimit,
		MaxConcurrency:   tier.MaxConcurrency,
		MaxAsyncTasks:    tier.MaxAsyncTasks,
	}
	if hasOv {
		if ov.RPMLimitOverride != nil && *ov.RPMLimitOverride > 0 {
			eff.RPMLimit = *ov.RPMLimitOverride
		}
		if ov.MaxConcurrencyOverride != nil && *ov.MaxConcurrencyOverride > 0 {
			eff.MaxConcurrency = *ov.MaxConcurrencyOverride
		}
		if ov.MaxAsyncTasksOverride != nil && *ov.MaxAsyncTasksOverride > 0 {
			eff.MaxAsyncTasks = *ov.MaxAsyncTasksOverride
		}
	}
	if eff.BypassRateLimits {
		eff.RPMLimit = 0
		eff.MaxConcurrency = 0
		eff.MaxAsyncTasks = 0
	}
	return eff, nil
}

func (s *Store) CreateAPIKey(ctx context.Context, k domain.APIKey) (domain.APIKey, error) {
	if strings.TrimSpace(k.UserID) == "" || strings.TrimSpace(k.KeyHash) == "" || strings.TrimSpace(k.KeyPrefix) == "" {
		return domain.APIKey{}, fmt.Errorf("%w: user_id, key_prefix, and key_hash are required", domain.ErrInvalidConfig)
	}
	if k.BudgetMicro != nil && *k.BudgetMicro < 0 {
		return domain.APIKey{}, fmt.Errorf("%w: budget_micro cannot be negative", domain.ErrInvalidConfig)
	}
	if k.ID == "" {
		k.ID = newID("key")
	}
	if k.Status == "" {
		k.Status = "active"
	}
	now := time.Now().UTC()
	allowedJSON := marshalStringSlice(k.AllowedModels, []string{"*"})
	q := s.rebind(`
		INSERT INTO api_keys (id, user_id, name, key_prefix, key_hash, allowed_models_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q, k.ID, k.UserID, strings.TrimSpace(k.Name), k.KeyPrefix, k.KeyHash, allowedJSON,
		k.RPMLimit, k.MaxConcurrency, k.BudgetMicro, k.Status, s.nullableTimeParam(k.ExpiresAt), s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.APIKey{}, classifyDBErr(err)
	}
	return s.GetAPIKeyByHash(ctx, k.KeyHash)
}

func (s *Store) GetAPIKeyByID(ctx context.Context, id string) (domain.APIKey, error) {
	q := s.rebind(`
		SELECT id, user_id, name, key_prefix, key_hash, allowed_models_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, last_used_at, created_at, updated_at
		FROM api_keys WHERE id = ?
	`)
	return scanAPIKey(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) GetAPIKeyByHash(ctx context.Context, keyHash string) (domain.APIKey, error) {
	q := s.rebind(`
		SELECT id, user_id, name, key_prefix, key_hash, allowed_models_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, last_used_at, created_at, updated_at
		FROM api_keys WHERE key_hash = ?
	`)
	return scanAPIKey(s.db.QueryRowContext(ctx, q, keyHash))
}

func (s *Store) ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(userID) != "" {
		q := s.rebind(`SELECT id, user_id, name, key_prefix, key_hash, allowed_models_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, last_used_at, created_at, updated_at FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`)
		rows, err = s.db.QueryContext(ctx, q, strings.TrimSpace(userID))
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT id, user_id, name, key_prefix, key_hash, allowed_models_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, last_used_at, created_at, updated_at FROM api_keys ORDER BY created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) UpdateAPIKey(ctx context.Context, k domain.APIKey) (domain.APIKey, error) {
	if k.BudgetMicro != nil && *k.BudgetMicro < 0 {
		return domain.APIKey{}, fmt.Errorf("%w: budget_micro cannot be negative", domain.ErrInvalidConfig)
	}
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE api_keys
		SET name = ?, allowed_models_json = ?, rpm_limit = ?, max_concurrency = ?, budget_micro = ?, expires_at = ?, updated_at = ?
		WHERE id = ? AND user_id = ? AND status = 'active'
	`)
	res, err := s.db.ExecContext(ctx, q, strings.TrimSpace(k.Name), marshalStringSlice(k.AllowedModels, []string{"*"}),
		k.RPMLimit, k.MaxConcurrency, k.BudgetMicro, s.nullableTimeParam(k.ExpiresAt), s.nowParam(now), strings.TrimSpace(k.ID), strings.TrimSpace(k.UserID))
	if err != nil {
		return domain.APIKey{}, classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.APIKey{}, domain.ErrNotFound
	}
	return s.GetAPIKeyByID(ctx, k.ID)
}

func (s *Store) RevokeAPIKey(ctx context.Context, id string) error {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE api_keys SET status = 'revoked', updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) TouchAPIKeyLastUsed(ctx context.Context, id string) {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE api_keys SET last_used_at = ? WHERE id = ?`)
	_, _ = s.db.ExecContext(ctx, q, s.nowParam(now), id)
}

func scanAPIKey(sc rowScanner) (domain.APIKey, error) {
	var (
		k           domain.APIKey
		allowedJSON string
		rpm, conc   sql.NullInt64
		budget      sql.NullInt64
		ea, lu      any
		ca, ua      any
	)
	err := sc.Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &allowedJSON, &rpm, &conc, &budget, &k.HeldMicro, &k.SpentMicro, &k.Status, &ea, &lu, &ca, &ua)
	if err == sql.ErrNoRows {
		return domain.APIKey{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.APIKey{}, err
	}
	k.AllowedModels = unmarshalStringSlice(allowedJSON, []string{"*"})
	if rpm.Valid {
		v := int(rpm.Int64)
		k.RPMLimit = &v
	}
	if conc.Valid {
		v := int(conc.Int64)
		k.MaxConcurrency = &v
	}
	if budget.Valid {
		v := budget.Int64
		k.BudgetMicro = &v
	}
	k.ExpiresAt = parseNullableSQLTime(ea)
	k.LastUsedAt = parseNullableSQLTime(lu)
	k.CreatedAt = parseSQLTime(ca)
	k.UpdatedAt = parseSQLTime(ua)
	return k, nil
}
