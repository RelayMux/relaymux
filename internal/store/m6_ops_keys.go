package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) insertAPIKeyTx(ctx context.Context, tx *sql.Tx, k domain.APIKey, now time.Time) (domain.APIKey, error) {
	if strings.TrimSpace(k.UserID) == "" || strings.TrimSpace(k.KeyHash) == "" || strings.TrimSpace(k.KeyPrefix) == "" {
		return domain.APIKey{}, fmt.Errorf("%w: user_id, key_prefix, and key_hash are required", domain.ErrInvalidConfig)
	}
	if k.BudgetMicro != nil && *k.BudgetMicro < 0 {
		return domain.APIKey{}, fmt.Errorf("%w: budget_micro cannot be negative", domain.ErrInvalidConfig)
	}
	allowedIPs, err := domain.NormalizeAllowedIPs(k.AllowedIPs)
	if err != nil {
		return domain.APIKey{}, err
	}
	if k.ID == "" {
		k.ID = newID("key")
	}
	if k.Status == "" {
		k.Status = domain.APIKeyStatusActive
	}
	k.Name = strings.TrimSpace(k.Name)
	allowedJSON := marshalStringSlice(k.AllowedModels, []string{"*"})
	ciphertext := ""
	if strings.TrimSpace(k.RawSecret) != "" {
		var encErr error
		ciphertext, encErr = s.encryptSecret(k.RawSecret)
		if encErr != nil {
			return domain.APIKey{}, fmt.Errorf("encrypt api key secret: %w", encErr)
		}
	}
	q := s.rebind(`
		INSERT INTO api_keys (id, user_id, name, key_prefix, key_hash, key_ciphertext, allowed_models_json, allowed_ips_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, ?, ?, ?, ?)
	`)
	if _, err := tx.ExecContext(ctx, q, k.ID, k.UserID, k.Name, k.KeyPrefix, k.KeyHash, ciphertext, allowedJSON, marshalStringSlice(allowedIPs, []string{}),
		k.RPMLimit, k.MaxConcurrency, k.BudgetMicro, k.Status, s.nullableTimeParam(k.ExpiresAt), s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.APIKey{}, classifyDBErr(err)
	}
	k.RawSecret = ""
	k.Copyable = ciphertext != "" && k.Status != domain.APIKeyStatusRevoked
	k.AllowedModels = unmarshalStringSlice(allowedJSON, []string{"*"})
	k.AllowedIPs = allowedIPs
	k.CreatedAt = now
	k.UpdatedAt = now
	return k, nil
}

func (s *Store) CreateAPIKey(ctx context.Context, k domain.APIKey) (domain.APIKey, error) {
	now := time.Now().UTC()
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.APIKey{}, err
	}
	defer tx.Rollback()
	if _, err := s.insertAPIKeyTx(ctx, tx, k, now); err != nil {
		return domain.APIKey{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.APIKey{}, err
	}
	s.invalidateHot(hotAuthKey)
	return s.GetAPIKeyByHash(ctx, k.KeyHash)
}

const apiKeySelectCols = `id, user_id, name, key_prefix, key_hash, CASE WHEN key_ciphertext <> '' THEN 1 ELSE 0 END, allowed_models_json, allowed_ips_json, rpm_limit, max_concurrency, budget_micro, held_micro, spent_micro, status, expires_at, last_used_at, created_at, updated_at`

func (s *Store) GetAPIKeyByID(ctx context.Context, id string) (domain.APIKey, error) {
	q := s.rebind(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE id = ?`)
	return scanAPIKey(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) GetAPIKeyByHash(ctx context.Context, keyHash string) (domain.APIKey, error) {
	q := s.rebind(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE key_hash = ?`)
	return scanAPIKey(s.db.QueryRowContext(ctx, q, keyHash))
}

// GetAuthAPIKeyByHash returns a cached read-only projection for data-plane authentication.
// Mutable accounting columns (held_micro, spent_micro, last_used_at) and key_ciphertext are omitted.
func (s *Store) GetAuthAPIKeyByHash(ctx context.Context, keyHash string) (domain.APIKey, error) {
	return readHotConfig(ctx, s.hot, hotAuthKey, hotKey{id: keyHash}, cloneHotAPIKey, func() (domain.APIKey, error) {
		q := s.rebind(`SELECT id, user_id, name, key_prefix, key_hash, allowed_models_json, allowed_ips_json, rpm_limit, max_concurrency, budget_micro, status, expires_at, created_at, updated_at FROM api_keys WHERE key_hash = ?`)
		var (
			k                           domain.APIKey
			allowedJSON, allowedIPsJSON string
			rpm, conc, budget           sql.NullInt64
			ea, ca, ua                  any
		)
		err := s.db.QueryRowContext(ctx, q, keyHash).Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &allowedJSON, &allowedIPsJSON, &rpm, &conc, &budget, &k.Status, &ea, &ca, &ua)
		if err == sql.ErrNoRows {
			return domain.APIKey{}, domain.ErrNotFound
		}
		if err != nil {
			return domain.APIKey{}, err
		}
		k.AllowedModels = unmarshalStringSlice(allowedJSON, []string{"*"})
		k.AllowedIPs = unmarshalStrictStringSlice(allowedIPsJSON)
		if len(k.AllowedIPs) == 0 && allowedIPsJSON != "[]" {
			return domain.APIKey{}, fmt.Errorf("%w: corrupt API key allowlist", domain.ErrInvalidConfig)
		}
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
		k.CreatedAt = parseSQLTime(ca)
		k.UpdatedAt = parseSQLTime(ua)
		return k, nil
	})
}

func (s *Store) ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(userID) != "" {
		q := s.rebind(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`)
		rows, err = s.db.QueryContext(ctx, q, strings.TrimSpace(userID))
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT `+apiKeySelectCols+` FROM api_keys ORDER BY created_at DESC`)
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

// UpdateAPIKey keeps paused ("disabled") keys editable while revoked keys remain immutable.
func (s *Store) UpdateAPIKey(ctx context.Context, k domain.APIKey) (domain.APIKey, error) {
	if strings.TrimSpace(k.UserID) == "" {
		return domain.APIKey{}, domain.ErrNotFound
	}
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.APIKey{}, err
	}
	defer tx.Rollback()
	updated, err := s.updateAPIKey(ctx, tx, k, strings.TrimSpace(k.UserID))
	if err != nil {
		return domain.APIKey{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.APIKey{}, err
	}
	s.invalidateHot(hotAuthKey)
	return updated, nil
}

// AdminUpdateAPIKey updates a key and writes its audit entry in the same transaction.
func (s *Store) AdminUpdateAPIKey(ctx context.Context, actor domain.Actor, k domain.APIKey) (domain.APIKey, error) {
	tx, err := s.beginLedgerWrite(ctx)
	if err != nil {
		return domain.APIKey{}, err
	}
	defer func() { _ = tx.Rollback() }()
	updated, err := s.updateAPIKey(ctx, tx, k, "")
	if errors.Is(err, domain.ErrNotFound) {
		current, getErr := s.getAPIKeyForUpdateTx(ctx, tx, k.ID, "")
		if getErr != nil {
			return domain.APIKey{}, getErr
		}
		if current.Status == domain.APIKeyStatusRevoked {
			return domain.APIKey{}, fmt.Errorf("%w: revoked API key is immutable", domain.ErrConflict)
		}
		return domain.APIKey{}, domain.ErrConflict
	}
	if err != nil {
		return domain.APIKey{}, err
	}
	if err := s.audit(ctx, tx, actor, "api_key.update", updated.ID, map[string]any{"allowed_ips": updated.AllowedIPs}); err != nil {
		return domain.APIKey{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.APIKey{}, err
	}
	s.invalidateHot(hotAuthKey)
	return updated, nil
}

func (s *Store) updateAPIKey(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, k domain.APIKey, ownerID string) (domain.APIKey, error) {
	if k.BudgetMicro != nil && *k.BudgetMicro < 0 {
		return domain.APIKey{}, fmt.Errorf("%w: budget_micro cannot be negative", domain.ErrInvalidConfig)
	}
	var allowedIPsJSON any
	// Existing callers can omit the list. An explicit empty list clears it.
	if k.AllowedIPs != nil {
		allowedIPs, err := domain.NormalizeAllowedIPs(k.AllowedIPs)
		if err != nil {
			return domain.APIKey{}, err
		}
		allowedIPsJSON = marshalStringSlice(allowedIPs, []string{})
	}
	q := `
		UPDATE api_keys
		SET name = ?, allowed_models_json = ?, allowed_ips_json = COALESCE(?, allowed_ips_json), rpm_limit = ?, max_concurrency = ?, budget_micro = ?, expires_at = ?, updated_at = ?
		WHERE id = ? AND status IN ('active', 'disabled')`
	args := []any{strings.TrimSpace(k.Name), marshalStringSlice(k.AllowedModels, []string{"*"}), allowedIPsJSON,
		k.RPMLimit, k.MaxConcurrency, k.BudgetMicro, s.nullableTimeParam(k.ExpiresAt), s.nowParam(time.Now().UTC()), strings.TrimSpace(k.ID)}
	if ownerID != "" {
		q += ` AND user_id = ?`
		args = append(args, ownerID)
	}
	q += ` RETURNING ` + apiKeySelectCols
	updated, err := scanAPIKey(db.QueryRowContext(ctx, s.rebind(q), args...))
	if err != nil {
		return domain.APIKey{}, classifyDBErr(err)
	}
	return updated, nil
}

func (s *Store) RevokeAPIKey(ctx context.Context, id string) error {
	now := time.Now().UTC()
	q := s.rebind(`UPDATE api_keys SET status = 'revoked', key_ciphertext = '', updated_at = ? WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, s.nowParam(now), strings.TrimSpace(id))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	s.invalidateHot(hotAuthKey)
	return nil
}

// GetOwnedAPIKeySecret decrypts and returns the raw API key for the owning user.
// Revoked keys return ErrConflict; legacy keys created without ciphertext return ErrNotFound.
func (s *Store) GetOwnedAPIKeySecret(ctx context.Context, userID, keyID string) (string, error) {
	userID = strings.TrimSpace(userID)
	keyID = strings.TrimSpace(keyID)
	if userID == "" || keyID == "" {
		return "", domain.ErrNotFound
	}
	q := s.rebind(`SELECT status, key_ciphertext FROM api_keys WHERE id = ? AND user_id = ?`)
	var status, ciphertext string
	if err := s.db.QueryRowContext(ctx, q, keyID, userID).Scan(&status, &ciphertext); err != nil {
		if err == sql.ErrNoRows {
			return "", domain.ErrNotFound
		}
		return "", err
	}
	if status == domain.APIKeyStatusRevoked {
		return "", fmt.Errorf("%w: revoked API key secret is unavailable", domain.ErrConflict)
	}
	if strings.TrimSpace(ciphertext) == "" {
		return "", fmt.Errorf("%w: API key secret was not stored", domain.ErrNotFound)
	}
	plain, err := s.decryptSecret(ciphertext)
	if err != nil {
		return "", fmt.Errorf("decrypt api key secret: %w", err)
	}
	return plain, nil
}

func scanAPIKey(sc rowScanner) (domain.APIKey, error) {
	var (
		k                           domain.APIKey
		hasCipher                   int
		allowedJSON, allowedIPsJSON string
		rpm, conc                   sql.NullInt64
		budget                      sql.NullInt64
		ea, lu                      any
		ca, ua                      any
	)
	err := sc.Scan(&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &hasCipher, &allowedJSON, &allowedIPsJSON, &rpm, &conc, &budget, &k.HeldMicro, &k.SpentMicro, &k.Status, &ea, &lu, &ca, &ua)
	if err == sql.ErrNoRows {
		return domain.APIKey{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.APIKey{}, err
	}
	k.Copyable = hasCipher == 1 && k.Status != domain.APIKeyStatusRevoked
	k.AllowedModels = unmarshalStringSlice(allowedJSON, []string{"*"})
	k.AllowedIPs = unmarshalStrictStringSlice(allowedIPsJSON)
	// Only the canonical empty array written by the store or migration is unrestricted.
	if len(k.AllowedIPs) == 0 && allowedIPsJSON != "[]" {
		return domain.APIKey{}, fmt.Errorf("%w: corrupt API key allowlist", domain.ErrInvalidConfig)
	}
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

func normalizeAPIKeyTransitionStatus(raw string) (string, error) {
	status := strings.ToLower(strings.TrimSpace(raw))
	if status != domain.APIKeyStatusActive && status != domain.APIKeyStatusDisabled {
		return "", fmt.Errorf("%w: status must be active or disabled", domain.ErrInvalidConfig)
	}
	return status, nil
}

func (s *Store) getAPIKeyForUpdateTx(ctx context.Context, tx *sql.Tx, id, ownerUserID string) (domain.APIKey, error) {
	q := s.rebind(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE id = ?`)
	args := []any{strings.TrimSpace(id)}
	if ownerUserID != "" {
		q = s.rebind(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE id = ? AND user_id = ?`)
		args = append(args, ownerUserID)
	}
	if s.driver == DriverPostgres {
		q += ` FOR UPDATE`
	}
	return scanAPIKey(tx.QueryRowContext(ctx, q, args...))
}

// SetOwnedAPIKeyStatus atomically pauses or resumes a key only when owned by userID.
// Revoked keys are terminal and return domain.ErrConflict.
func (s *Store) SetOwnedAPIKeyStatus(ctx context.Context, userID, keyID, status string) (domain.APIKey, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return domain.APIKey{}, domain.ErrNotFound
	}
	return s.transitionAPIKeyStatus(ctx, domain.Actor{}, keyID, userID, status, false)
}

// AdminSetAPIKeyStatus atomically pauses or resumes any key and writes the audit row in the same transaction.
// Revoked keys are terminal and return domain.ErrConflict.
func (s *Store) AdminSetAPIKeyStatus(ctx context.Context, actor domain.Actor, keyID, status string) (domain.APIKey, error) {
	return s.transitionAPIKeyStatus(ctx, actor, keyID, "", status, true)
}

func (s *Store) transitionAPIKeyStatus(ctx context.Context, actor domain.Actor, keyID, ownerUserID, rawStatus string, audited bool) (domain.APIKey, error) {
	target, err := normalizeAPIKeyTransitionStatus(rawStatus)
	if err != nil {
		return domain.APIKey{}, err
	}
	keyID = strings.TrimSpace(keyID)
	ownerUserID = strings.TrimSpace(ownerUserID)
	if keyID == "" {
		return domain.APIKey{}, domain.ErrNotFound
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.APIKey{}, err
	}
	defer func() { _ = tx.Rollback() }()

	current, err := s.getAPIKeyForUpdateTx(ctx, tx, keyID, ownerUserID)
	if err != nil {
		return domain.APIKey{}, err
	}
	if current.Status == domain.APIKeyStatusRevoked {
		return domain.APIKey{}, fmt.Errorf("%w: revoked API key status is terminal", domain.ErrConflict)
	}
	if current.Status != domain.APIKeyStatusActive && current.Status != domain.APIKeyStatusDisabled {
		return domain.APIKey{}, fmt.Errorf("%w: API key status %q cannot change", domain.ErrConflict, current.Status)
	}

	now := time.Now().UTC()
	var (
		q    string
		args []any
	)
	if ownerUserID != "" {
		q = s.rebind(`
			UPDATE api_keys SET status = ?, updated_at = ?
			WHERE id = ? AND user_id = ? AND status IN ('active', 'disabled')
		`)
		args = []any{target, s.nowParam(now), keyID, ownerUserID}
	} else {
		q = s.rebind(`
			UPDATE api_keys SET status = ?, updated_at = ?
			WHERE id = ? AND status IN ('active', 'disabled')
		`)
		args = []any{target, s.nowParam(now), keyID}
	}
	res, err := tx.ExecContext(ctx, q, args...)
	if err != nil {
		return domain.APIKey{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return domain.APIKey{}, err
	}
	if n == 0 {
		latest, getErr := s.getAPIKeyForUpdateTx(ctx, tx, keyID, ownerUserID)
		if getErr != nil {
			return domain.APIKey{}, getErr
		}
		if latest.Status == domain.APIKeyStatusRevoked {
			return domain.APIKey{}, fmt.Errorf("%w: revoked API key status is terminal", domain.ErrConflict)
		}
		return domain.APIKey{}, fmt.Errorf("%w: API key status changed concurrently", domain.ErrConflict)
	}
	if audited {
		if err := s.audit(ctx, tx, actor, "api_key.status.update", current.ID, map[string]any{
			"status":          target,
			"previous_status": current.Status,
		}); err != nil {
			return domain.APIKey{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.APIKey{}, err
	}
	s.invalidateHot(hotAuthKey)
	current.Status = target
	current.UpdatedAt = now
	return current, nil
}
