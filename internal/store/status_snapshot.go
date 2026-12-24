package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func (s *Store) StatusSnapshot(ctx context.Context, site string) (domain.StatusSnapshot, error) {
	var snap domain.StatusSnapshot
	var raw string
	q := s.rebind(`SELECT snapshot_json FROM public_status_snapshots WHERE site = ?`)
	err := s.db.QueryRowContext(ctx, q, site).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return snap, domain.ErrNotFound
	}
	if err != nil {
		return snap, err
	}
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return snap, err
	}
	return snap, nil
}

// SaveStatusMinute claims a minute and its aggregate in one transaction.
// A replica that observes the same minute cannot add extra coverage or events.
func (s *Store) SaveStatusMinute(ctx context.Context, site string, at time.Time, components []domain.StatusComponent) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	minute := at.UTC().Truncate(time.Minute).Unix()
	q := s.rebind(`INSERT INTO public_status_snapshots (site, minute) VALUES (?, ?)
		ON CONFLICT (site) DO UPDATE SET minute = excluded.minute WHERE public_status_snapshots.minute < excluded.minute`)
	res, err := tx.ExecContext(ctx, q, site, minute)
	if err != nil {
		return false, err
	}
	if count, err := res.RowsAffected(); count == 0 || err != nil {
		return false, err
	}
	seen := map[string]bool{}
	for i := range components {
		if components[i].ID == "" || seen[components[i].ID] {
			return false, domain.ErrInvalidConfig
		}
		seen[components[i].ID] = true
		if err := s.applyStatusMinute(ctx, tx, site, minute, &components[i]); err != nil {
			return false, err
		}
	}
	events, err := s.statusIncidents(ctx, tx, site, minute)
	if err != nil {
		return false, err
	}
	snap, err := s.assembleStatusSnapshot(ctx, tx, site, minute, components, events)
	if err != nil {
		return false, err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE public_status_snapshots SET snapshot_json = ? WHERE site = ?`), string(raw), site); err != nil {
		return false, err
	}
	if minute%(24*60*60) == 0 {
		if err := s.pruneStatusData(ctx, tx, site, minute); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func (s *Store) applyStatusMinute(ctx context.Context, tx *sql.Tx, site string, minute int64, c *domain.StatusComponent) error {
	var progress domain.StatusProgress
	var raw string
	q := s.rebind(`SELECT progress_json FROM public_status_components WHERE site = ? AND component = ?`)
	err := tx.QueryRowContext(ctx, q, site, c.ID).Scan(&raw)
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &progress); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	observed := c.State
	state, opened, closed := progress.Step(minute, observed)
	if opened {
		state = observed
		progress.Incident = domain.StatusIncident{ID: newID("incident"), Component: c.ID, State: state, StartsAt: progress.FirstAbnormal}
		ev := progress.Incident
		q := s.rebind(`INSERT INTO public_status_incidents (id, site, component, state, starts_at) VALUES (?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, ev.ID, site, c.ID, ev.State, ev.StartsAt); err != nil {
			return err
		}
	} else if closed {
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE public_status_incidents SET ends_at = ? WHERE id = ?`), minute, progress.Incident.ID); err != nil {
			return err
		}
		progress.Incident = domain.StatusIncident{}
	} else if progress.Incident.ID != "" && observed == domain.StatusOutage && progress.Incident.State != domain.StatusOutage {
		q := s.rebind(`UPDATE public_status_incidents SET state = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, q, observed, progress.Incident.ID); err != nil {
			return err
		}
		progress.Incident.State = observed
	}
	c.State = state
	encoded, err := json.Marshal(progress)
	if err != nil {
		return err
	}
	q = s.rebind(`INSERT INTO public_status_components (site, component, progress_json) VALUES (?, ?, ?)
		ON CONFLICT (site, component) DO UPDATE SET progress_json = excluded.progress_json`)
	if _, err := tx.ExecContext(ctx, q, site, c.ID, string(encoded)); err != nil {
		return err
	}
	if observed == domain.StatusUnknown {
		return nil
	}
	impact := 0
	if observed == domain.StatusDegraded || observed == domain.StatusOutage {
		impact = 1
	}
	q = s.rebind(`INSERT INTO public_status_buckets (site, component, starts_at, rank, state, covered, impact)
		VALUES (?, ?, ?, ?, ?, 1, ?) ON CONFLICT (site, component, starts_at) DO UPDATE SET
		rank = CASE WHEN excluded.rank > public_status_buckets.rank THEN excluded.rank ELSE public_status_buckets.rank END,
		state = CASE WHEN excluded.rank > public_status_buckets.rank THEN excluded.state ELSE public_status_buckets.state END,
		covered = public_status_buckets.covered + 1, impact = public_status_buckets.impact + excluded.impact`)
	_, err = tx.ExecContext(ctx, q, site, c.ID, minute/domain.StatusBucketSecs*domain.StatusBucketSecs, domain.StatusRank(observed), observed, impact)
	return err
}

func (s *Store) statusIncidents(ctx context.Context, tx *sql.Tx, site string, minute int64) ([]domain.StatusIncident, error) {
	q := s.rebind(`SELECT id, component, state, starts_at, ends_at FROM public_status_incidents
		WHERE site = ? AND (ends_at = 0 OR ends_at >= ?) ORDER BY starts_at DESC, id`)
	rows, err := tx.QueryContext(ctx, q, site, minute-90*24*60*60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.StatusIncident{}
	for rows.Next() {
		var ev domain.StatusIncident
		if err := rows.Scan(&ev.ID, &ev.Component, &ev.State, &ev.StartsAt, &ev.EndsAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (s *Store) assembleStatusSnapshot(ctx context.Context, tx *sql.Tx, site string, minute int64, components []domain.StatusComponent, events []domain.StatusIncident) (domain.StatusSnapshot, error) {
	snap := domain.StatusSnapshot{Policy: domain.StatusPolicy, Version: 1, CheckedAt: minute, GeneratedAt: time.Now().Unix(), Components: components,
		Incidents: []domain.StatusIncident{}, Summary: domain.StatusUnknown}
	componentsByID := make(map[string]*domain.StatusComponent, len(components))
	oldest := domain.StatusEmptyBuckets(minute)[0].StartsAt
	for i := range components {
		c := &components[i]
		c.Buckets = domain.StatusEmptyBuckets(minute)
		componentsByID[c.ID] = c
	}
	q := s.rebind(`SELECT component, starts_at, state, covered, impact FROM public_status_buckets WHERE site = ? AND starts_at >= ?`)
	rows, err := tx.QueryContext(ctx, q, site, oldest)
	if err != nil {
		return snap, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var b domain.StatusBucket
		if err := rows.Scan(&id, &b.StartsAt, &b.State, &b.CoveredMinutes, &b.ImpactMinutes); err != nil {
			return snap, err
		}
		i := (b.StartsAt - oldest) / domain.StatusBucketSecs
		if c := componentsByID[id]; c != nil && i >= 0 && i < int64(len(c.Buckets)) {
			c.Buckets[i] = b
		}
	}
	if err := rows.Err(); err != nil {
		return snap, err
	}
	windows, err := s.statusMaintenance(ctx, tx, site, minute-90*24*60*60)
	if err != nil {
		return snap, err
	}
	for _, window := range windows {
		c := componentsByID[window.Component]
		if c == nil {
			continue
		}
		snap.Maintenance = append(snap.Maintenance, window)
		if minute >= window.StartsAt && minute < window.EndsAt && domain.StatusRank(c.State) <= domain.StatusRank(domain.StatusMaintained) {
			c.State = domain.StatusMaintained
		}
		for i := range c.Buckets {
			b := &c.Buckets[i]
			if window.StartsAt < min(b.StartsAt+domain.StatusBucketSecs, minute+60) && window.EndsAt > b.StartsAt &&
				domain.StatusRank(b.State) < domain.StatusRank(domain.StatusMaintained) {
				b.State = domain.StatusMaintained
			}
		}
	}
	for _, ev := range events {
		c := componentsByID[ev.Component]
		if c == nil {
			continue
		}
		snap.Incidents = append(snap.Incidents, ev)
		for i := range c.Buckets {
			b := &c.Buckets[i]
			if ev.StartsAt < b.StartsAt+domain.StatusBucketSecs && (ev.EndsAt == 0 || ev.EndsAt > b.StartsAt) {
				b.EventIDs = append(b.EventIDs, ev.ID)
			}
		}
	}
	summarizeStatus(&snap)
	return snap, nil
}

func summarizeStatus(snap *domain.StatusSnapshot) {
	snap.Summary = domain.StatusUnknown
	open := make(map[string]bool)
	for _, incident := range snap.Incidents {
		if incident.EndsAt == 0 {
			open[incident.Component] = true
		}
	}
	unknown := false
	for _, c := range snap.Components {
		state := c.State
		if state == domain.StatusUnknown {
			unknown = true
			if open[c.ID] {
				state = domain.StatusDegraded
			}
		}
		if state == domain.StatusOutage && c.Group != "platform" {
			state = domain.StatusDegraded
		}
		if domain.StatusRank(state) > domain.StatusRank(snap.Summary) {
			snap.Summary = state
		}
	}
	if unknown && snap.Summary == domain.StatusNormal {
		snap.Summary = domain.StatusUnknown
	}
}

func (s *Store) pruneStatusData(ctx context.Context, tx *sql.Tx, site string, minute int64) error {
	queries := []string{
		`DELETE FROM public_status_requests WHERE site = ? AND admitted_at < ?`,
		`DELETE FROM public_status_buckets WHERE site = ? AND starts_at < ?`,
		`DELETE FROM public_status_incidents WHERE site = ? AND ends_at > 0 AND ends_at < ?`,
		`DELETE FROM public_status_maintenance WHERE site = ? AND ends_at < ?`,
	}
	for i, query := range queries {
		days := 90
		if i == 1 {
			days = 8
		}
		if _, err := tx.ExecContext(ctx, s.rebind(query), site, minute-int64(days)*24*60*60); err != nil {
			return err
		}
	}
	return nil
}
