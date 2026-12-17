package store

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func openM5Store(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.Context(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-key-m5-store"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func m5AuditCount(t *testing.T, st *Store, action string) int64 {
	t.Helper()
	var n int64
	if err := st.db.QueryRowContext(t.Context(), st.rebind(`SELECT COUNT(*) FROM admin_audit_logs WHERE action = ?`), action).Scan(&n); err != nil {
		t.Fatalf("count audits %q: %v", action, err)
	}
	return n
}

func m5SettingKeyCount(t *testing.T, st *Store, key string) int64 {
	t.Helper()
	var n int64
	if err := st.db.QueryRowContext(t.Context(), st.rebind(`SELECT COUNT(*) FROM settings WHERE key = ?`), key).Scan(&n); err != nil {
		t.Fatalf("count setting %q: %v", key, err)
	}
	return n
}

func TestM5SaveSettingsAtomicConflictLeavesZeroWrites(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}

	rev0 := int64(0)
	cny := domain.CNY
	margin0 := int64(0)
	syncFX := false
	initial, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		Commerce: &domain.CommerceSettingsPatch{
			Revision: &rev0, BaseCurrency: &cny, MarginFloorBPS: &margin0, SyncFX: &syncFX,
		},
	})
	if err != nil || initial.Settings.Revision != 1 || initial.Settings.BaseCurrency != domain.CNY {
		t.Fatalf("initial SaveSettingsAtomic: snap=%+v err=%v", initial, err)
	}
	if got := m5AuditCount(t, st, "settings.update"); got != 1 {
		t.Fatalf("initial settings.update audits = %d, want 1", got)
	}
	if got := m5AuditCount(t, st, "settings.console_config.update"); got != 0 {
		t.Fatalf("initial console_config audits = %d, want 0", got)
	}

	// Stale revision combined with another section must fail before ANY section persists.
	staleRev := int64(0)
	badMargin := int64(250)
	regOn := true
	_, err = st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		Commerce:      &domain.CommerceSettingsPatch{Revision: &staleRev, MarginFloorBPS: &badMargin},
		ConsoleConfig: &domain.ConsoleConfigPatch{RegistrationEnabled: &regOn},
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale revision err = %v, want ErrConflict", err)
	}
	if after, err := st.CommerceSettings(ctx); err != nil || after != initial.Settings {
		t.Fatalf("commerce mutated on conflict: %+v err=%v", after, err)
	}
	if cc, err := st.ConsoleConfig(ctx); err != nil || cc.RegistrationEnabled {
		t.Fatalf("console_config mutated on conflict: %+v err=%v", cc, err)
	}
	if got := m5AuditCount(t, st, "settings.update"); got != 1 {
		t.Fatalf("settings.update audits after conflict = %d, want 1", got)
	}
	if got := m5AuditCount(t, st, "settings.console_config.update"); got != 0 {
		t.Fatalf("console_config audits after conflict = %d, want 0", got)
	}
	if got := m5SettingKeyCount(t, st, "console_config"); got != 0 {
		t.Fatalf("console_config row written on conflict: count=%d", got)
	}

	// Two concurrent full patches sharing revision 1: exactly one wins, the loser leaves zero writes.
	type outcome struct {
		reg    bool
		margin int64
		snap   domain.SettingsSnapshot
		err    error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for i, margin := range []int64{120, 240} {
		wg.Add(1)
		go func(i int, margin int64) {
			defer wg.Done()
			<-start
			rev := int64(1)
			reg := i == 0
			snap, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
				Commerce:      &domain.CommerceSettingsPatch{Revision: &rev, MarginFloorBPS: &margin},
				ConsoleConfig: &domain.ConsoleConfigPatch{RegistrationEnabled: &reg},
			})
			results <- outcome{reg: reg, margin: margin, snap: snap, err: err}
		}(i, margin)
	}
	close(start)
	wg.Wait()
	close(results)

	var winner outcome
	successes, conflicts := 0, 0
	for r := range results {
		switch {
		case r.err == nil:
			successes++
			winner = r
		case errors.Is(r.err, domain.ErrConflict):
			conflicts++
		default:
			t.Fatalf("unexpected concurrent SaveSettingsAtomic err: %v", r.err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent CAS outcomes = %d success / %d conflict, want 1/1", successes, conflicts)
	}
	if winner.snap.Settings.Revision != 2 || winner.snap.ConsoleConfig.RegistrationEnabled != winner.reg {
		t.Fatalf("winner snapshot mismatch: %+v", winner.snap)
	}
	if finalCfg, err := st.CommerceSettings(ctx); err != nil || finalCfg.Revision != 2 || finalCfg.MarginFloorBPS != winner.margin {
		t.Fatalf("final commerce = %+v err=%v, want revision 2 margin %d", finalCfg, err, winner.margin)
	}
	if finalCC, err := st.ConsoleConfig(ctx); err != nil || finalCC.RegistrationEnabled != winner.reg {
		t.Fatalf("final console_config = %+v err=%v, want registration_enabled=%v", finalCC, err, winner.reg)
	}
	if got := m5AuditCount(t, st, "settings.update"); got != 2 {
		t.Fatalf("settings.update audits = %d, want 2 (initial + single winner)", got)
	}
	if got := m5AuditCount(t, st, "settings.console_config.update"); got != 1 {
		t.Fatalf("console_config audits = %d, want 1 (single winner)", got)
	}
	if got := m5SettingKeyCount(t, st, "console_config"); got != 1 {
		t.Fatalf("console_config row count = %d, want 1", got)
	}
}

func TestM5ListAnnouncementsActiveFilterAndOrder(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	past := now.Add(-2 * time.Hour)
	future := now.Add(2 * time.Hour)
	timePtr := func(v time.Time) *time.Time { return &v }

	cases := []struct {
		id      string
		enabled bool
		pinned  bool
		starts  *time.Time
		ends    *time.Time
		created time.Time
	}{
		{"ann_pinned", true, true, nil, nil, now.Add(-time.Hour)},
		{"ann_new", true, false, timePtr(now.Add(-24 * time.Hour)), timePtr(now.Add(24 * time.Hour)), now.Add(-30 * time.Minute)},
		{"ann_old", true, false, timePtr(now.Add(-48 * time.Hour)), timePtr(now.Add(time.Hour)), now.Add(-2 * time.Hour)},
		{"ann_starts_now", true, false, timePtr(now), nil, now.Add(-3 * time.Hour)},
		{"ann_disabled", false, true, nil, nil, now.Add(-10 * time.Minute)},
		{"ann_future", true, false, timePtr(future), nil, now.Add(-5 * time.Minute)},
		{"ann_expired", true, false, nil, timePtr(past), now.Add(-5 * time.Minute)},
		{"ann_ends_now", true, false, nil, timePtr(now), now.Add(-5 * time.Minute)},
	}
	for _, tc := range cases {
		if _, err := st.CreateAnnouncement(ctx, actor, domain.Announcement{
			ID: tc.id, Title: tc.id, Body: "Body for " + tc.id, Level: "info",
			Enabled: tc.enabled, Pinned: tc.pinned, StartsAt: tc.starts, EndsAt: tc.ends,
		}); err != nil {
			t.Fatalf("create announcement %s: %v", tc.id, err)
		}
		if _, err := st.db.ExecContext(ctx, st.rebind(`UPDATE announcements SET created_at = ? WHERE id = ?`),
			st.nowParam(tc.created), tc.id); err != nil {
			t.Fatalf("set created_at %s: %v", tc.id, err)
		}
	}

	active, err := st.ListAnnouncements(ctx, true, now)
	if err != nil {
		t.Fatalf("ListAnnouncements(activeOnly=true): %v", err)
	}
	wantOrder := []string{"ann_pinned", "ann_new", "ann_old", "ann_starts_now"}
	if len(active) != len(wantOrder) {
		t.Fatalf("active announcements = %d (%+v), want %d", len(active), active, len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if active[i].ID != wantID {
			t.Fatalf("active[%d] = %q, want %q (order must be pinned DESC, created_at DESC)", i, active[i].ID, wantID)
		}
	}
	all, err := st.ListAnnouncements(ctx, false, now)
	if err != nil {
		t.Fatalf("ListAnnouncements(activeOnly=false): %v", err)
	}
	if len(all) != len(cases) {
		t.Fatalf("all announcements = %d, want %d", len(all), len(cases))
	}
}

func TestM5ListStorefrontModelAvailability(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "avail-prov", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://vendor.example.test", APIKey: "sk-avail", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	prov2, err := st.CreateProvider(ctx, domain.Provider{
		Name: "avail-prov-2", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://vendor2.example.test", APIKey: "sk-avail-2", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider 2: %v", err)
	}
	upsertModel := func(id string, enabled, visible bool) {
		t.Helper()
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: id, DisplayName: id, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 1_000, Enabled: enabled, VisibleInStorefront: visible,
		}); err != nil {
			t.Fatalf("upsert model %s: %v", id, err)
		}
	}
	createRoute := func(modelID, providerID string, enabled bool) domain.ModelRoute {
		t.Helper()
		r, err := st.CreateRoute(ctx, domain.ModelRoute{
			ModelID: modelID, ProviderID: providerID, UpstreamModel: "up-" + modelID, Enabled: enabled,
		})
		if err != nil {
			t.Fatalf("create route %s: %v", modelID, err)
		}
		return r
	}

	upsertModel("m_ok", true, true)
	createRoute("m_ok", prov.ID, true)
	upsertModel("m_disabled", false, true)
	createRoute("m_disabled", prov.ID, true)
	upsertModel("m_hidden", true, false)
	createRoute("m_hidden", prov.ID, true)
	upsertModel("m_route_off", true, true)
	routeOff := createRoute("m_route_off", prov.ID, false)
	upsertModel("m_provider_off", true, true)
	createRoute("m_provider_off", prov2.ID, true)

	snapshot := func() map[string]bool {
		t.Helper()
		items, err := st.ListStorefrontModelAvailability(ctx)
		if err != nil {
			t.Fatalf("ListStorefrontModelAvailability: %v", err)
		}
		out := make(map[string]bool, len(items))
		for _, item := range items {
			out[item.ID] = item.Available
		}
		return out
	}

	got := snapshot()
	if len(got) != 3 || !got["m_ok"] || !got["m_provider_off"] || got["m_route_off"] {
		t.Fatalf("initial availability = %+v, want m_ok=true m_provider_off=true m_route_off=false only", got)
	}
	if _, ok := got["m_disabled"]; ok {
		t.Fatalf("disabled model included in storefront availability: %+v", got)
	}
	if _, ok := got["m_hidden"]; ok {
		t.Fatalf("non-storefront model included in storefront availability: %+v", got)
	}

	// Enabling the only route flips availability true; disabling it flips back false.
	routeOff.Enabled = true
	routeOff, err = st.UpdateRoute(ctx, routeOff)
	if err != nil {
		t.Fatalf("enable route: %v", err)
	}
	if got = snapshot(); !got["m_route_off"] {
		t.Fatalf("route enable did not flip availability: %+v", got)
	}
	routeOff.Enabled = false
	if _, err = st.UpdateRoute(ctx, routeOff); err != nil {
		t.Fatalf("disable route: %v", err)
	}
	if got = snapshot(); got["m_route_off"] {
		t.Fatalf("route disable did not flip availability false: %+v", got)
	}

	// Disabling the only provider flips availability false and leaves other providers untouched.
	prov2.Enabled = false
	prov2, err = st.UpdateProvider(ctx, prov2, true)
	if err != nil {
		t.Fatalf("disable provider: %v", err)
	}
	got = snapshot()
	if got["m_provider_off"] || !got["m_ok"] {
		t.Fatalf("provider disable availability mismatch: %+v", got)
	}
	prov2.Enabled = true
	if _, err = st.UpdateProvider(ctx, prov2, true); err != nil {
		t.Fatalf("re-enable provider: %v", err)
	}
	if got = snapshot(); !got["m_provider_off"] {
		t.Fatalf("provider re-enable did not flip availability true: %+v", got)
	}
}

func TestM5PostgresMigration0006DDL(t *testing.T) {
	files, err := migrations.ForDialect("postgres")
	if err != nil {
		t.Fatalf("ForDialect(postgres): %v", err)
	}
	var ddl string
	for _, f := range files {
		if f.Version == "0006_m5_console.sql" {
			ddl = f.SQL
			break
		}
	}
	if ddl == "" {
		t.Fatal("missing 0006_m5_console.sql in postgres migrations")
	}
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS announcements",
		"BOOLEAN",
		"TIMESTAMPTZ",
		"idx_usage_created_model",
		"idx_usage_provider_created",
		"idx_orders_status_created",
		"idx_subs_status_expires",
	} {
		if !strings.Contains(ddl, want) {
			t.Errorf("postgres 0006 DDL missing %q", want)
		}
	}
	if strings.Count(ddl, "BOOLEAN") < 2 || strings.Count(ddl, "TIMESTAMPTZ") < 4 {
		t.Errorf("postgres 0006 DDL must declare pinned/enabled as BOOLEAN and 4 TIMESTAMPTZ columns: %s", ddl)
	}
	if strings.Contains(ddl, "pinned INTEGER") || strings.Contains(ddl, "enabled INTEGER") {
		t.Errorf("postgres 0006 DDL contains SQLite INTEGER booleans: %s", ddl)
	}
}
