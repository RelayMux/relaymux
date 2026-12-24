package store

import (
	"context"
	"database/sql"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) ScheduleStatusMaintenance(ctx context.Context, actor domain.Actor, site string, window domain.StatusMaintenance) (domain.StatusMaintenance, error) {
	window.Message = strings.TrimSpace(window.Message)
	if window.Component == "" || window.Message == "" || len(window.Message) > 1024 ||
		window.StartsAt <= 0 || window.EndsAt <= window.StartsAt || window.EndsAt-window.StartsAt > 7*24*60*60 {
		return window, domain.ErrInvalidConfig
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return window, err
	}
	defer tx.Rollback()
	window.ID = newID("maintenance")
	q := s.rebind(`INSERT INTO public_status_maintenance (id, site, component, starts_at, ends_at, message)
		SELECT ?, host, ?, ?, ?, ? FROM brand_configs WHERE host = ?`)
	res, err := tx.ExecContext(ctx, q, window.ID, window.Component, window.StartsAt, window.EndsAt, window.Message, site)
	if err := referenceAffected(res, err, domain.ErrNotFound); err != nil {
		return window, err
	}
	if err := s.audit(ctx, tx, actor, "status.schedule_maintenance", window.ID, map[string]any{"site": site, "window": window}); err != nil {
		return window, err
	}
	return window, tx.Commit()
}

func (s *Store) statusMaintenance(ctx context.Context, tx *sql.Tx, site string, since int64) ([]domain.StatusMaintenance, error) {
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id, component, starts_at, ends_at, message
		FROM public_status_maintenance WHERE site = ? AND ends_at > ? ORDER BY starts_at DESC`), site, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.StatusMaintenance{}
	for rows.Next() {
		var window domain.StatusMaintenance
		if err := rows.Scan(&window.ID, &window.Component, &window.StartsAt, &window.EndsAt, &window.Message); err != nil {
			return nil, err
		}
		out = append(out, window)
	}
	return out, rows.Err()
}
