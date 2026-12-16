package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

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
		// Go regexp uses linear-time RE2 (zero ReDoS); reject invalid patterns on save.
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("%w: invalid RE2 regex pattern: %v", domain.ErrInvalidConfig, err)
		}
	default:
		return fmt.Errorf("%w: rule kind must be keyword or regex", domain.ErrInvalidConfig)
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
	now := s.nowParam(time.Now().UTC())
	if _, err := tx.ExecContext(ctx, s.rebind(`
		INSERT INTO guardrail_rules (id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), r.ID, r.Name, r.Kind, r.Pattern, r.Category, r.Scope, r.Action, r.Enabled, now, now); err != nil {
		return domain.GuardrailRule{}, classifyDBErr(err)
	}
	if actor.UserID != "" {
		if err := s.audit(ctx, tx, actor, "guardrails.rule.create", r.ID, r); err != nil {
			return domain.GuardrailRule{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.GuardrailRule{}, err
	}
	return s.GetGuardrailRule(ctx, r.ID)
}

func (s *Store) UpdateGuardrailRule(ctx context.Context, actor domain.Actor, r domain.GuardrailRule) (domain.GuardrailRule, error) {
	r.ID = strings.TrimSpace(r.ID)
	if r.ID == "" {
		return domain.GuardrailRule{}, domain.ErrNotFound
	}
	if err := validateGuardrailRule(&r); err != nil {
		return domain.GuardrailRule{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.GuardrailRule{}, err
	}
	defer func() { _ = tx.Rollback() }()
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
	return s.GetGuardrailRule(ctx, r.ID)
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
	return tx.Commit()
}

func (s *Store) GetGuardrailRule(ctx context.Context, id string) (domain.GuardrailRule, error) {
	q := s.rebind(`
		SELECT id, name, kind, pattern, category, scope, action, enabled, created_at, updated_at
		FROM guardrail_rules WHERE id = ?
	`)
	return scanGuardrailRule(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) ListGuardrailRules(ctx context.Context, enabledOnly bool) ([]domain.GuardrailRule, error) {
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
