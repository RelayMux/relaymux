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

func TestStatusLowSampleAndQuietRecovery(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseLowSampleRecovery(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseLowSampleRecovery(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseLowSampleRecovery(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	site := "lowfreq.example.test"
	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	save := func(at time.Time, state string, obs domain.StatusObservation) {
		t.Helper()
		ok, err := st.SaveStatusMinute(ctx, site, at, []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "model:quiet", Name: "Quiet model", Group: "audio", State: state, Observation: obs},
		})
		if err != nil || !ok {
			t.Fatalf("save %s %s: ok=%t err=%v", at, state, ok, err)
		}
	}

	// Open incident on model:quiet.
	save(base, domain.StatusDegraded, domain.StatusObservation{})
	save(base.Add(time.Minute), domain.StatusDegraded, domain.StatusObservation{})
	snap, err := st.StatusSnapshot(ctx, site)
	if err != nil || len(snap.Incidents) != 1 || snap.Incidents[0].EndsAt != 0 || snap.Summary != domain.StatusDegraded {
		t.Fatalf("expected open degraded incident: %+v err=%v", snap, err)
	}

	// Ongoing low-sample failures must keep incident open.
	at := base.Add(time.Minute)
	for range 6 {
		at = at.Add(time.Minute)
		save(at, domain.StatusUnknown, domain.StatusObservation{HasFailure: true})
	}
	snap, err = st.StatusSnapshot(ctx, site)
	if err != nil || snap.Incidents[0].EndsAt != 0 || snap.Summary != domain.StatusDegraded {
		t.Fatalf("low-sample failures closed incident: %+v err=%v", snap, err)
	}

	// 5 consecutive clean low-sample minutes close the incident and clear counters.
	for i := range domain.StatusLowSampleRecoveryMinutes {
		at = at.Add(time.Minute)
		save(at, domain.StatusUnknown, domain.StatusObservation{HasCleanSuccess: true})
		snap, err = st.StatusSnapshot(ctx, site)
		if err != nil {
			t.Fatal(err)
		}
		if i < domain.StatusLowSampleRecoveryMinutes-1 && snap.Incidents[0].EndsAt != 0 {
			t.Fatalf("closed early on clean minute %d: %+v", i+1, snap.Incidents[0])
		}
	}
	if snap.Incidents[0].EndsAt != at.Unix() || snap.Summary == domain.StatusDegraded {
		t.Fatalf("clean low-sample did not recover global status: summary=%s inc=%+v", snap.Summary, snap.Incidents[0])
	}

	// Open a second incident and recover via 30 silent zero-failure minutes.
	at = at.Add(time.Minute)
	save(at, domain.StatusOutage, domain.StatusObservation{})
	at = at.Add(time.Minute)
	save(at, domain.StatusOutage, domain.StatusObservation{})
	for i := range domain.StatusQuietRecoveryMinutes {
		at = at.Add(time.Minute)
		save(at, domain.StatusUnknown, domain.StatusObservation{})
		if i == domain.StatusQuietRecoveryMinutes-2 {
			snap, err = st.StatusSnapshot(ctx, site)
			if err != nil || snap.Incidents[0].EndsAt != 0 {
				t.Fatalf("quiet closed early at minute %d: %+v err=%v", i+1, snap.Incidents, err)
			}
		}
	}
	snap, err = st.StatusSnapshot(ctx, site)
	if err != nil || snap.Incidents[0].EndsAt != at.Unix() || snap.Summary == domain.StatusDegraded {
		t.Fatalf("quiet recovery did not close incident: summary=%s inc=%+v err=%v", snap.Summary, snap.Incidents, err)
	}
}

func TestStatusAdminIncidentsAndResolve(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseAdminIncidents(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseAdminIncidents(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseAdminIncidents(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	// Seed site A with an open incident and site B with a closed incident.
	for _, m := range []time.Time{base, base.Add(time.Minute)} {
		if _, err := st.SaveStatusMinute(ctx, "a.example.test", m, []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "model:slow", Name: "Slow model", Group: "llm", State: domain.StatusDegraded},
		}); err != nil {
			t.Fatal(err)
		}
	}
	closedAt := base.Add(-time.Hour).Unix()
	if _, err := st.db.ExecContext(ctx, st.rebind(`INSERT INTO public_status_incidents (id, site, component, state, starts_at, ends_at) VALUES (?, ?, ?, ?, ?, ?)`),
		"inc-closed", "b.example.test", "model:old", domain.StatusOutage, closedAt-120, closedAt); err != nil {
		t.Fatal(err)
	}

	all, err := st.ListAdminStatusIncidents(ctx, "", false)
	if err != nil || len(all) != 2 || all[0].Site != "a.example.test" || all[0].EndsAt != 0 || all[1].ID != "inc-closed" {
		t.Fatalf("unexpected open-first list: %+v err=%v", all, err)
	}
	openID := all[0].ID
	onlyOpen, err := st.ListAdminStatusIncidents(ctx, "a.example.test", true)
	if err != nil || len(onlyOpen) != 1 || onlyOpen[0].ID != openID {
		t.Fatalf("unexpected filtered list: %+v err=%v", onlyOpen, err)
	}

	if _, err := st.ResolveStatusIncident(ctx, actor, "missing", base.Add(10*time.Minute)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := st.ResolveStatusIncident(ctx, actor, "inc-closed", base.Add(10*time.Minute)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict for closed incident, got %v", err)
	}

	resolvedAt := base.Add(10 * time.Minute)
	resolved, err := st.ResolveStatusIncident(ctx, actor, openID, resolvedAt)
	if err != nil || resolved.EndsAt != resolvedAt.Truncate(time.Minute).Unix() {
		t.Fatalf("resolve failed: %+v err=%v", resolved, err)
	}
	if _, err := st.ResolveStatusIncident(ctx, actor, openID, resolvedAt.Add(time.Minute)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected ErrConflict on second resolve, got %v", err)
	}

	snap, err := st.StatusSnapshot(ctx, "a.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Incidents) != 1 || snap.Incidents[0].EndsAt != resolved.EndsAt || snap.Summary == domain.StatusDegraded {
		t.Fatalf("snapshot not refreshed after resolve: %+v", snap)
	}
	for _, c := range snap.Components {
		if c.ID == "model:slow" && c.State != domain.StatusUnknown {
			t.Fatalf("expected resolved component cleared from degraded/outage, got %s", c.State)
		}
	}

	var auditCount int
	var auditDetail string
	if err := st.db.QueryRowContext(ctx, st.rebind(`SELECT COUNT(*), COALESCE(MAX(detail_json), '') FROM admin_audit_logs WHERE action = 'status.resolve_incident' AND target = ?`), openID).Scan(&auditCount, &auditDetail); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 || auditDetail == "" {
		t.Fatalf("expected 1 audit log entry, got count=%d detail=%s", auditCount, auditDetail)
	}
}

func TestStatusBatchSaveMinuteChunking(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { exerciseBatchSaveMinute(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { exerciseBatchSaveMinute(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}

func exerciseBatchSaveMinute(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	site := "batch.example.test"
	base := time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)

	makeComponents := func(count int, fn func(i int) string) []domain.StatusComponent {
		out := make([]domain.StatusComponent, count)
		for i := range count {
			out[i] = domain.StatusComponent{
				ID:    "model:m-" + string(rune('a'+i/26)) + "-" + string(rune('a'+i%26)),
				Name:  "Model",
				Group: "llm",
				State: fn(i),
			}
		}
		return out
	}

	const total = 125 // exceeds statusBatchChunkSize (100) to exercise multi-chunk SQL batches
	gen0 := st.StatusGeneration()

	// Minute 1: mixed initial states.
	comps := makeComponents(total, func(i int) string {
		switch {
		case i < 110:
			return domain.StatusDegraded
		case i < 120:
			return domain.StatusNormal
		default:
			return domain.StatusUnknown
		}
	})
	saved, snap, err := st.SaveStatusMinuteSnapshot(ctx, site, base, comps)
	if err != nil || !saved {
		t.Fatalf("minute 1 save failed: saved=%t err=%v", saved, err)
	}
	if st.StatusGeneration() != gen0+1 {
		t.Fatalf("expected status generation %d, got %d", gen0+1, st.StatusGeneration())
	}
	stored, err := st.StatusSnapshot(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Components) != total || len(stored.Components) != total || snap.Summary != stored.Summary {
		t.Fatalf("returned snapshot mismatch: returned=%d/%s stored=%d/%s", len(snap.Components), snap.Summary, len(stored.Components), stored.Summary)
	}

	// Duplicate minute must be rejected without bumping generation.
	savedDup, _, err := st.SaveStatusMinuteSnapshot(ctx, site, base, comps)
	if err != nil || savedDup || st.StatusGeneration() != gen0+1 {
		t.Fatalf("duplicate minute mutated state: saved=%t gen=%d err=%v", savedDup, st.StatusGeneration(), err)
	}

	// Minute 2: opens 110 incidents across 2 chunks.
	saved, snap, err = st.SaveStatusMinuteSnapshot(ctx, site, base.Add(time.Minute), makeComponents(total, func(i int) string {
		switch {
		case i < 110:
			return domain.StatusDegraded
		case i < 120:
			return domain.StatusNormal
		default:
			return domain.StatusUnknown
		}
	}))
	if err != nil || !saved || len(snap.Incidents) != 110 {
		t.Fatalf("minute 2 expected 110 incidents: saved=%t count=%d err=%v", saved, len(snap.Incidents), err)
	}

	// Minute 3: escalate all 110 degraded incidents to outage across 2 chunks.
	saved, snap, err = st.SaveStatusMinuteSnapshot(ctx, site, base.Add(2*time.Minute), makeComponents(total, func(i int) string {
		if i < 110 {
			return domain.StatusOutage
		}
		if i < 120 {
			return domain.StatusNormal
		}
		return domain.StatusUnknown
	}))
	if err != nil || !saved {
		t.Fatalf("minute 3 escalation failed: saved=%t err=%v", saved, err)
	}
	for _, ev := range snap.Incidents {
		if ev.State != domain.StatusOutage {
			t.Fatalf("expected escalated outage incident, got %+v", ev)
		}
	}

	// Minutes 4..6: 3 consecutive normal minutes close all 110 incidents across 2 chunks.
	for step := 3; step <= 5; step++ {
		saved, snap, err = st.SaveStatusMinuteSnapshot(ctx, site, base.Add(time.Duration(step)*time.Minute), makeComponents(total, func(int) string { return domain.StatusNormal }))
		if err != nil || !saved {
			t.Fatalf("recovery minute %d failed: saved=%t err=%v", step, saved, err)
		}
	}
	for _, ev := range snap.Incidents {
		if ev.EndsAt != base.Add(5*time.Minute).Unix() {
			t.Fatalf("expected incident closed at recovery minute, got %+v", ev)
		}
	}
	if snap.Summary != domain.StatusNormal {
		t.Fatalf("expected operational summary after full recovery, got %s", snap.Summary)
	}

	// Concurrent race check for 40+ components on the same minute.
	raceAt := base.Add(6 * time.Minute)
	var wg sync.WaitGroup
	var winners atomic.Int32
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, _, err := st.SaveStatusMinuteSnapshot(ctx, site, raceAt, makeComponents(45, func(int) string { return domain.StatusNormal }))
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("expected exactly 1 concurrent winner, got %d", winners.Load())
	}
}

func TestSummarizeStatusIdleInferenceComponents(t *testing.T) {
	healthyWithIdle := domain.StatusSnapshot{
		Components: []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "console", Group: "platform", State: domain.StatusNormal},
			{ID: "billing", Group: "platform", State: domain.StatusNormal},
			{ID: "group:image", Group: "modality", State: domain.StatusUnknown},
			{ID: "model:img", Group: "image", State: domain.StatusUnknown},
		},
	}
	summarizeStatus(&healthyWithIdle)
	if healthyWithIdle.Summary != domain.StatusNormal {
		t.Fatalf("idle inference components should keep operational summary, got %s", healthyWithIdle.Summary)
	}

	platformUnknown := domain.StatusSnapshot{
		Components: []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "console", Group: "platform", State: domain.StatusUnknown},
			{ID: "group:llm", Group: "modality", State: domain.StatusNormal},
		},
	}
	summarizeStatus(&platformUnknown)
	if platformUnknown.Summary != domain.StatusUnknown {
		t.Fatalf("unknown platform component must report unknown summary, got %s", platformUnknown.Summary)
	}

	idleWithOpenIncident := domain.StatusSnapshot{
		Components: []domain.StatusComponent{
			{ID: "gateway", Group: "platform", State: domain.StatusNormal},
			{ID: "model:img", Group: "image", State: domain.StatusUnknown},
		},
		Incidents: []domain.StatusIncident{{ID: "inc-1", Component: "model:img", State: domain.StatusDegraded, StartsAt: 100}},
	}
	summarizeStatus(&idleWithOpenIncident)
	if idleWithOpenIncident.Summary != domain.StatusDegraded {
		t.Fatalf("open incident on idle component must keep degraded summary, got %s", idleWithOpenIncident.Summary)
	}

	onlyUnknownInference := domain.StatusSnapshot{
		Components: []domain.StatusComponent{
			{ID: "model:only", Group: "llm", State: domain.StatusUnknown},
		},
	}
	summarizeStatus(&onlyUnknownInference)
	if onlyUnknownInference.Summary != domain.StatusUnknown {
		t.Fatalf("snapshot with zero operational components must stay unknown, got %s", onlyUnknownInference.Summary)
	}
}
