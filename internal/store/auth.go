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

func (s *Store) insertUserTx(ctx context.Context, tx *sql.Tx, u domain.User, now time.Time) (domain.User, error) {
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
	q := s.rebind(`
		INSERT INTO users (id, email, password_hash, role, status, balance_micro, held_micro, version, totp_secret_enc, totp_enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 0, 0, '', ?, ?, ?)
	`)
	if _, err := tx.ExecContext(ctx, q, u.ID, u.Email, u.PasswordHash, string(u.Role), u.Status, u.BalanceMicro, u.TOTPEnabled, s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.User{}, classifyDBErr(err)
	}
	u.CreatedAt = now
	u.UpdatedAt = now
	return u, nil
}

func (s *Store) ensureAccessTierExistsTx(ctx context.Context, tx *sql.Tx, tierID string) (string, error) {
	trimmed := strings.TrimSpace(tierID)
	if trimmed == "" {
		return "", nil
	}
	var existing string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM access_tiers WHERE id = ?`), trimmed).Scan(&existing); err != nil {
		if err == sql.ErrNoRows {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	return existing, nil
}

func (s *Store) CreateUser(ctx context.Context, u domain.User) (domain.User, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()
	created, err := s.insertUserTx(ctx, tx, u, now)
	if err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	s.invalidateHot(hotAuthUser)
	return created, nil
}

// CreateUserWithTier atomically creates a user and binds an initial access_tier override in one transaction.
func (s *Store) CreateUserWithTier(ctx context.Context, u domain.User, tierID, updatedBy string) (domain.User, error) {
	tierID = strings.TrimSpace(tierID)
	if tierID == "" {
		return s.CreateUser(ctx, u)
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := s.ensureAccessTierExistsTx(ctx, tx, tierID); err != nil {
		return domain.User{}, err
	}
	created, err := s.insertUserTx(ctx, tx, u, now)
	if err != nil {
		return domain.User{}, err
	}
	if _, err := s.upsertUserTierOverrideTx(ctx, tx, domain.UserTierOverride{
		UserID:    created.ID,
		TierID:    tierID,
		UpdatedBy: updatedBy,
	}, now); err != nil {
		return domain.User{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.User{}, err
	}
	s.invalidateHot(hotAuthUser, hotUserTierOverride)
	return created, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (domain.User, error) {
	q := s.rebind(`SELECT id, email, password_hash, role, status, balance_micro, held_micro, version, totp_enabled, created_at, updated_at FROM users WHERE id = ?`)
	return scanUser(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

// GetAuthUserByID returns a cached read-only identity projection for API key authentication.
// Financial columns (balance_micro, held_micro, version) and password_hash are intentionally omitted.
func (s *Store) GetAuthUserByID(ctx context.Context, id string) (domain.User, error) {
	trimmed := strings.TrimSpace(id)
	return readHotConfig(ctx, s.hot, hotAuthUser, hotKey{id: trimmed}, nil, func() (domain.User, error) {
		q := s.rebind(`SELECT id, email, role, status, totp_enabled, created_at, updated_at FROM users WHERE id = ?`)
		var (
			u      domain.User
			role   string
			ca, ua any
		)
		err := s.db.QueryRowContext(ctx, q, trimmed).Scan(&u.ID, &u.Email, &role, &u.Status, &u.TOTPEnabled, &ca, &ua)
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
	})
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
	s.invalidateHot(hotAccessTier)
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
	s.invalidateHot(hotAccessTier)
	return s.GetAccessTier(ctx, t.ID)
}

func (s *Store) GetAccessTier(ctx context.Context, id string) (domain.AccessTier, error) {
	trimmed := strings.TrimSpace(id)
	return readHotConfig(ctx, s.hot, hotAccessTier, hotKey{id: trimmed}, cloneHotAccessTier, func() (domain.AccessTier, error) {
		q := s.rebind(`SELECT id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at FROM access_tiers WHERE id = ?`)
		return scanAccessTier(s.db.QueryRowContext(ctx, q, trimmed))
	})
}

func (s *Store) GetDefaultAccessTier(ctx context.Context) (domain.AccessTier, error) {
	return readHotConfig(ctx, s.hot, hotAccessTier, hotKey{option: true}, cloneHotAccessTier, func() (domain.AccessTier, error) {
		q := `SELECT id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order, created_at, updated_at FROM access_tiers ORDER BY is_default DESC, sort_order ASC, id ASC LIMIT 1`
		return scanAccessTier(s.db.QueryRowContext(ctx, q))
	})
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

func (s *Store) upsertUserTierOverrideTx(ctx context.Context, tx *sql.Tx, ov domain.UserTierOverride, now time.Time) (domain.UserTierOverride, error) {
	if strings.TrimSpace(ov.UserID) == "" || strings.TrimSpace(ov.TierID) == "" {
		return domain.UserTierOverride{}, fmt.Errorf("%w: user_id and tier_id are required", domain.ErrInvalidConfig)
	}
	if ov.UpdatedBy == "" {
		ov.UpdatedBy = "admin"
	}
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
	if _, err := tx.ExecContext(ctx, q, ov.UserID, ov.TierID, ov.RPMLimitOverride, ov.MaxConcurrencyOverride, ov.MaxAsyncTasksOverride, ov.BypassRateLimits, ov.UpdatedBy, s.nowParam(now)); err != nil {
		return domain.UserTierOverride{}, classifyDBErr(err)
	}
	ov.UpdatedAt = now
	return ov, nil
}

func (s *Store) UpsertUserTierOverride(ctx context.Context, ov domain.UserTierOverride) (domain.UserTierOverride, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.UserTierOverride{}, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, err := s.upsertUserTierOverrideTx(ctx, tx, ov, now)
	if err != nil {
		return domain.UserTierOverride{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.UserTierOverride{}, err
	}
	s.invalidateHot(hotUserTierOverride)
	return updated, nil
}

func (s *Store) GetUserTierOverride(ctx context.Context, userID string) (domain.UserTierOverride, bool, error) {
	trimmed := strings.TrimSpace(userID)
	hit, err := readHotConfig(ctx, s.hot, hotUserTierOverride, hotKey{id: trimmed}, cloneHotUserTierOverride, func() (cachedUserTierOverride, error) {
		q := s.rebind(`SELECT user_id, tier_id, rpm_limit_override, max_concurrency_override, max_async_tasks_override, bypass_rate_limits, updated_by, updated_at FROM user_tier_overrides WHERE user_id = ?`)
		var (
			ov     domain.UserTierOverride
			rpm    sql.NullInt64
			conc   sql.NullInt64
			asyncT sql.NullInt64
			ua     any
		)
		err := s.db.QueryRowContext(ctx, q, trimmed).Scan(&ov.UserID, &ov.TierID, &rpm, &conc, &asyncT, &ov.BypassRateLimits, &ov.UpdatedBy, &ua)
		if err == sql.ErrNoRows {
			return cachedUserTierOverride{found: false}, nil
		}
		if err != nil {
			return cachedUserTierOverride{}, err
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
		return cachedUserTierOverride{found: true, ov: ov}, nil
	})
	if err != nil {
		return domain.UserTierOverride{}, false, err
	}
	return hit.ov, hit.found, nil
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
