package store

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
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
	for i, b := range snap.Components[0].Buckets {
		if b.StartsAt != boundary.Add(time.Duration(i-55)*3*time.Hour).Unix() {
			t.Fatal("misaligned cell", i)
		}
		if i < 54 && (b.State != domain.StatusUnknown || b.CoveredMinutes != 0) {
			t.Fatal("missing minutes represented as covered", i)
		}
	}
	if _, err := st.StatusSnapshot(ctx, "another.example.test"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("isolated site read: %v", err)
	}
}

func TestM18StatusConcurrentChecks(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseConcurrentChecks(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseConcurrentChecks(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseConcurrentChecks(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	site := domain.DefaultBrandHost
	window, err := st.ScheduleStatusMaintenance(ctx, domain.Actor{UserID: "fixture"}, site, domain.StatusMaintenance{Component: "billing", StartsAt: now.Unix(), EndsAt: now.Add(2 * time.Minute).Unix(), Message: "Planned work"})
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []int{90, 91} {
		end := now.Add(-time.Duration(day) * 24 * time.Hour).Unix()
		if _, err := st.db.ExecContext(ctx, st.rebind("INSERT INTO public_status_incidents(id,site,component,state,starts_at,ends_at) VALUES(?,?,?,?,?,?)"), newID("incident"), site, "billing", "degraded", end-60, end); err != nil {
			t.Fatal(err)
		}
	}
	check := func(at time.Time, state string) {
		t.Helper()
		var wg sync.WaitGroup
		var writes atomic.Int32
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, err := st.SaveStatusMinute(ctx, site, at, []domain.StatusComponent{{ID: "billing", Group: "platform", State: state}})
				if err != nil {
					t.Error(err)
				}
				if ok {
					writes.Add(1)
				}
			}()
		}
		wg.Wait()
		if writes.Load() != 1 {
			t.Fatal("duplicate minute", writes.Load())
		}
	}
	check(now, domain.StatusNormal)
	snap, err := st.StatusSnapshot(ctx, site)
	if err != nil || len(snap.Incidents) != 1 || len(snap.Maintenance) != 1 || snap.Maintenance[0].ID != window.ID || snap.Components[0].State != domain.StatusMaintained {
		t.Fatal("maintenance or cutoff", err)
	}
	check(now.Add(time.Minute), domain.StatusOutage)
	check(now.Add(2*time.Minute), domain.StatusOutage)
	check(now.Add(3*time.Minute), domain.StatusNormal)
	check(now.Add(4*time.Minute), domain.StatusNormal)
	check(now.Add(5*time.Minute), domain.StatusNormal)
	snap, err = st.StatusSnapshot(ctx, site)
	if err != nil || len(snap.Incidents) != 1 || snap.Incidents[0].EndsAt != now.Add(5*time.Minute).Unix() || snap.Components[0].State != domain.StatusNormal {
		t.Fatal("incident lifecycle", err)
	}
	var covered, impact int
	for _, b := range snap.Components[0].Buckets {
		covered += b.CoveredMinutes
		impact += b.ImpactMinutes
	}
	if covered != 6 || impact != 2 {
		t.Fatal(covered, impact)
	}
}
