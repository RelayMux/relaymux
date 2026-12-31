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

const statusBatchChunkSize = 100

type statusProgressUpsert struct {
	component    string
	progressJSON string
}

type statusBucketUpsert struct {
	component string
	startsAt  int64
	rank      int
	state     string
	impact    int
}

type statusMinuteBatch struct {
	progress    []statusProgressUpsert
	buckets     []statusBucketUpsert
	inserts     []domain.StatusIncident
	closes      []string
	escalations []string
}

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
	saved, _, err := s.SaveStatusMinuteSnapshot(ctx, site, at, components)
	return saved, err
}

// SaveStatusMinuteSnapshot claims a minute, applies all component transitions
// with batched SQL reads and upserts, and returns the committed snapshot.
func (s *Store) SaveStatusMinuteSnapshot(ctx context.Context, site string, at time.Time, components []domain.StatusComponent) (bool, domain.StatusSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	defer tx.Rollback()
	minute := at.UTC().Truncate(time.Minute).Unix()
	q := s.rebind(`INSERT INTO public_status_snapshots (site, minute) VALUES (?, ?)
		ON CONFLICT (site) DO UPDATE SET minute = excluded.minute WHERE public_status_snapshots.minute < excluded.minute`)
	res, err := tx.ExecContext(ctx, q, site, minute)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	if count, err := res.RowsAffected(); count == 0 || err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	seen := make(map[string]bool, len(components))
	for i := range components {
		if components[i].ID == "" || seen[components[i].ID] {
			return false, domain.StatusSnapshot{}, domain.ErrInvalidConfig
		}
		seen[components[i].ID] = true
	}
	progressMap, err := s.loadStatusComponentProgress(ctx, tx, site)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	batch := statusMinuteBatch{
		progress: make([]statusProgressUpsert, 0, len(components)),
		buckets:  make([]statusBucketUpsert, 0, len(components)),
	}
	bucketStartsAt := minute / domain.StatusBucketSecs * domain.StatusBucketSecs
	for i := range components {
		c := &components[i]
		progress := progressMap[c.ID]
		observed := c.State
		state, opened, closed := progress.StepWithObservation(minute, observed, c.Observation)
		if opened {
			state = observed
			progress.Incident = domain.StatusIncident{ID: newID("incident"), Component: c.ID, State: state, StartsAt: progress.FirstAbnormal}
			batch.inserts = append(batch.inserts, progress.Incident)
		} else if closed {
			batch.closes = append(batch.closes, progress.Incident.ID)
			progress.Incident = domain.StatusIncident{}
			progress.Abnormal, progress.Normal, progress.FirstAbnormal = 0, 0, 0
			progress.LastAbnormal, progress.Quiet, progress.CleanLowSample = 0, 0, 0
		} else if progress.Incident.ID != "" && observed == domain.StatusOutage && progress.Incident.State != domain.StatusOutage {
			batch.escalations = append(batch.escalations, progress.Incident.ID)
			progress.Incident.State = observed
		}
		c.State = state
		encoded, err := json.Marshal(progress)
		if err != nil {
			return false, domain.StatusSnapshot{}, err
		}
		batch.progress = append(batch.progress, statusProgressUpsert{component: c.ID, progressJSON: string(encoded)})
		if observed == domain.StatusUnknown {
			continue
		}
		impact := 0
		if observed == domain.StatusDegraded || observed == domain.StatusOutage {
			impact = 1
		}
		batch.buckets = append(batch.buckets, statusBucketUpsert{
			component: c.ID,
			startsAt:  bucketStartsAt,
			rank:      domain.StatusRank(observed),
			state:     observed,
			impact:    impact,
		})
	}
	if err := s.flushStatusMinuteBatch(ctx, tx, site, minute, batch); err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	events, err := s.statusIncidents(ctx, tx, site, minute)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	snap, err := s.assembleStatusSnapshot(ctx, tx, site, minute, components, events)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE public_status_snapshots SET snapshot_json = ? WHERE site = ?`), string(raw), site); err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	if minute%(24*60*60) == 0 {
		if err := s.pruneStatusData(ctx, tx, site, minute); err != nil {
			return false, domain.StatusSnapshot{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, domain.StatusSnapshot{}, err
	}
	s.bumpStatusGeneration()
	return true, snap, nil
}

func (s *Store) loadStatusComponentProgress(ctx context.Context, tx *sql.Tx, site string) (map[string]domain.StatusProgress, error) {
	q := s.rebind(`SELECT component, progress_json FROM public_status_components WHERE site = ?`)
	rows, err := tx.QueryContext(ctx, q, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]domain.StatusProgress{}
	for rows.Next() {
		var component, raw string
		if err := rows.Scan(&component, &raw); err != nil {
			return nil, err
		}
		var progress domain.StatusProgress
		if err := json.Unmarshal([]byte(raw), &progress); err != nil {
			return nil, err
		}
		out[component] = progress
	}
	return out, rows.Err()
}

func (s *Store) flushStatusMinuteBatch(ctx context.Context, tx *sql.Tx, site string, minute int64, batch statusMinuteBatch) error {
	if err := s.batchInsertStatusIncidents(ctx, tx, site, batch.inserts); err != nil {
		return err
	}
	if err := s.batchUpdateStatusIncidentEnds(ctx, tx, minute, batch.closes); err != nil {
		return err
	}
	if err := s.batchUpdateStatusIncidentState(ctx, tx, domain.StatusOutage, batch.escalations); err != nil {
		return err
	}
	if err := s.batchUpsertStatusComponents(ctx, tx, site, batch.progress); err != nil {
		return err
	}
	return s.batchUpsertStatusBuckets(ctx, tx, site, batch.buckets)
}

func (s *Store) batchInsertStatusIncidents(ctx context.Context, tx *sql.Tx, site string, inserts []domain.StatusIncident) error {
	for start := 0; start < len(inserts); start += statusBatchChunkSize {
		end := min(start+statusBatchChunkSize, len(inserts))
		chunk := inserts[start:end]
		var b strings.Builder
		b.WriteString(`INSERT INTO public_status_incidents (id, site, component, state, starts_at) VALUES `)
		args := make([]any, 0, len(chunk)*5)
		for i, ev := range chunk {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`(?, ?, ?, ?, ?)`)
			args = append(args, ev.ID, site, ev.Component, ev.State, ev.StartsAt)
		}
		if _, err := tx.ExecContext(ctx, s.rebind(b.String()), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) batchUpdateStatusIncidentEnds(ctx context.Context, tx *sql.Tx, endsAt int64, ids []string) error {
	for start := 0; start < len(ids); start += statusBatchChunkSize {
		end := min(start+statusBatchChunkSize, len(ids))
		chunk := ids[start:end]
		q := `UPDATE public_status_incidents SET ends_at = ? WHERE id IN (` + sqlPlaceholders(len(chunk)) + `)`
		args := make([]any, 0, len(chunk)+1)
		args = append(args, endsAt)
		for _, id := range chunk {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, s.rebind(q), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) batchUpdateStatusIncidentState(ctx context.Context, tx *sql.Tx, state string, ids []string) error {
	for start := 0; start < len(ids); start += statusBatchChunkSize {
		end := min(start+statusBatchChunkSize, len(ids))
		chunk := ids[start:end]
		q := `UPDATE public_status_incidents SET state = ? WHERE id IN (` + sqlPlaceholders(len(chunk)) + `)`
		args := make([]any, 0, len(chunk)+1)
		args = append(args, state)
		for _, id := range chunk {
			args = append(args, id)
		}
		if _, err := tx.ExecContext(ctx, s.rebind(q), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) batchUpsertStatusComponents(ctx context.Context, tx *sql.Tx, site string, upserts []statusProgressUpsert) error {
	for start := 0; start < len(upserts); start += statusBatchChunkSize {
		end := min(start+statusBatchChunkSize, len(upserts))
		chunk := upserts[start:end]
		var b strings.Builder
		b.WriteString(`INSERT INTO public_status_components (site, component, progress_json) VALUES `)
		args := make([]any, 0, len(chunk)*3)
		for i, u := range chunk {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`(?, ?, ?)`)
			args = append(args, site, u.component, u.progressJSON)
		}
		b.WriteString(` ON CONFLICT (site, component) DO UPDATE SET progress_json = excluded.progress_json`)
		if _, err := tx.ExecContext(ctx, s.rebind(b.String()), args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) batchUpsertStatusBuckets(ctx context.Context, tx *sql.Tx, site string, upserts []statusBucketUpsert) error {
	for start := 0; start < len(upserts); start += statusBatchChunkSize {
		end := min(start+statusBatchChunkSize, len(upserts))
		chunk := upserts[start:end]
		var b strings.Builder
		b.WriteString(`INSERT INTO public_status_buckets (site, component, starts_at, rank, state, covered, impact) VALUES `)
		args := make([]any, 0, len(chunk)*6)
		for i, u := range chunk {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(`(?, ?, ?, ?, ?, 1, ?)`)
			args = append(args, site, u.component, u.startsAt, u.rank, u.state, u.impact)
		}
		b.WriteString(` ON CONFLICT (site, component, starts_at) DO UPDATE SET
			rank = CASE WHEN excluded.rank > public_status_buckets.rank THEN excluded.rank ELSE public_status_buckets.rank END,
			state = CASE WHEN excluded.rank > public_status_buckets.rank THEN excluded.state ELSE public_status_buckets.state END,
			covered = public_status_buckets.covered + 1, impact = public_status_buckets.impact + excluded.impact`)
		if _, err := tx.ExecContext(ctx, s.rebind(b.String()), args...); err != nil {
			return err
		}
	}
	return nil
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
	platformUnknown := false
	for _, c := range snap.Components {
		state := c.State
		if state == domain.StatusUnknown {
			if c.Group == "platform" {
				platformUnknown = true
			}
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
	if platformUnknown && snap.Summary == domain.StatusNormal {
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
