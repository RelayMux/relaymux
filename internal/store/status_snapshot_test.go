package store

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestStatusTimelineParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseStatusTimeline(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseStatusTimeline(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseStatusTimeline(t *testing.T, st *Store) {
	ctx := t.Context()
	boundary := time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC)
	site := "public.example.test"
	save := func(at time.Time, state string, want bool) {
		t.Helper()
		ok, err := st.SaveStatusMinute(ctx, site, at, []domain.StatusComponent{{ID: "model:public", Name: "Public model", Group: "llm", State: state}})
		if err != nil || ok != want {
			t.Fatalf("save %s %s: %t %v", at, state, ok, err)
		}
	}
	snapshot := func() domain.StatusSnapshot {
		t.Helper()
		snap, err := st.StatusSnapshot(ctx, site)
		if err != nil || len(snap.Components) != 1 || len(snap.Components[0].Buckets) != domain.StatusBucketSize {
			t.Fatalf("snapshot %+v: %v", snap, err)
		}
		return snap
	}
	save(boundary.Add(-time.Minute), domain.StatusOutage, true)
	save(boundary.Add(-time.Minute), domain.StatusOutage, false)
	if first := snapshot(); len(first.Incidents) != 0 {
		t.Fatalf("duplicate minute opened incident: %+v", first.Incidents)
	}
	save(boundary, domain.StatusOutage, true)
	save(boundary.Add(time.Minute), domain.StatusNormal, true)
	save(boundary.Add(3*time.Minute), domain.StatusNormal, true)
	save(boundary.Add(4*time.Minute), domain.StatusUnknown, true)
	save(boundary.Add(5*time.Minute), domain.StatusNormal, true)
	save(boundary.Add(6*time.Minute), domain.StatusNormal, true)
	if snap := snapshot(); len(snap.Incidents) != 1 || snap.Incidents[0].EndsAt != 0 {
		t.Fatalf("gap or missing sample recovered incident: %+v", snap.Incidents)
	}
	save(boundary.Add(7*time.Minute), domain.StatusNormal, true)
	snap := snapshot()
	before, after := snap.Components[0].Buckets[54], snap.Components[0].Buckets[55]
	if snap.Components[0].State != domain.StatusNormal || len(snap.Incidents) != 1 || snap.Incidents[0].EndsAt != boundary.Add(7*time.Minute).Unix() ||
		before.StartsAt != boundary.Add(-3*time.Hour).Unix() || after.StartsAt != boundary.Unix() ||
		before.CoveredMinutes != 1 || after.CoveredMinutes != 6 || len(before.EventIDs) != 1 || len(after.EventIDs) != 1 ||
		before.EventIDs[0] != after.EventIDs[0] || after.State != domain.StatusOutage {
		t.Fatalf("unexpected incident or UTC coverage: %+v / %+v / %+v", snap.Incidents, before, after)
	}
	if _, err := st.StatusSnapshot(ctx, "another.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("isolated site read: %v", err)
	}
}
