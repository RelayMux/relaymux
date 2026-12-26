package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// AdminStatusIncident is the operator view of a persisted status incident across sites.
type AdminStatusIncident struct {
	ID        string `json:"id"`
	Site      string `json:"site"`
	Component string `json:"component"`
	State     string `json:"state"`
	StartsAt  int64  `json:"starts_at"`
	EndsAt    int64  `json:"ends_at"`
}

// ListAdminStatusIncidents returns status incidents ordered open-first then newest first.
func (s *Store) ListAdminStatusIncidents(ctx context.Context, site string, openOnly bool) ([]AdminStatusIncident, error) {
	var clauses []string
	var args []any
	if site = strings.TrimSpace(site); site != "" {
		clauses = append(clauses, "site = ?")
		args = append(args, domain.NormalizeHost(site))
	}
	if openOnly {
		clauses = append(clauses, "ends_at = 0")
	}
	query := `SELECT id, site, component, state, starts_at, ends_at FROM public_status_incidents`
	if len(clauses) > 0 {
		query += ` WHERE ` + strings.Join(clauses, " AND ")
	}
	query += ` ORDER BY CASE WHEN ends_at = 0 THEN 0 ELSE 1 END, starts_at DESC, id`

	rows, err := s.db.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []AdminStatusIncident{}
	for rows.Next() {
		var inc AdminStatusIncident
		if err := rows.Scan(&inc.ID, &inc.Site, &inc.Component, &inc.State, &inc.StartsAt, &inc.EndsAt); err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// ResolveStatusIncident manually closes an open status incident, clears stuck
// component progress counters, refreshes the stored snapshot, and records an
// audit log entry inside a single transaction.
func (s *Store) ResolveStatusIncident(ctx context.Context, actor domain.Actor, incidentID string, now time.Time) (AdminStatusIncident, error) {
	incidentID = strings.TrimSpace(incidentID)
	if incidentID == "" {
		return AdminStatusIncident{}, domain.ErrInvalidConfig
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return AdminStatusIncident{}, err
	}
	defer tx.Rollback()

	var inc AdminStatusIncident
	err = tx.QueryRowContext(
		ctx,
		s.rebind(`SELECT id, site, component, state, starts_at, ends_at FROM public_status_incidents WHERE id = ?`),
		incidentID,
	).Scan(&inc.ID, &inc.Site, &inc.Component, &inc.State, &inc.StartsAt, &inc.EndsAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AdminStatusIncident{}, domain.ErrNotFound
	}
	if err != nil {
		return AdminStatusIncident{}, err
	}
	if inc.EndsAt > 0 {
		return AdminStatusIncident{}, domain.ErrConflict
	}

	nowMinute := now.UTC().Truncate(time.Minute).Unix()
	endsAt := max(inc.StartsAt, nowMinute)
	res, err := tx.ExecContext(
		ctx,
		s.rebind(`UPDATE public_status_incidents SET ends_at = ? WHERE id = ? AND ends_at = 0`),
		endsAt,
		inc.ID,
	)
	if err := referenceAffected(res, err, domain.ErrConflict); err != nil {
		return AdminStatusIncident{}, err
	}

	if err := s.clearComponentIncidentProgress(ctx, tx, inc.Site, inc.Component, inc.ID); err != nil {
		return AdminStatusIncident{}, err
	}
	if err := s.refreshSnapshotAfterIncidentResolve(ctx, tx, inc, endsAt, now.UTC().Unix()); err != nil {
		return AdminStatusIncident{}, err
	}

	inc.EndsAt = endsAt
	detail := map[string]any{
		"site":           inc.Site,
		"component":      inc.Component,
		"previous_state": inc.State,
		"starts_at":      inc.StartsAt,
		"ends_at":        endsAt,
	}
	if err := s.audit(ctx, tx, actor, "status.resolve_incident", inc.ID, detail); err != nil {
		return AdminStatusIncident{}, err
	}
	if err := tx.Commit(); err != nil {
		return AdminStatusIncident{}, err
	}
	s.bumpStatusGeneration()
	return inc, nil
}

func (s *Store) clearComponentIncidentProgress(ctx context.Context, tx *sql.Tx, site, component, incidentID string) error {
	var raw string
	err := tx.QueryRowContext(
		ctx,
		s.rebind(`SELECT progress_json FROM public_status_components WHERE site = ? AND component = ?`),
		site,
		component,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var progress domain.StatusProgress
	if err := json.Unmarshal([]byte(raw), &progress); err != nil {
		return err
	}
	if progress.Incident.ID != incidentID {
		return nil
	}
	progress.Incident = domain.StatusIncident{}
	progress.Abnormal, progress.Normal, progress.FirstAbnormal = 0, 0, 0
	progress.LastAbnormal, progress.Quiet, progress.CleanLowSample = 0, 0, 0
	encoded, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(
		ctx,
		s.rebind(`UPDATE public_status_components SET progress_json = ? WHERE site = ? AND component = ?`),
		string(encoded),
		site,
		component,
	)
	return err
}

func (s *Store) refreshSnapshotAfterIncidentResolve(ctx context.Context, tx *sql.Tx, inc AdminStatusIncident, endsAt, generatedAt int64) error {
	query := `SELECT snapshot_json FROM public_status_snapshots WHERE site = ?`
	if s.driver == DriverPostgres {
		query += ` FOR UPDATE`
	}
	var raw string
	err := tx.QueryRowContext(
		ctx,
		s.rebind(query),
		inc.Site,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return nil
	}
	var snap domain.StatusSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return err
	}
	for i := range snap.Incidents {
		if snap.Incidents[i].ID == inc.ID {
			snap.Incidents[i].EndsAt = endsAt
		}
	}
	var remaining int
	err = tx.QueryRowContext(
		ctx,
		s.rebind(`SELECT COUNT(*) FROM public_status_incidents WHERE site = ? AND component = ? AND ends_at = 0`),
		inc.Site,
		inc.Component,
	).Scan(&remaining)
	if err != nil {
		return err
	}
	if remaining == 0 {
		for i := range snap.Components {
			if snap.Components[i].ID == inc.Component &&
				(snap.Components[i].State == domain.StatusDegraded || snap.Components[i].State == domain.StatusOutage) {
				snap.Components[i].State = domain.StatusUnknown
			}
		}
	}
	summarizeStatus(&snap)
	snap.GeneratedAt = generatedAt
	encoded, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(
		ctx,
		s.rebind(`UPDATE public_status_snapshots SET snapshot_json = ? WHERE site = ?`),
		string(encoded),
		inc.Site,
	)
	return err
}
