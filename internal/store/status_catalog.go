package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/RelayMux/relaymux/internal/domain"
)

// A model withdrawal invalidates only its public history. The platform
// coverage and other sites' minute claims must survive catalog churn.
func (s *Store) withdrawStatusModel(ctx context.Context, tx *sql.Tx, model string) error {
	query := "SELECT site,snapshot_json FROM public_status_snapshots ORDER BY site"
	if s.driver == DriverPostgres {
		query += " FOR UPDATE"
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	updates := map[string]string{}
	for rows.Next() {
		var site, raw string
		if err := rows.Scan(&site, &raw); err != nil {
			rows.Close()
			return err
		}
		var snap domain.StatusSnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			rows.Close()
			return err
		}
		if !withdrawModelFromSnapshot(&snap, model) {
			continue
		}
		data, err := json.Marshal(snap)
		if err != nil {
			rows.Close()
			return err
		}
		updates[site] = string(data)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for site, raw := range updates {
		if _, err := tx.ExecContext(ctx, s.rebind("UPDATE public_status_snapshots SET snapshot_json=? WHERE site=?"), raw, site); err != nil {
			return err
		}
	}
	if len(updates) > 0 {
		s.bumpStatusGeneration()
	}
	return nil
}

func withdrawModelFromSnapshot(snap *domain.StatusSnapshot, model string) bool {
	id := "model:" + model
	index := slices.IndexFunc(snap.Components, func(c domain.StatusComponent) bool { return c.ID == id })
	if index < 0 {
		return false
	}
	modality := snap.Components[index].Group
	group := "group:" + modality
	snap.Components = slices.Delete(snap.Components, index, index+1)
	remaining := slices.ContainsFunc(snap.Components, func(c domain.StatusComponent) bool { return c.Group == modality })
	if !remaining {
		snap.Components = slices.DeleteFunc(snap.Components, func(c domain.StatusComponent) bool { return c.ID == group })
	} else {
		for i := range snap.Components {
			c := &snap.Components[i]
			if c.ID == group {
				c.Metrics = domain.StatusMetrics{}
				c.State = domain.StatusUnknown
			}
		}
	}
	removed := func(component string) bool { return component == id || !remaining && component == group }
	snap.Incidents = slices.DeleteFunc(snap.Incidents, func(ev domain.StatusIncident) bool { return removed(ev.Component) })
	snap.Maintenance = slices.DeleteFunc(snap.Maintenance, func(w domain.StatusMaintenance) bool { return removed(w.Component) })
	summarizeStatus(snap)
	return true
}
