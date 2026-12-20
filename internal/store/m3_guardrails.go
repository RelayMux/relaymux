package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

var errLegacyGuardrail = fmt.Errorf("%w: regex guardrail rules are deprecated; use keyword lists or external model guardrails", domain.ErrInvalidConfig)

func validateGuardrailRule(r *domain.GuardrailRule) error {
	r.Name = strings.TrimSpace(r.Name)
	r.Kind = strings.ToLower(strings.TrimSpace(r.Kind))
	r.Pattern = strings.TrimSpace(r.Pattern)
	r.Category = strings.TrimSpace(r.Category)
	r.Scope = strings.ToLower(strings.TrimSpace(r.Scope))
	r.Action = strings.ToLower(strings.TrimSpace(r.Action))
	if r.Name == "" || r.Pattern == "" {
		return fmt.Errorf("%w: guardrail rule name and pattern are required", domain.ErrInvalidConfig)
	}
	if r.Category == "" {
		r.Category = "general"
	}
	switch r.Kind {
	case "keyword":
	case "regex":
		return errLegacyGuardrail
	default:
		return fmt.Errorf("%w: rule kind must be keyword", domain.ErrInvalidConfig)
	}
	switch r.Scope {
	case "pre", "post", "both":
	default:
		return fmt.Errorf("%w: rule scope must be pre, post, or both", domain.ErrInvalidConfig)
	}
	switch r.Action {
	case "shadow", "enforce":
	default:
		return fmt.Errorf("%w: rule action must be shadow or enforce", domain.ErrInvalidConfig)
	}
	return nil
}

func (s *Store) CreateGuardrailRule(ctx context.Context, actor domain.Actor, r domain.GuardrailRule) (domain.GuardrailRule, error) {
	if err := validateGuardrailRule(&r); err != nil {
		return domain.GuardrailRule{}, err
	}
	if r.ID == "" {
		r.ID = newID("grl")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.GuardrailRule{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.insertGuardrailRule(ctx, tx, &r, time.Now().UTC()); err != nil {
		return domain.GuardrailRule{}, err
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "guardrails.rule.create", r.ID, r); err != nil {
			return domain.GuardrailRule{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.GuardrailRule{}, err
	}
	s.invalidateHot(hotRules)
	return s.GetGuardrailRule(ctx, r.ID)
}

func (s *Store) insertGuardrailRule(ctx context.Context, tx *sql.Tx, r *domain.GuardrailRule, now time.Time) error {
	r.CreatedAt, r.UpdatedAt = now, now
	stamp := s.nowParam(now)
	_, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO guardrail_rules (id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), r.ID, r.Name, r.Kind, r.Pattern, r.Category, r.Scope, r.Action, r.Enabled, stamp, stamp)
	return classifyDBErr(err)
}

// BatchCreateGuardrailRules imports one keyword per line in a single audited transaction.
func (s *Store) BatchCreateGuardrailRules(ctx context.Context, actor domain.Actor, lines string, template domain.GuardrailRule) ([]domain.GuardrailRule, error) {
	template.Kind, template.Name, template.Pattern = "keyword", "keyword", "keyword"
	if err := validateGuardrailRule(&template); err != nil {
		return nil, err
	}
	patterns := make([]string, 0)
	seen := make(map[string]bool)
	for line := range strings.SplitSeq(lines, "\n") {
		word := strings.TrimSpace(line)
		lower := strings.ToLower(word)
		if word == "" || seen[lower] {
			continue
		}
		if len(patterns) == 500 || len(word) > 4096 {
			return nil, fmt.Errorf("%w: import at most 500 keywords of up to 4096 bytes each", domain.ErrInvalidConfig)
		}
		patterns = append(patterns, word)
		seen[lower] = true
	}
	if len(patterns) == 0 {
		return nil, fmt.Errorf("%w: at least one keyword is required", domain.ErrInvalidConfig)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Serialize deduplication against concurrent inserts. SQLite uses a single connection.
	if s.driver == DriverPostgres {
		if _, err := tx.ExecContext(ctx, "LOCK TABLE guardrail_rules IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return nil, err
		}
	}
	clear(seen)
	rows, err := tx.QueryContext(ctx, "SELECT pattern FROM guardrail_rules WHERE kind = 'keyword'")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pattern string
		if err := rows.Scan(&pattern); err != nil {
			_ = rows.Close()
			return nil, err
		}
		seen[strings.ToLower(pattern)] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]domain.GuardrailRule, 0, len(patterns))
	ids := make([]string, 0, len(patterns))
	now := time.Now().UTC()
	for _, word := range patterns {
		if seen[strings.ToLower(word)] {
			continue
		}
		rule := template
		rule.ID, rule.Name, rule.Pattern = newID("grl"), word, word
		if err := s.insertGuardrailRule(ctx, tx, &rule, now); err != nil {
			return nil, err
		}
		out, ids = append(out, rule), append(ids, rule.ID)
	}
	if actor.UserID != "" && len(ids) > 0 {
		if err := s.audit(ctx, tx, actor, "guardrails.rule.batch_create", "guardrail_rules", map[string]any{"ids": ids}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateHot(hotRules)
	return out, nil
}

func (s *Store) UpdateGuardrailRule(ctx context.Context, actor domain.Actor, r domain.GuardrailRule) (domain.GuardrailRule, error) {
	r.ID = strings.TrimSpace(r.ID)
	if r.ID == "" {
		return domain.GuardrailRule{}, domain.ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.GuardrailRule{}, err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := scanGuardrailRule(tx.QueryRowContext(ctx, s.rebind(`
		SELECT id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at
		FROM guardrail_rules WHERE id = ?
	`), r.ID))
	if err != nil {
		return domain.GuardrailRule{}, err
	}
	if current.Kind == "regex" {
		if r.Enabled || !legacyFieldsMatch(current, r) {
			return domain.GuardrailRule{}, errLegacyGuardrail
		}
		r = current
		r.Enabled = false
	} else if err := validateGuardrailRule(&r); err != nil {
		return domain.GuardrailRule{}, err
	}
	now := s.nowParam(time.Now().UTC())
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE guardrail_rules
		SET name = ?, kind = ?, pattern = ?, category = ?, scope = ?, action = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`), r.Name, r.Kind, r.Pattern, r.Category, r.Scope, r.Action, r.Enabled, now, r.ID)
	if err != nil {
		return domain.GuardrailRule{}, classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.GuardrailRule{}, domain.ErrNotFound
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "guardrails.rule.update", r.ID, r); err != nil {
			return domain.GuardrailRule{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.GuardrailRule{}, err
	}
	s.invalidateHot(hotRules)
	return s.GetGuardrailRule(ctx, r.ID)
}

func legacyFieldsMatch(current, patch domain.GuardrailRule) bool {
	return (patch.Kind == "" || patch.Kind == current.Kind) &&
		(patch.Name == "" || patch.Name == current.Name) &&
		(patch.Pattern == "" || patch.Pattern == current.Pattern) &&
		(patch.Category == "" || patch.Category == current.Category) &&
		(patch.Scope == "" || patch.Scope == current.Scope) &&
		(patch.Action == "" || patch.Action == current.Action)
}

func (s *Store) DeleteGuardrailRule(ctx context.Context, actor domain.Actor, id string) error {
	id = strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM guardrail_rules WHERE id = ?`), id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "guardrails.rule.delete", id, map[string]any{"id": id}); err != nil {
			return err
		}
	}
	err = tx.Commit()
	if err == nil {
		s.invalidateHot(hotRules)
	}
	return err
}

func (s *Store) GetGuardrailRule(ctx context.Context, id string) (domain.GuardrailRule, error) {
	q := s.rebind(`
		SELECT id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at
		FROM guardrail_rules WHERE id = ?
	`)
	return scanGuardrailRule(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListGuardrailRules(ctx context.Context, enabledOnly bool) ([]domain.GuardrailRule, error) {
	return readHotConfig(ctx, s.hot, hotRules, hotKey{option: enabledOnly}, slices.Clone[[]domain.GuardrailRule], func() ([]domain.GuardrailRule, error) {
		return s.listGuardrailRules(ctx, enabledOnly)
	})
}

func (s *Store) listGuardrailRules(ctx context.Context, enabledOnly bool) ([]domain.GuardrailRule, error) {
	q := `SELECT id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at FROM guardrail_rules`
	if enabledOnly {
		if s.driver == DriverPostgres {
			q += ` WHERE enabled = TRUE`
		} else {
			q += ` WHERE enabled = 1`
		}
	}
	q += ` ORDER BY created_at ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.GuardrailRule{}
	for rows.Next() {
		r, err := scanGuardrailRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanGuardrailRule(sc rowScanner) (domain.GuardrailRule, error) {
	var (
		r      domain.GuardrailRule
		ca, ua any
	)
	if err := sc.Scan(&r.ID, &r.Name, &r.Kind, &r.Pattern, &r.Category, &r.Scope, &r.Action, &r.Enabled, &ca, &ua); err != nil {
		if err == sql.ErrNoRows {
			return domain.GuardrailRule{}, domain.ErrNotFound
		}
		return domain.GuardrailRule{}, err
	}
	r.CreatedAt = parseSQLTime(ca)
	r.UpdatedAt = parseSQLTime(ua)
	return r, nil
}
