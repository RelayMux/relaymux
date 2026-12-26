package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func m6SeedPublicUsage(t *testing.T, st *Store, requestID, modelID string, at time.Time, status int, errorCode string, durationMs, outputTokens int64) {
	t.Helper()
	_, err := st.db.ExecContext(t.Context(), st.rebind(`
		INSERT INTO usage_records (
			request_id, user_id, api_key_id, model_id, output_tokens, duration_ms, status_code, error_code, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`), requestID, "user_public", "key_public", modelID, outputTokens, durationMs, status, errorCode, st.nowParam(at))
	if err != nil {
		t.Fatalf("seed usage %s: %v", requestID, err)
	}
}

func TestM6PublicMetricsAggregationAndNulls(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	upsert := func(id string, sortOrder int, enabled, visible bool) {
		t.Helper()
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: id, DisplayName: id, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: enabled,
			VisibleInStorefront: visible, SortOrder: sortOrder,
		}); err != nil {
			t.Fatalf("upsert model %s: %v", id, err)
		}
	}
	upsert("m_ok", 10, true, true)
	upsert("m_empty", 20, true, true)
	upsert("m_fail", 30, true, true)
	upsert("m_disabled", 1, false, true)
	upsert("m_hidden", 2, true, false)

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	start := now.Add(-24 * time.Hour)

	// m_ok: bucket 0 (oldest) 100%, bucket 22 50%, bucket 23 0%; overall 2/4 = 5000 bps.
	// Duration sum 4000ms, output tokens 150 -> 1000ms avg latency, 37.5 avg tps.
	m6SeedPublicUsage(t, st, "u1", "m_ok", start.Add(10*time.Minute), 200, "", 1000, 100)
	m6SeedPublicUsage(t, st, "u2", "m_ok", now.Add(-2*time.Hour+10*time.Minute), 200, "", 1000, 50)
	m6SeedPublicUsage(t, st, "u3", "m_ok", now.Add(-2*time.Hour+20*time.Minute), 500, "", 1000, 0)
	m6SeedPublicUsage(t, st, "u4", "m_ok", now.Add(-30*time.Minute), 200, "upstream_error", 1000, 0)
	// Outside rolling window / future rows must be ignored.
	m6SeedPublicUsage(t, st, "u_old", "m_ok", now.Add(-25*time.Hour), 200, "", 9999, 9999)
	m6SeedPublicUsage(t, st, "u_future", "m_ok", now.Add(time.Minute), 200, "", 9999, 9999)

	// Failed sample with non-empty server error_code but HTTP 200 counts as failure, never as no samples.
	m6SeedPublicUsage(t, st, "u_fail", "m_fail", now.Add(-10*time.Minute), 200, "upstream_stream_error", 500, 10)

	// Filtered models still receive usage rows but must not appear or shift ordering.
	m6SeedPublicUsage(t, st, "u_disabled", "m_disabled", now.Add(-5*time.Minute), 200, "", 2000, 100)
	m6SeedPublicUsage(t, st, "u_hidden", "m_hidden", now.Add(-5*time.Minute), 200, "", 2000, 100)

	got, err := st.ListPublicModelMetrics(ctx, now)
	if err != nil {
		t.Fatalf("ListPublicModelMetrics: %v", err)
	}
	if len(got) != 3 || got[0].ID != "m_ok" || got[1].ID != "m_empty" || got[2].ID != "m_fail" {
		t.Fatalf("unexpected model order/filtering: %+v", got)
	}

	okItem := got[0]
	if okItem.SuccessRateBPS == nil || *okItem.SuccessRateBPS != 5000 ||
		okItem.AvgLatencyMs == nil || *okItem.AvgLatencyMs != 1000 ||
		okItem.AvgTPS == nil || *okItem.AvgTPS != 37.5 {
		t.Fatalf("m_ok aggregates mismatch: %+v", okItem)
	}
	if len(okItem.Sparkline24h) != 24 {
		t.Fatalf("m_ok sparkline len = %d, want 24", len(okItem.Sparkline24h))
	}
	for i, bucket := range okItem.Sparkline24h {
		switch i {
		case 0:
			if bucket == nil || *bucket != 10_000 {
				t.Fatalf("bucket 0 = %v, want 10000", bucket)
			}
		case 22:
			if bucket == nil || *bucket != 5000 {
				t.Fatalf("bucket 22 = %v, want 5000", bucket)
			}
		case 23:
			if bucket == nil || *bucket != 0 {
				t.Fatalf("bucket 23 = %v, want 0", bucket)
			}
		default:
			if bucket != nil {
				t.Fatalf("bucket %d = %d, want nil", i, *bucket)
			}
		}
	}

	emptyItem := got[1]
	if emptyItem.SuccessRateBPS != nil || emptyItem.AvgLatencyMs != nil || emptyItem.AvgTPS != nil {
		t.Fatalf("no-sample model fabricated metrics: %+v", emptyItem)
	}
	if len(emptyItem.Sparkline24h) != 24 {
		t.Fatalf("m_empty sparkline len = %d, want 24", len(emptyItem.Sparkline24h))
	}
	for i, bucket := range emptyItem.Sparkline24h {
		if bucket != nil {
			t.Fatalf("no-sample bucket %d = %d, want nil", i, *bucket)
		}
	}

	failItem := got[2]
	if failItem.SuccessRateBPS == nil || *failItem.SuccessRateBPS != 0 ||
		failItem.AvgLatencyMs == nil || *failItem.AvgLatencyMs != 500 ||
		failItem.AvgTPS == nil || *failItem.AvgTPS != 20 {
		t.Fatalf("m_fail aggregates mismatch: %+v", failItem)
	}
	if failItem.Sparkline24h[23] == nil || *failItem.Sparkline24h[23] != 0 {
		t.Fatalf("m_fail bucket 23 = %v, want 0", failItem.Sparkline24h[23])
	}
}

func TestM6PublicMetricsEmptyStore(t *testing.T) {
	got, err := openM5Store(t).ListPublicModelMetrics(t.Context(), time.Now().UTC())
	if err != nil {
		t.Fatalf("ListPublicModelMetrics empty: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("empty metrics = %#v, want non-nil empty slice", got)
	}
}

func TestM6PublicMetricsExcludesClientErrorsAndMatchesStatusSamples(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	site := "metrics.example.test"
	siteCtx := WithStatusSite(ctx, site)

	for i, id := range []string{"m_mixed", "m_only_excluded"} {
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: id, DisplayName: id, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: true,
			VisibleInStorefront: true, SortOrder: (i + 1) * 10,
		}); err != nil {
			t.Fatalf("upsert model %s: %v", id, err)
		}
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	sampleAt := now.Add(-2 * time.Minute)
	seq := 0
	seed := func(modelID string, status int, errorCode string, durationMs, outputTokens int64) {
		t.Helper()
		seq++
		reqID := fmt.Sprintf("%s_%03d", modelID, seq)
		if err := st.writeStatusRequest(siteCtx, st.db, reqID, modelID, sampleAt, false); err != nil {
			t.Fatalf("writeStatusRequest %s: %v", reqID, err)
		}
		m6SeedPublicUsage(t, st, reqID, modelID, sampleAt, status, errorCode, durationMs, outputTokens)
	}

	// Included rows for m_mixed: 2 successes + 4 server failures = 6 total.
	// Duration sum = 100 + 300 + 200*4 = 1200ms -> avg 200ms.
	// Output tokens sum = 100 + 100 = 200 -> avg TPS 166.67.
	// Success rate = 2 * 10000 / 6 = 3333 bps.
	seed("m_mixed", 200, "", 100, 100)
	seed("m_mixed", 201, "", 300, 100)
	seed("m_mixed", 500, "", 200, 0)
	seed("m_mixed", 200, "upstream_error", 200, 0)
	seed("m_mixed", 499, "stream_error", 200, 0)
	seed("m_mixed", 200, "custom_server_fault", 200, 0)

	// Excluded rows injected into both models with extreme latency/token values.
	for _, modelID := range []string{"m_mixed", "m_only_excluded"} {
		for _, status := range []int{400, 401, 403, 404, 422, 429, 499, 302, 100} {
			seed(modelID, status, "", 99_999, 99_999)
		}
		for _, errCode := range []string{
			"client_aborted",
			"client_canceled",
			"client_cancelled",
			"content_blocked",
			"guardrail_blocked",
			"upstream_client_error",
			"task_cancelled",
			"cancelled",
		} {
			seed(modelID, 200, errCode, 99_999, 99_999)
			seed(modelID, 499, errCode, 99_999, 99_999)
			seed(modelID, 500, errCode, 99_999, 99_999)
		}
		seed(modelID, 400, "invalid_request_error", 99_999, 99_999)
		seed(modelID, 429, "rate_limit_exceeded", 99_999, 99_999)
	}

	got, err := st.ListPublicModelMetrics(ctx, now)
	if err != nil {
		t.Fatalf("ListPublicModelMetrics: %v", err)
	}
	if len(got) != 2 || got[0].ID != "m_mixed" || got[1].ID != "m_only_excluded" {
		t.Fatalf("unexpected models: %+v", got)
	}

	mixed := got[0]
	if mixed.SuccessRateBPS == nil || *mixed.SuccessRateBPS != 3333 {
		t.Fatalf("m_mixed SuccessRateBPS = %v, want 3333", mixed.SuccessRateBPS)
	}
	if mixed.AvgLatencyMs == nil || *mixed.AvgLatencyMs != 200 {
		t.Fatalf("m_mixed AvgLatencyMs = %v, want 200", mixed.AvgLatencyMs)
	}
	if mixed.AvgTPS == nil || *mixed.AvgTPS != 166.67 {
		t.Fatalf("m_mixed AvgTPS = %v, want 166.67", mixed.AvgTPS)
	}
	if mixed.Sparkline24h[23] == nil || *mixed.Sparkline24h[23] != 3333 {
		t.Fatalf("m_mixed sparkline[23] = %v, want 3333", mixed.Sparkline24h[23])
	}

	excludedOnly := got[1]
	if excludedOnly.SuccessRateBPS != nil || excludedOnly.AvgLatencyMs != nil || excludedOnly.AvgTPS != nil {
		t.Fatalf("m_only_excluded fabricated metrics: %+v", excludedOnly)
	}
	for i, bucket := range excludedOnly.Sparkline24h {
		if bucket != nil {
			t.Fatalf("m_only_excluded sparkline[%d] = %d, want nil", i, *bucket)
		}
	}

	samples, err := st.StatusSamples(ctx, site, now)
	if err != nil {
		t.Fatalf("StatusSamples: %v", err)
	}
	var mixedTotal, mixedFailed, excludedTotal int
	for _, sample := range samples {
		switch sample.ModelID {
		case "m_mixed":
			mixedTotal++
			if sample.Failed {
				mixedFailed++
			}
		case "m_only_excluded":
			excludedTotal++
		}
	}
	if mixedTotal != 6 || mixedFailed != 4 || excludedTotal != 0 {
		t.Fatalf("StatusSamples mismatch: mixedTotal=%d mixedFailed=%d excludedTotal=%d", mixedTotal, mixedFailed, excludedTotal)
	}
}

func TestM13LegacyConsoleConfigDefaultsPlansOn(t *testing.T) {
	st := openM5Store(t)
	ctx := t.Context()
	cfg, err := st.ConsoleConfig(ctx)
	if err != nil || !cfg.PortalModules.Plans {
		t.Fatalf("fresh console config: %+v, %v", cfg, err)
	}
	if _, err := st.SQLDB().ExecContext(ctx,
		`INSERT INTO settings (key, value_json, revision, updated_by, updated_at) VALUES ('console_config', ?, 1, 'admin', ?)`,
		`{"portal_modules":{"billing":false,"keys":false}}`, st.nowParam(time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.ConsoleConfig(ctx)
	if err != nil || !cfg.PortalModules.Plans || cfg.PortalModules.Billing || cfg.PortalModules.Keys || cfg.RedeemPurchaseURL != "" {
		t.Fatalf("legacy console config: %+v, %v", cfg, err)
	}
	plans := false
	purchaseURL := "https://codes.example.test/buy"
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		ConsoleConfig: &domain.ConsoleConfigPatch{PortalModules: &domain.PortalModulesPatch{Plans: &plans}, RedeemPurchaseURL: &purchaseURL},
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.ConsoleConfig(ctx)
	if err != nil || cfg.PortalModules.Plans || cfg.PortalModules.Billing || cfg.PortalModules.Keys || cfg.RedeemPurchaseURL != purchaseURL {
		t.Fatalf("stored legacy console config patch: %+v, %v", cfg, err)
	}
	if revision := m6PublicConsoleRowRevision(t, st); revision != 2 {
		t.Fatalf("legacy console_config revision = %d, want 2", revision)
	}
}

func TestM14RedeemPurchaseURLStorePatchAndAudit(t *testing.T) {
	st := openM5Store(t)
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	seen := map[string]bool{}
	const purchaseURL = "https://codes.example.test/buy?lang=zh"
	padded := " \u3000" + purchaseURL + "\u00a0 "
	clear := ""
	reg := true
	for _, tc := range []struct {
		name    string
		patch   domain.ConsoleConfigPatch
		wantURL string
		changed bool
	}{
		{"set and trim", domain.ConsoleConfigPatch{RedeemPurchaseURL: &padded}, purchaseURL, true},
		{"omit and preserve", domain.ConsoleConfigPatch{RegistrationEnabled: &reg}, purchaseURL, false},
		{"clear", domain.ConsoleConfigPatch{RedeemPurchaseURL: &clear}, "", true},
		{"clear again", domain.ConsoleConfigPatch{RedeemPurchaseURL: &clear}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := st.SaveSettingsAtomic(t.Context(), actor, domain.SettingsAtomicPatch{ConsoleConfig: &tc.patch})
			if err != nil || snap.ConsoleConfig.RedeemPurchaseURL != tc.wantURL {
				t.Fatalf("save redeem purchase URL = %q, %v", snap.ConsoleConfig.RedeemPurchaseURL, err)
			}
			cfg, err := st.ConsoleConfig(t.Context())
			if err != nil || cfg.RedeemPurchaseURL != tc.wantURL {
				t.Fatalf("reload redeem purchase URL = %q, %v", cfg.RedeemPurchaseURL, err)
			}
			logs, err := st.ListAuditLogs(t.Context(), 10)
			if err != nil {
				t.Fatal(err)
			}
			// Consecutive settings writes can share a timestamp.
			var added []domain.AuditEntry
			for _, entry := range logs {
				if !seen[entry.ID] {
					added = append(added, entry)
				}
			}
			if len(added) != 1 {
				t.Fatalf("expected one new redeem purchase URL audit entry, got %d", len(added))
			}
			entry := added[0]
			seen[entry.ID] = true
			if entry.Action != "settings.console_config.update" {
				t.Fatalf("unexpected redeem purchase URL audit action: %q", entry.Action)
			}
			var detail map[string]any
			if err := json.Unmarshal(entry.Detail, &detail); err != nil || detail["redeem_purchase_url_changed"] != tc.changed ||
				detail["has_redeem_purchase_url"] != (tc.wantURL != "") || strings.Contains(string(entry.Detail), purchaseURL) {
				t.Fatalf("unexpected redeem purchase URL audit detail: %s, %v", entry.Detail, err)
			}
		})
	}
}

func TestM6ConsoleConfigStorePatchPreserveClearAtomic(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}

	faq := []domain.FAQItem{{Question: "  How?  ", Answer: "  Plain answer.  "}}
	endpoints := []domain.GatewayEndpoint{{Name: "  API ", Description: "  desc ", URL: " https://gateway.example.test/v1 "}}
	snap, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &faq, GatewayEndpoints: &endpoints},
	})
	if err != nil {
		t.Fatalf("initial console_config save: %v", err)
	}
	gotFAQ := snap.ConsoleConfig.FAQList()
	gotEP := snap.ConsoleConfig.GatewayEndpointList()
	if len(gotFAQ) != 1 || gotFAQ[0].Question != "How?" || gotFAQ[0].Answer != "Plain answer." {
		t.Fatalf("FAQ not normalized/persisted: %+v", gotFAQ)
	}
	if len(gotEP) != 1 || gotEP[0].Name != "API" || gotEP[0].Description != "desc" || gotEP[0].URL != "https://gateway.example.test/v1" {
		t.Fatalf("endpoints not normalized/persisted: %+v", gotEP)
	}

	// Omission preserves both new fields while updating other console flags.
	reg := true
	snap, err = st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		ConsoleConfig: &domain.ConsoleConfigPatch{RegistrationEnabled: &reg},
	})
	if err != nil {
		t.Fatalf("omitted patch: %v", err)
	}
	if !snap.ConsoleConfig.RegistrationEnabled || len(snap.ConsoleConfig.FAQList()) != 1 || len(snap.ConsoleConfig.GatewayEndpointList()) != 1 {
		t.Fatalf("omitted patch erased FAQ/endpoints: %+v", snap.ConsoleConfig)
	}
	loaded, err := st.ConsoleConfig(ctx)
	if err != nil || !loaded.RegistrationEnabled || len(loaded.FAQList()) != 1 || len(loaded.GatewayEndpointList()) != 1 {
		t.Fatalf("reloaded config mismatch: %+v err=%v", loaded, err)
	}

	// Explicit empty slices clear stored values.
	emptyFAQ := []domain.FAQItem{}
	emptyEP := []domain.GatewayEndpoint{}
	snap, err = st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &emptyFAQ, GatewayEndpoints: &emptyEP},
	})
	if err != nil {
		t.Fatalf("clear patch: %v", err)
	}
	if snap.ConsoleConfig.FAQItems == nil || snap.ConsoleConfig.GatewayEndpoints == nil ||
		len(snap.ConsoleConfig.FAQList()) != 0 || len(snap.ConsoleConfig.GatewayEndpointList()) != 0 {
		t.Fatalf("explicit [] did not clear: %+v", snap.ConsoleConfig)
	}
	// Omission after clear keeps the cleared state.
	snap, err = st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		ConsoleConfig: &domain.ConsoleConfigPatch{RegistrationEnabled: &reg},
	})
	if err != nil || snap.ConsoleConfig.FAQItems == nil || snap.ConsoleConfig.GatewayEndpoints == nil ||
		len(snap.ConsoleConfig.FAQList()) != 0 || len(snap.ConsoleConfig.GatewayEndpointList()) != 0 {
		t.Fatalf("omission after clear changed empty config: %+v err=%v", snap.ConsoleConfig, err)
	}

	// Initialize commerce then verify an invalid console_config rollback is atomic.
	rev0 := int64(0)
	cny := domain.CNY
	margin := int64(100)
	syncFX := false
	if _, err := st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		Commerce: &domain.CommerceSettingsPatch{Revision: &rev0, BaseCurrency: &cny, MarginFloorBPS: &margin, SyncFX: &syncFX},
	}); err != nil {
		t.Fatalf("init commerce: %v", err)
	}
	auditBefore, err := st.ListAuditLogs(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}
	commerceBefore, err := st.CommerceSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev1 := int64(1)
	newMargin := int64(999)
	newSync := true
	badFAQ := make([]domain.FAQItem, domain.MaxConsoleFAQItems+1)
	for i := range badFAQ {
		badFAQ[i] = domain.FAQItem{Question: "Q", Answer: "A"}
	}
	_, err = st.SaveSettingsAtomic(ctx, actor, domain.SettingsAtomicPatch{
		Commerce:      &domain.CommerceSettingsPatch{Revision: &rev1, MarginFloorBPS: &newMargin, SyncFX: &newSync},
		ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &badFAQ},
	})
	if !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("atomic invalid console_config err = %v, want ErrInvalidConfig", err)
	}
	commerceAfter, err := st.CommerceSettings(ctx)
	if err != nil || commerceAfter != commerceBefore {
		t.Fatalf("commerce mutated on invalid console_config: before=%+v after=%+v err=%v", commerceBefore, commerceAfter, err)
	}
	auditAfter, err := st.ListAuditLogs(ctx, 200)
	if err != nil || len(auditAfter) != len(auditBefore) {
		t.Fatalf("audit logs changed on invalid atomic update: before=%d after=%d err=%v", len(auditBefore), len(auditAfter), err)
	}
	loaded, err = st.ConsoleConfig(ctx)
	if err != nil || len(loaded.FAQList()) != 0 || len(loaded.GatewayEndpointList()) != 0 {
		t.Fatalf("console config changed on invalid atomic update: %+v err=%v", loaded, err)
	}
}

func m6PublicConsoleAuditCount(t *testing.T, st *Store) int64 {
	t.Helper()
	var n int64
	if err := st.db.QueryRowContext(t.Context(), st.rebind(`SELECT COUNT(*) FROM admin_audit_logs WHERE action = ?`), "settings.console_config.update").Scan(&n); err != nil {
		t.Fatalf("count console_config audits: %v", err)
	}
	return n
}

func m6PublicConsoleRowRevision(t *testing.T, st *Store) int64 {
	t.Helper()
	var rev int64
	err := st.db.QueryRowContext(t.Context(), st.rebind(`SELECT revision FROM settings WHERE key = ?`), "console_config").Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	if err != nil {
		t.Fatalf("read console_config revision: %v", err)
	}
	return rev
}

func m6PublicRunConcurrentPatches(st *Store, actor domain.Actor, patches [2]domain.SettingsAtomicPatch) [2]error {
	var (
		results [2]error
		wg      sync.WaitGroup
	)
	start := make(chan struct{})
	for i := range patches {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = st.SaveSettingsAtomic(context.Background(), actor, patches[i])
		}(i)
	}
	close(start)
	wg.Wait()
	return results
}

func m6PublicOpenConcurrencyPostgresStore(t *testing.T, dsn string) *Store {
	t.Helper()
	ctx := t.Context()
	adminDB, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open postgres admin connection: %v", err)
	}
	adminDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = adminDB.Close() })

	schema := newID("m6_public_conc")
	if _, err := adminDB.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create isolated postgres schema %s: %v", schema, err)
	}
	t.Cleanup(func() {
		dropCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := adminDB.ExecContext(dropCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop isolated postgres schema %s: %v", schema, err)
		}
	})

	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		t.Fatalf("postgres concurrency test requires URL DSN, got %q: %v", dsn, err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatalf("open isolated postgres pool: %v", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	t.Cleanup(func() { _ = db.Close() })
	st := &Store{db: db, driver: DriverPostgres}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate isolated postgres schema %s: %v", schema, err)
	}
	return st
}

func exerciseM6ConsoleConfigConcurrency(t *testing.T, st *Store) {
	t.Helper()
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if got := m6PublicConsoleAuditCount(t, st); got != 0 {
		t.Fatalf("fresh concurrency store audits = %d, want 0", got)
	}
	if got := m6PublicConsoleRowRevision(t, st); got != 0 {
		t.Fatalf("fresh concurrency store console_config revision = %d, want 0", got)
	}

	// Missing-row race: both transactions start with no console_config row and
	// patch independent fields; neither update may overwrite the other.
	faq0 := []domain.FAQItem{{Question: "Q0", Answer: "A0"}}
	ep0 := []domain.GatewayEndpoint{{Name: "EP0", Description: "D0", URL: "https://gateway.example.test/0"}}
	errs := m6PublicRunConcurrentPatches(st, actor, [2]domain.SettingsAtomicPatch{
		{ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &faq0}},
		{ConsoleConfig: &domain.ConsoleConfigPatch{GatewayEndpoints: &ep0}},
	})
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("missing-row concurrent saves errs = %v, %v", errs[0], errs[1])
	}
	cfg0, err := st.ConsoleConfig(t.Context())
	if err != nil {
		t.Fatalf("load console config after missing-row race: %v", err)
	}
	if got := cfg0.FAQList(); len(got) != 1 || got[0].Question != "Q0" {
		t.Fatalf("missing-row race lost FAQ patch: %+v", got)
	}
	if got := cfg0.GatewayEndpointList(); len(got) != 1 || got[0].Name != "EP0" {
		t.Fatalf("missing-row race lost gateway endpoint patch: %+v", got)
	}
	if got := m6PublicConsoleRowRevision(t, st); got != 2 {
		t.Fatalf("missing-row race console_config revision = %d, want 2", got)
	}
	if got := m6PublicConsoleAuditCount(t, st); got != 2 {
		t.Fatalf("missing-row race audits = %d, want 2", got)
	}

	// Existing-row races across multiple rounds: each disjoint FAQ/endpoint
	// patch must preserve the other side and produce exactly one audit entry.
	var wantRev int64 = 2
	var wantAudit int64 = 2
	for round := 1; round <= 8; round++ {
		faq := []domain.FAQItem{{Question: fmt.Sprintf("Q%d", round), Answer: fmt.Sprintf("A%d", round)}}
		ep := []domain.GatewayEndpoint{{Name: fmt.Sprintf("EP%d", round), Description: "D", URL: fmt.Sprintf("https://gateway.example.test/%d", round)}}
		errs = m6PublicRunConcurrentPatches(st, actor, [2]domain.SettingsAtomicPatch{
			{ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &faq}},
			{ConsoleConfig: &domain.ConsoleConfigPatch{GatewayEndpoints: &ep}},
		})
		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("round %d concurrent saves errs = %v, %v", round, errs[0], errs[1])
		}
		cfg, err := st.ConsoleConfig(t.Context())
		if err != nil {
			t.Fatalf("round %d load console config: %v", round, err)
		}
		if got := cfg.FAQList(); len(got) != 1 || got[0].Question != fmt.Sprintf("Q%d", round) {
			t.Fatalf("round %d lost FAQ patch: %+v", round, got)
		}
		if got := cfg.GatewayEndpointList(); len(got) != 1 || got[0].Name != fmt.Sprintf("EP%d", round) {
			t.Fatalf("round %d lost endpoint patch: %+v", round, got)
		}
		wantRev += 2
		wantAudit += 2
		if got := m6PublicConsoleRowRevision(t, st); got != wantRev {
			t.Fatalf("round %d console_config revision = %d, want %d", round, got, wantRev)
		}
		if got := m6PublicConsoleAuditCount(t, st); got != wantAudit {
			t.Fatalf("round %d console_config audits = %d, want %d", round, got, wantAudit)
		}
	}

	// Existing row with disjoint non-list fields versus list fields: the
	// registration/module/purchase link patch and the FAQ/endpoint patch must both survive.
	reg := true
	keysOff := false
	tasksOff := false
	purchaseURL := "https://codes.example.test/concurrent"
	faqFinal := []domain.FAQItem{{Question: "Q-final", Answer: "A-final"}}
	epFinal := []domain.GatewayEndpoint{{Name: "EP-final", Description: "D-final", URL: "https://gateway.example.test/final"}}
	errs = m6PublicRunConcurrentPatches(st, actor, [2]domain.SettingsAtomicPatch{
		{ConsoleConfig: &domain.ConsoleConfigPatch{
			RegistrationEnabled: &reg,
			PortalModules:       &domain.PortalModulesPatch{Keys: &keysOff, Tasks: &tasksOff},
			RedeemPurchaseURL:   &purchaseURL,
		}},
		{ConsoleConfig: &domain.ConsoleConfigPatch{FAQItems: &faqFinal, GatewayEndpoints: &epFinal}},
	})
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("final disjoint concurrent saves errs = %v, %v", errs[0], errs[1])
	}
	cfg, err := st.ConsoleConfig(t.Context())
	if err != nil {
		t.Fatalf("load final console config: %v", err)
	}
	if !cfg.RegistrationEnabled || cfg.PortalModules.Keys || cfg.PortalModules.Tasks || !cfg.PortalModules.Overview {
		t.Fatalf("disjoint concurrent race lost registration/module patch: %+v", cfg)
	}
	if cfg.RedeemPurchaseURL != purchaseURL {
		t.Fatalf("disjoint concurrent race lost redeem purchase URL: %q", cfg.RedeemPurchaseURL)
	}
	if got := cfg.FAQList(); len(got) != 1 || got[0].Question != "Q-final" {
		t.Fatalf("disjoint concurrent race lost FAQ patch: %+v", got)
	}
	if got := cfg.GatewayEndpointList(); len(got) != 1 || got[0].Name != "EP-final" {
		t.Fatalf("disjoint concurrent race lost endpoint patch: %+v", got)
	}
	if got := m6PublicConsoleRowRevision(t, st); got != wantRev+2 {
		t.Fatalf("final console_config revision = %d, want %d", got, wantRev+2)
	}
	if got := m6PublicConsoleAuditCount(t, st); got != wantAudit+2 {
		t.Fatalf("final console_config audits = %d, want %d", got, wantAudit+2)
	}
}

func TestM6ConsoleConfigConcurrentDisjointPatches(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		st, err := Open(t.Context(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "m6-public-concurrency"})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		exerciseM6ConsoleConfigConcurrency(t, st)
	})
	if dsn := strings.TrimSpace(os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			exerciseM6ConsoleConfigConcurrency(t, m6PublicOpenConcurrencyPostgresStore(t, dsn))
		})
	}
}
