package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func normalizeAnnouncement(a *domain.Announcement) {
	a.ID = strings.TrimSpace(a.ID)
	a.Title = strings.TrimSpace(a.Title)
	a.Body = strings.TrimSpace(a.Body)
	a.Level = strings.ToLower(strings.TrimSpace(a.Level))
	if a.Level == "" {
		a.Level = "info"
	}
	if a.StartsAt != nil {
		t := a.StartsAt.UTC()
		a.StartsAt = &t
	}
	if a.EndsAt != nil {
		t := a.EndsAt.UTC()
		a.EndsAt = &t
	}
}

func scanAnnouncement(sc rowScanner) (domain.Announcement, error) {
	var (
		a                  domain.Announcement
		startsAt, endsAt   any
		createdAt, updated any
	)
	err := sc.Scan(&a.ID, &a.Title, &a.Body, &a.Level, &a.Pinned, &a.Enabled,
		&startsAt, &endsAt, &a.CreatedBy, &createdAt, &updated)
	if err == sql.ErrNoRows {
		return domain.Announcement{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Announcement{}, err
	}
	a.StartsAt = parseNullableSQLTime(startsAt)
	a.EndsAt = parseNullableSQLTime(endsAt)
	a.CreatedAt = parseSQLTime(createdAt)
	a.UpdatedAt = parseSQLTime(updated)
	return a, nil
}

const announcementColumns = `id, title, body, level, pinned, enabled, starts_at, ends_at, created_by, created_at, updated_at`

func (s *Store) ListAnnouncements(ctx context.Context, activeOnly bool, now time.Time) ([]domain.Announcement, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	q := `SELECT ` + announcementColumns + ` FROM announcements`
	args := []any{}
	if activeOnly {
		enabledCond := "enabled = 1"
		if s.driver == DriverPostgres {
			enabledCond = "enabled = TRUE"
		}
		q += ` WHERE ` + enabledCond + ` AND (starts_at IS NULL OR starts_at <= ?) AND (ends_at IS NULL OR ends_at > ?)`
		nowParam := s.nowParam(now.UTC())
		args = append(args, nowParam, nowParam)
	}
	q += ` ORDER BY pinned DESC, created_at DESC, id DESC`
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.Announcement{}
	for rows.Next() {
		a, err := scanAnnouncement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAnnouncement(ctx context.Context, id string) (domain.Announcement, error) {
	q := s.rebind(`SELECT ` + announcementColumns + ` FROM announcements WHERE id = ?`)
	return scanAnnouncement(s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)))
}

func (s *Store) CreateAnnouncement(ctx context.Context, actor domain.Actor, a domain.Announcement) (domain.Announcement, error) {
	normalizeAnnouncement(&a)
	if err := a.Validate(); err != nil {
		return domain.Announcement{}, err
	}
	if a.ID == "" {
		a.ID = newID("ann")
	}
	if strings.TrimSpace(a.CreatedBy) == "" {
		if actor.UserID != "" {
			a.CreatedBy = actor.UserID
		} else {
			a.CreatedBy = "admin"
		}
	}
	now := time.Now().UTC()
	a.CreatedAt, a.UpdatedAt = now, now
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Announcement{}, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, s.rebind(`
		INSERT INTO announcements (`+announcementColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), a.ID, a.Title, a.Body, a.Level, a.Pinned, a.Enabled,
		s.nullableTimeParam(a.StartsAt), s.nullableTimeParam(a.EndsAt),
		a.CreatedBy, s.nowParam(now), s.nowParam(now))
	if err != nil {
		return domain.Announcement{}, classifyDBErr(err)
	}
	if err := s.audit(ctx, tx, actor, "announcement.create", a.ID, map[string]any{
		"title": a.Title, "level": a.Level, "pinned": a.Pinned, "enabled": a.Enabled,
	}); err != nil {
		return domain.Announcement{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Announcement{}, err
	}
	return a, nil
}

func (s *Store) UpdateAnnouncement(ctx context.Context, actor domain.Actor, a domain.Announcement) (domain.Announcement, error) {
	normalizeAnnouncement(&a)
	if a.ID == "" {
		return domain.Announcement{}, domain.ErrNotFound
	}
	if err := a.Validate(); err != nil {
		return domain.Announcement{}, err
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Announcement{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`
		UPDATE announcements
		SET title = ?, body = ?, level = ?, pinned = ?, enabled = ?, starts_at = ?, ends_at = ?, updated_at = ?
		WHERE id = ?
	`), a.Title, a.Body, a.Level, a.Pinned, a.Enabled,
		s.nullableTimeParam(a.StartsAt), s.nullableTimeParam(a.EndsAt), s.nowParam(now), a.ID)
	if err != nil {
		return domain.Announcement{}, classifyDBErr(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return domain.Announcement{}, err
	} else if n == 0 {
		return domain.Announcement{}, domain.ErrNotFound
	}
	if err := s.audit(ctx, tx, actor, "announcement.update", a.ID, map[string]any{
		"title": a.Title, "level": a.Level, "pinned": a.Pinned, "enabled": a.Enabled,
	}); err != nil {
		return domain.Announcement{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Announcement{}, err
	}
	return s.GetAnnouncement(ctx, a.ID)
}

func (s *Store) DeleteAnnouncement(ctx context.Context, actor domain.Actor, id string) error {
	id = strings.TrimSpace(id)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM announcements WHERE id = ?`), id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return domain.ErrNotFound
	}
	if err := s.audit(ctx, tx, actor, "announcement.delete", id, map[string]any{"id": id}); err != nil {
		return err
	}
	return tx.Commit()
}
