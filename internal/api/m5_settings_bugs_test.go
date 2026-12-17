package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

type m5Caller struct {
	t     *testing.T
	srv   *Server
	token string
	csrf  string
}

func m5NewAdminCaller(t *testing.T) (*Server, *store.Store, m5Caller) {
	t.Helper()
	srv, st := openM1TestServer(t)
	pass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(t.Context(), "m5-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	_, token, sess, err := srv.AuthService().Login(t.Context(), admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login admin: %v", err)
	}
	return srv, st, m5Caller{t: t, srv: srv, token: token, csrf: sess.CSRFToken}
}

func (c m5Caller) do(method, path, body string, want int) string {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: c.token})
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set(auth.CSRFHeaderName, c.csrf)
	}
	w := httptest.NewRecorder()
	c.srv.ServeHTTP(w, req)
	if w.Code != want {
		c.t.Fatalf("%s %s status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

func m5JSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return string(raw)
}

type m5SettingsSnapshot struct {
	Revision       int64                     `json:"revision"`
	BaseCurrency   domain.Currency           `json:"base_currency"`
	MarginFloorBPS int64                     `json:"margin_floor_bps"`
	SyncFX         bool                      `json:"sync_fx"`
	Settings       domain.CommerceSettings   `json:"settings"`
	Guardrails     domain.GuardrailsSettings `json:"guardrails"`
	Paymux         domain.PaymuxSettings     `json:"paymux"`
	MediaS3        domain.S3Config           `json:"media_s3"`
	BackupS3       domain.S3Config           `json:"backup_s3"`
	ConsoleConfig  domain.ConsoleConfig      `json:"console_config"`
	FXStatus       string                    `json:"fx_status"`
}

func TestM5GuardrailsSaveOnUninitializedDBLeavesCommerceUntouched(t *testing.T) {
	_, _, c := m5NewAdminCaller(t)
	const settingsPath = "/api/v1/admin/settings"
	var snap m5SettingsSnapshot
	if err := json.Unmarshal([]byte(c.do(http.MethodPut, settingsPath, `{"guardrails":{"mode":"shadow"}}`, http.StatusOK)), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Revision != 0 || snap.Settings.Revision != 0 || snap.Settings.BaseCurrency != "" {
		t.Fatalf("uninitialized commerce was synthetically populated: top=%+v settings=%+v", snap, snap.Settings)
	}
	if snap.Guardrails.Mode != domain.GuardrailsShadow {
		t.Fatalf("guardrails patch not saved: %+v", snap.Guardrails)
	}
	// An initial commerce update without an explicit currency must fail validation.
	c.do(http.MethodPut, settingsPath, `{"revision":0,"margin_floor_bps":100,"sync_fx":false}`, http.StatusBadRequest)
	var current m5SettingsSnapshot
	if err := json.Unmarshal([]byte(c.do(http.MethodGet, settingsPath, "", http.StatusOK)), &current); err != nil {
		t.Fatal(err)
	}
	if current.Settings.Revision != 0 || current.Settings.BaseCurrency != "" {
		t.Fatalf("uninitialized commerce changed unexpectedly: %+v", current.Settings)
	}
}

func TestM5ProviderUpdatePreservesExtraHeaders(t *testing.T) {
	_, _, c := m5NewAdminCaller(t)
	raw := c.do(http.MethodPost, "/api/v1/admin/providers", m5JSON(t, map[string]any{
		"name":          "M5 Provider",
		"protocol_type": "openai_chat",
		"base_url":      "https://provider.example.test",
		"api_key":       "sk-test",
		"extra_headers": map[string]string{"X-Custom": "v1"},
		"enabled":       true,
	}), http.StatusCreated)
	var created domain.Provider
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}
	if created.ExtraHeaders["X-Custom"] != "v1" {
		t.Fatalf("expected initial extra_headers, got %+v", created.ExtraHeaders)
	}
	path := "/api/v1/admin/providers/" + created.ID
	put := func(extra map[string]string, include bool) domain.Provider {
		body := map[string]any{
			"name":          "M5 Provider",
			"protocol_type": "openai_chat",
			"base_url":      "https://provider.example.test",
			"enabled":       true,
		}
		if include {
			body["extra_headers"] = extra
		}
		var got domain.Provider
		if err := json.Unmarshal([]byte(c.do(http.MethodPut, path, m5JSON(t, body), http.StatusOK)), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	preserved := put(nil, false)
	if len(preserved.ExtraHeaders) != 1 || preserved.ExtraHeaders["X-Custom"] != "v1" {
		t.Fatalf("PUT without extra_headers overwrote headers: %+v", preserved.ExtraHeaders)
	}
	updated := put(map[string]string{"X-New": "v2"}, true)
	if len(updated.ExtraHeaders) != 1 || updated.ExtraHeaders["X-New"] != "v2" {
		t.Fatalf("PUT with extra_headers did not update: %+v", updated.ExtraHeaders)
	}
	cleared := put(map[string]string{}, true)
	if len(cleared.ExtraHeaders) != 0 {
		t.Fatalf("PUT with empty extra_headers did not clear: %+v", cleared.ExtraHeaders)
	}
}

func TestM5AtomicSettingsPartialAndRollback(t *testing.T) {
	_, st, c := m5NewAdminCaller(t)
	ctx := t.Context()
	const (
		settingsPath = "/api/v1/admin/settings"
		extSecret    = "ext-secret-m5"
		mediaSecret  = "media-secret-m5"
		backupSecret = "backup-secret-m5"
		paymuxSecret = "paymux-secret-m5"
	)
	putSnap := func(body any) m5SettingsSnapshot {
		t.Helper()
		raw := c.do(http.MethodPut, settingsPath, m5JSON(t, body), http.StatusOK)
		for _, secret := range []string{extSecret, mediaSecret, backupSecret, paymuxSecret} {
			if strings.Contains(raw, secret) {
				t.Fatalf("settings response leaked secret %q: %s", secret, raw)
			}
		}
		var snap m5SettingsSnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			t.Fatalf("decode settings response: %v body=%s", err, raw)
		}
		return snap
	}
	getSnap := func() (m5SettingsSnapshot, string) {
		t.Helper()
		raw := c.do(http.MethodGet, settingsPath, "", http.StatusOK)
		for _, secret := range []string{extSecret, mediaSecret, backupSecret, paymuxSecret} {
			if strings.Contains(raw, secret) {
				t.Fatalf("GET settings leaked secret %q: %s", secret, raw)
			}
		}
		var snap m5SettingsSnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			t.Fatalf("decode GET settings: %v body=%s", err, raw)
		}
		return snap, raw
	}
	assertSecrets := func() {
		t.Helper()
		gr, err := st.GuardrailsSettingsWithSecret(ctx, true)
		if err != nil || gr.ExternalAPIKey != extSecret {
			t.Fatalf("guardrails secret lost: got=%q err=%v", gr.ExternalAPIKey, err)
		}
		pm, err := st.PaymuxSettings(ctx, true)
		if err != nil || pm.Secret != paymuxSecret {
			t.Fatalf("paymux secret lost: got=%q err=%v", pm.Secret, err)
		}
		ms, err := st.MediaS3Settings(ctx, true)
		if err != nil || ms.SecretAccessKey != mediaSecret {
			t.Fatalf("media_s3 secret lost: got=%q err=%v", ms.SecretAccessKey, err)
		}
		bs, err := st.BackupS3Settings(ctx, true)
		if err != nil || bs.SecretAccessKey != backupSecret {
			t.Fatalf("backup_s3 secret lost: got=%q err=%v", bs.SecretAccessKey, err)
		}
	}
	assertGuardrails := func(g domain.GuardrailsSettings, mode string) {
		t.Helper()
		if g.Mode != mode || g.FailurePolicy != domain.GuardrailsFailOpen || g.ExternalURL != "https://moderation.example.test/check" ||
			g.ExternalModel != "mod-model" || !g.HasExternalAPIKey || g.ExternalTimeoutMs != 1500 ||
			len(g.ExemptTiers) != 1 || g.ExemptTiers[0] != "vip" || len(g.ExemptModels) != 1 || g.ExemptModels[0] != "m-exempt" {
			t.Fatalf("guardrails not preserved (mode=%s): %+v", mode, g)
		}
	}
	assertPaymux := func(p domain.PaymuxSettings) {
		t.Helper()
		if !p.Enabled || p.Endpoint != "https://paymux.example.test" || !p.HasSecret {
			t.Fatalf("paymux not preserved: %+v", p)
		}
	}
	assertMediaS3 := func(s domain.S3Config, bucket string) {
		t.Helper()
		if !s.Enabled || s.Endpoint != "https://s3.example.test" || s.Region != "us-east-1" || s.Bucket != bucket ||
			s.Prefix != "custom-m" || s.AccessKeyID != "AKID" || !s.HasSecret || s.ForcePathStyle ||
			s.SignedURLTTLSec != 1800 || s.RetentionDays != 14 || s.MaxStageBytes != 10485760 || s.ScheduleHours != 0 {
			t.Fatalf("media_s3 not preserved (bucket=%s): %+v", bucket, s)
		}
	}
	assertBackupS3 := func(s domain.S3Config, bucket string) {
		t.Helper()
		if !s.Enabled || s.Endpoint != "https://s3.example.test" || s.Region != "us-east-1" || s.Bucket != bucket ||
			s.Prefix != "bkp" || s.AccessKeyID != "AKID" || !s.HasSecret || !s.ForcePathStyle ||
			s.SignedURLTTLSec != 900 || s.RetentionDays != 7 || s.MaxStageBytes != 256<<20 || s.ScheduleHours != 12 {
			t.Fatalf("backup_s3 not preserved (bucket=%s): %+v", bucket, s)
		}
	}
	assertConsole := func(cfg domain.ConsoleConfig, tasks bool) {
		t.Helper()
		pm := cfg.PortalModules
		if !cfg.RegistrationEnabled || !pm.Overview || !pm.Models || !pm.Keys || !pm.Usage || pm.Tasks != tasks || !pm.Billing || !pm.Playground {
			t.Fatalf("console_config not preserved (tasks=%v): %+v", tasks, cfg)
		}
	}

	initial := map[string]any{
		"revision":         0,
		"base_currency":    "CNY",
		"margin_floor_bps": 100,
		"sync_fx":          false,
		"guardrails": map[string]any{
			"mode":                "enforce",
			"failure_policy":      "fail_open",
			"external_url":        "https://moderation.example.test/check",
			"external_model":      "mod-model",
			"external_api_key":    extSecret,
			"external_timeout_ms": 1500,
			"exempt_tiers":        []string{"vip"},
			"exempt_models":       []string{"m-exempt"},
		},
		"paymux": map[string]any{"enabled": true, "endpoint": "https://paymux.example.test", "secret": paymuxSecret},
		"media_s3": map[string]any{
			"enabled": true, "endpoint": "https://s3.example.test", "region": "us-east-1", "bucket": "media-bucket",
			"prefix": "custom-m", "access_key_id": "AKID", "secret_access_key": mediaSecret,
			"force_path_style": false, "signed_url_ttl_sec": 1800, "retention_days": 14, "max_stage_bytes": 10485760,
		},
		"backup_s3": map[string]any{
			"enabled": true, "endpoint": "https://s3.example.test", "region": "us-east-1", "bucket": "backup-bucket",
			"prefix": "bkp", "access_key_id": "AKID", "secret_access_key": backupSecret,
			"force_path_style": true, "schedule_hours": 12,
		},
		"console_config": map[string]any{
			"registration_enabled": true,
			"portal_modules": map[string]any{
				"overview": true, "models": true, "keys": true, "usage": true, "tasks": false, "billing": true, "playground": true,
			},
		},
	}
	snap := putSnap(initial)
	if snap.Revision != 1 || snap.BaseCurrency != domain.CNY || snap.MarginFloorBPS != 100 || snap.SyncFX || snap.Settings.Revision != 1 {
		t.Fatalf("unexpected initial commerce snapshot: %+v", snap)
	}
	assertGuardrails(snap.Guardrails, "enforce")
	assertPaymux(snap.Paymux)
	assertMediaS3(snap.MediaS3, "media-bucket")
	assertBackupS3(snap.BackupS3, "backup-bucket")
	assertConsole(snap.ConsoleConfig, false)
	assertSecrets()

	getSnapInitial, _ := getSnap()
	if getSnapInitial.Settings.Revision != 1 || getSnapInitial.Settings.BaseCurrency != domain.CNY ||
		getSnapInitial.ConsoleConfig != snap.ConsoleConfig || getSnapInitial.FXStatus != "missing" {
		t.Fatalf("GET settings mismatch: %+v", getSnapInitial)
	}

	// Partial nested commerce update keeps every other section and secret intact.
	snap = putSnap(map[string]any{"commerce": map[string]any{"revision": 1, "margin_floor_bps": 250}})
	if snap.Revision != 2 || snap.Settings.Revision != 2 || snap.Settings.BaseCurrency != domain.CNY ||
		snap.Settings.MarginFloorBPS != 250 || snap.Settings.SyncFX {
		t.Fatalf("commerce partial update mismatch: %+v", snap)
	}
	assertGuardrails(snap.Guardrails, "enforce")
	assertPaymux(snap.Paymux)
	assertMediaS3(snap.MediaS3, "media-bucket")
	assertBackupS3(snap.BackupS3, "backup-bucket")
	assertConsole(snap.ConsoleConfig, false)
	assertSecrets()

	// Partial guardrails update preserves external fields and does not bump commerce revision.
	snap = putSnap(map[string]any{"guardrails": map[string]any{"mode": "shadow"}})
	if snap.Revision != 2 || snap.Settings.Revision != 2 || snap.Settings.MarginFloorBPS != 250 {
		t.Fatalf("commerce revision changed on guardrails-only update: %+v", snap)
	}
	assertGuardrails(snap.Guardrails, "shadow")
	assertPaymux(snap.Paymux)
	assertMediaS3(snap.MediaS3, "media-bucket")
	assertBackupS3(snap.BackupS3, "backup-bucket")
	assertConsole(snap.ConsoleConfig, false)
	assertSecrets()

	// Partial media_s3 update preserves prefix/flags/limits/secret.
	snap = putSnap(map[string]any{"media_s3": map[string]any{"bucket": "new-media-bucket"}})
	if snap.Settings.Revision != 2 {
		t.Fatalf("commerce revision changed on media_s3-only update: %+v", snap)
	}
	assertGuardrails(snap.Guardrails, "shadow")
	assertPaymux(snap.Paymux)
	assertMediaS3(snap.MediaS3, "new-media-bucket")
	assertBackupS3(snap.BackupS3, "backup-bucket")
	assertConsole(snap.ConsoleConfig, false)
	assertSecrets()

	// Partial backup_s3 update preserves schedule_hours and secret.
	snap = putSnap(map[string]any{"backup_s3": map[string]any{"bucket": "b2"}})
	if snap.Settings.Revision != 2 {
		t.Fatalf("commerce revision changed on backup_s3-only update: %+v", snap)
	}
	assertMediaS3(snap.MediaS3, "new-media-bucket")
	assertBackupS3(snap.BackupS3, "b2")
	assertGuardrails(snap.Guardrails, "shadow")
	assertPaymux(snap.Paymux)
	assertConsole(snap.ConsoleConfig, false)
	assertSecrets()

	// Partial console_config update preserves registration and other modules.
	snap = putSnap(map[string]any{"console_config": map[string]any{
		"portal_modules": map[string]any{"tasks": true},
	}})
	if snap.Settings.Revision != 2 {
		t.Fatalf("commerce revision changed on console_config-only update: %+v", snap)
	}
	assertConsole(snap.ConsoleConfig, true)
	assertGuardrails(snap.Guardrails, "shadow")
	assertPaymux(snap.Paymux)
	assertMediaS3(snap.MediaS3, "new-media-bucket")
	assertBackupS3(snap.BackupS3, "b2")
	assertSecrets()

	current, _ := getSnap()
	if current.Settings.Revision != 2 || current.Settings.BaseCurrency != domain.CNY || current.Settings.MarginFloorBPS != 250 {
		t.Fatalf("GET after partial updates mismatch: %+v", current.Settings)
	}
	assertConsole(current.ConsoleConfig, true)

	logsBefore, err := st.ListAuditLogs(ctx, 200)
	if err != nil {
		t.Fatal(err)
	}

	// Atomic rollback: valid commerce mutation + invalid media_s3 must write nothing.
	c.do(http.MethodPut, settingsPath, m5JSON(t, map[string]any{
		"commerce": map[string]any{"revision": 2, "base_currency": "CNY", "margin_floor_bps": 999, "sync_fx": true},
		"media_s3": map[string]any{"enabled": true, "endpoint": "ftp://bad"},
	}), http.StatusBadRequest)
	current, _ = getSnap()
	if current.Settings.Revision != 2 || current.Settings.BaseCurrency != domain.CNY ||
		current.Settings.MarginFloorBPS != 250 || current.Settings.SyncFX {
		t.Fatalf("commerce mutated despite invalid media_s3: %+v", current.Settings)
	}
	assertMediaS3(current.MediaS3, "new-media-bucket")
	assertGuardrails(current.Guardrails, "shadow")
	logsAfter, err := st.ListAuditLogs(ctx, 200)
	if err != nil || len(logsAfter) != len(logsBefore) {
		t.Fatalf("audit logs changed on failed atomic update: before=%d after=%d err=%v", len(logsBefore), len(logsAfter), err)
	}

	// Atomic rollback: valid commerce mutation + invalid guardrails must write nothing.
	c.do(http.MethodPut, settingsPath, m5JSON(t, map[string]any{
		"commerce":   map[string]any{"revision": 2, "base_currency": "CNY", "margin_floor_bps": 777, "sync_fx": true},
		"guardrails": map[string]any{"mode": "bogus"},
	}), http.StatusBadRequest)
	current, _ = getSnap()
	if current.Settings.Revision != 2 || current.Settings.BaseCurrency != domain.CNY ||
		current.Settings.MarginFloorBPS != 250 || current.Settings.SyncFX {
		t.Fatalf("commerce mutated despite invalid guardrails: %+v", current.Settings)
	}
	assertGuardrails(current.Guardrails, "shadow")
	logsAfter, err = st.ListAuditLogs(ctx, 200)
	if err != nil || len(logsAfter) != len(logsBefore) {
		t.Fatalf("audit logs changed on failed guardrails update: before=%d after=%d err=%v", len(logsBefore), len(logsAfter), err)
	}

	// Stale commerce revision with a valid guardrails change must also roll back entirely.
	c.do(http.MethodPut, settingsPath, m5JSON(t, map[string]any{
		"commerce":   map[string]any{"revision": 1, "margin_floor_bps": 888},
		"guardrails": map[string]any{"mode": "enforce"},
	}), http.StatusConflict)
	current, _ = getSnap()
	if current.Settings.Revision != 2 || current.Settings.MarginFloorBPS != 250 {
		t.Fatalf("commerce mutated despite stale revision: %+v", current.Settings)
	}
	assertGuardrails(current.Guardrails, "shadow")
	logsAfter, err = st.ListAuditLogs(ctx, 200)
	if err != nil || len(logsAfter) != len(logsBefore) {
		t.Fatalf("audit logs changed on stale revision update: before=%d after=%d err=%v", len(logsBefore), len(logsAfter), err)
	}
}

func TestM5TierAndOverridePartialPreserve(t *testing.T) {
	srv, st, c := m5NewAdminCaller(t)
	raw := c.do(http.MethodPost, "/api/v1/admin/tiers", m5JSON(t, map[string]any{
		"id":              "tier_m5",
		"slug":            "m5-pro",
		"name":            "M5 Pro",
		"allowed_models":  []string{"*"},
		"rpm_limit":       60,
		"max_concurrency": 5,
		"max_async_tasks": 12,
		"is_default":      true,
		"sort_order":      25,
	}), http.StatusCreated)
	var created domain.AccessTier
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}
	tierPath := "/api/v1/admin/tiers/" + created.ID
	updatedRaw := c.do(http.MethodPut, tierPath, m5JSON(t, map[string]any{"name": "M5 Pro Renamed"}), http.StatusOK)
	var updated domain.AccessTier
	if err := json.Unmarshal([]byte(updatedRaw), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Name != "M5 Pro Renamed" || updated.Slug != "m5-pro" || updated.RPMLimit != 60 || updated.MaxConcurrency != 5 ||
		updated.MaxAsyncTasks != 12 || !updated.IsDefault || updated.SortOrder != 25 ||
		len(updated.AllowedModels) != 1 || updated.AllowedModels[0] != "*" {
		t.Fatalf("tier update did not preserve omitted fields: %+v", updated)
	}

	user, err := srv.AuthService().CreateUser(t.Context(), "m5-user@example.test", rand.Text()+"U1!", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	overridePath := "/api/v1/admin/users/" + user.ID + "/tier"
	var ov domain.UserTierOverride
	if err := json.Unmarshal([]byte(c.do(http.MethodPut, overridePath, m5JSON(t, map[string]any{
		"tier_id":                  "tier_m5",
		"rpm_limit_override":       120,
		"max_concurrency_override": 8,
		"max_async_tasks_override": 9,
		"bypass_rate_limits":       true,
	}), http.StatusOK)), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.RPMLimitOverride == nil || *ov.RPMLimitOverride != 120 || ov.MaxConcurrencyOverride == nil || *ov.MaxConcurrencyOverride != 8 ||
		ov.MaxAsyncTasksOverride == nil || *ov.MaxAsyncTasksOverride != 9 || !ov.BypassRateLimits {
		t.Fatalf("initial override mismatch: %+v", ov)
	}

	ov = domain.UserTierOverride{}
	if err := json.Unmarshal([]byte(c.do(http.MethodPut, overridePath, m5JSON(t, map[string]any{
		"tier_id": "tier_m5",
	}), http.StatusOK)), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.RPMLimitOverride == nil || *ov.RPMLimitOverride != 120 || ov.MaxConcurrencyOverride == nil || *ov.MaxConcurrencyOverride != 8 ||
		ov.MaxAsyncTasksOverride == nil || *ov.MaxAsyncTasksOverride != 9 || !ov.BypassRateLimits {
		t.Fatalf("partial override update erased omitted fields: %+v", ov)
	}

	ov = domain.UserTierOverride{}
	if err := json.Unmarshal([]byte(c.do(http.MethodPut, overridePath, `{"tier_id":"tier_m5","rpm_limit_override":null}`, http.StatusOK)), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.RPMLimitOverride != nil || ov.MaxConcurrencyOverride == nil || *ov.MaxConcurrencyOverride != 8 ||
		ov.MaxAsyncTasksOverride == nil || *ov.MaxAsyncTasksOverride != 9 || !ov.BypassRateLimits {
		t.Fatalf("explicit null did not clear only rpm override: %+v", ov)
	}
	stored, ok, err := st.GetUserTierOverride(t.Context(), user.ID)
	if err != nil || !ok || stored.RPMLimitOverride != nil || stored.MaxConcurrencyOverride == nil || *stored.MaxConcurrencyOverride != 8 {
		t.Fatalf("stored override mismatch: %+v ok=%v err=%v", stored, ok, err)
	}
}

func TestM5PlanUpdatePreservesSortOrder(t *testing.T) {
	_, _, c := m5NewAdminCaller(t)
	raw := c.do(http.MethodPost, "/api/v1/admin/plans", m5JSON(t, map[string]any{
		"name":           "M5 Plan",
		"price_micro":    1000000,
		"duration_days":  30,
		"quota_5h_micro": 500000,
		"model_scope":    []string{"*"},
		"sort_order":     15,
	}), http.StatusCreated)
	var plan domain.SubscriptionPlan
	if err := json.Unmarshal([]byte(raw), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Revision != 1 || plan.SortOrder != 15 {
		t.Fatalf("unexpected created plan: %+v", plan)
	}
	updatedRaw := c.do(http.MethodPut, "/api/v1/admin/plans/"+plan.ID, m5JSON(t, map[string]any{
		"revision":       1,
		"name":           "M5 Plan V2",
		"price_micro":    2000000,
		"duration_days":  30,
		"quota_5h_micro": 600000,
		"model_scope":    []string{"*"},
	}), http.StatusOK)
	var updated domain.SubscriptionPlan
	if err := json.Unmarshal([]byte(updatedRaw), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || updated.SortOrder != 15 || updated.Name != "M5 Plan V2" {
		t.Fatalf("plan update did not preserve sort_order: %+v", updated)
	}
}

func TestM5ModelUpdatePreservesHoldSortAndRetailSpec(t *testing.T) {
	_, _, c := m5NewAdminCaller(t)
	const retailSpec = `{"v":1,"items":[{"meter":"images","basis":1,"tiers":[{"price_micro":50000}]}]}`
	createdRaw := c.do(http.MethodPost, "/api/v1/admin/models", m5JSON(t, map[string]any{
		"id":                    "m5-items-model",
		"display_name":          "M5 Items",
		"modality":              "llm",
		"access_mode":           "public",
		"routing_strategy":      "failover",
		"sticky_enabled":        false,
		"sticky_ttl_sec":        300,
		"billing_mode":          "items",
		"retail_spec_json":      retailSpec,
		"min_hold_micro":        500000,
		"visible_in_storefront": true,
		"enabled":               true,
		"sort_order":            12,
	}), http.StatusOK)
	var created domain.Model
	if err := json.Unmarshal([]byte(createdRaw), &created); err != nil {
		t.Fatal(err)
	}
	if created.RetailRevision != 1 || created.MinHoldMicro != 500000 || created.SortOrder != 12 ||
		created.RetailSpecJSON != retailSpec || created.StickyTTLSec != 300 || created.StickyEnabled ||
		!created.VisibleInStorefront || !created.Enabled {
		t.Fatalf("unexpected created model: %+v", created)
	}

	updatedRaw := c.do(http.MethodPut, "/api/v1/admin/models/m5-items-model", m5JSON(t, map[string]any{
		"id":               "m5-items-model",
		"display_name":     "M5 Items Updated",
		"modality":         "llm",
		"access_mode":      "public",
		"routing_strategy": "failover",
		"billing_mode":     "items",
		"retail_revision":  1,
	}), http.StatusOK)
	var updated domain.Model
	if err := json.Unmarshal([]byte(updatedRaw), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.RetailRevision != 2 || updated.MinHoldMicro != 500000 || updated.SortOrder != 12 ||
		updated.RetailSpecJSON != retailSpec || updated.StickyTTLSec != 300 || updated.StickyEnabled ||
		!updated.VisibleInStorefront || !updated.Enabled || updated.DisplayName != "M5 Items Updated" {
		t.Fatalf("model update did not preserve omitted fields: %+v", updated)
	}

	// retail_revision CAS must remain strict for existing models.
	c.do(http.MethodPost, "/api/v1/admin/models", m5JSON(t, map[string]any{
		"id":              "m5-items-model",
		"billing_mode":    "items",
		"retail_revision": 0,
	}), http.StatusConflict)
}
