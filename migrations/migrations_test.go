package migrations

import (
	"strings"
	"testing"
)

var expectedMigrationVersions = []string{
	"0001_init.sql",
	"0002_m1_core.sql",
	"0003_m2_commerce.sql",
	"0004_settlement_recovery.sql",
	"0005_m3_multimodal.sql",
	"0006_m5_console.sql",
	"0007_api_key_secret_ciphertext.sql",
	"0008_m8_compute.sql",
	"0009_m9_workloads.sql",
	"0010_m925_execution.sql",
	"0011_provider_outbound_profiles.sql",
	"0012_auth_security_hardening.sql",
	"0013_model_capabilities.sql",
	"0014_m16_modal_isolation.sql",
	"0015_session_observability.sql",
	"0016_m18_price_reference.sql",
	"0017_m18_reference_publication.sql",
	"0018_m18_payment_settlement.sql",
	"0019_m18_status_timeline.sql",
	"0020_m18_ledger_maintenance.sql",
	"0021_m18_reference_contract_drafts.sql",
	"0022_m18_status_maintenance.sql",
	"0023_m18_reference_effective_at.sql",
	"0024_m18_reference_replay_usage.sql",
	"0025_m18_reference_price_plans.sql",
	"0026_m18_currency_epochs.sql",
	"0027_m18_monthly_contract_periods.sql",
	"0028_m18_checkout_entitlements.sql",
	"0029_m18_ledger_cutover.sql",
	"0030_m18_public_status_sampling.sql",
	"0031_m18_reference_rollouts.sql",
	"0032_modal_connection_target.sql",
	"0033_modal_scaledown_override.sql",
	"0034_reference_auto_sync.sql",
	"0035_concurrency_shaping.sql",
	"0036_multi_unit_entitlements.sql",
}

func TestForDialect(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		files, err := ForDialect(dialect)
		if err != nil {
			t.Fatalf("ForDialect(%q) error = %v", dialect, err)
		}
		if len(files) == 0 {
			t.Fatalf("ForDialect(%q) returned 0 migrations", dialect)
		}
	}
	if _, err := ForDialect("mysql"); err == nil {
		t.Fatal("expected error for unsupported dialect")
	}
}

func TestDialectMigrationParity(t *testing.T) {
	sqliteFiles, err := ForDialect("sqlite")
	if err != nil {
		t.Fatalf("ForDialect(sqlite): %v", err)
	}
	postgresFiles, err := ForDialect("postgres")
	if err != nil {
		t.Fatalf("ForDialect(postgres): %v", err)
	}
	if len(sqliteFiles) != len(expectedMigrationVersions) {
		t.Fatalf("sqlite migration count = %d, want %d", len(sqliteFiles), len(expectedMigrationVersions))
	}
	if len(postgresFiles) != len(sqliteFiles) {
		t.Fatalf("dialect migration count mismatch: sqlite=%d postgres=%d", len(sqliteFiles), len(postgresFiles))
	}
	foundM5 := false
	for i, want := range expectedMigrationVersions {
		if sqliteFiles[i].Version != want {
			t.Fatalf("sqlite[%d] version = %q, want %q", i, sqliteFiles[i].Version, want)
		}
		if postgresFiles[i].Version != sqliteFiles[i].Version {
			t.Fatalf("dialect version mismatch at %d: sqlite=%q postgres=%q", i, sqliteFiles[i].Version, postgresFiles[i].Version)
		}
		if strings.TrimSpace(sqliteFiles[i].SQL) == "" || strings.TrimSpace(postgresFiles[i].SQL) == "" {
			t.Fatalf("migration %q has empty SQL for one dialect", want)
		}
		if i >= 16 && want != "0020_m18_ledger_maintenance.sql" && want != "0033_modal_scaledown_override.sql" && want != "0036_multi_unit_entitlements.sql" && sqliteFiles[i].SQL != postgresFiles[i].SQL {
			t.Fatalf("migration %q differs across dialects", want)
		}
		if want == "0006_m5_console.sql" {
			foundM5 = true
			for _, ddl := range []string{"announcements", "idx_usage_created_model", "idx_usage_provider_created", "idx_orders_status_created", "idx_subs_status_expires"} {
				if !strings.Contains(sqliteFiles[i].SQL, ddl) || !strings.Contains(postgresFiles[i].SQL, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
		}
		if want == "0007_api_key_secret_ciphertext.sql" {
			if !strings.Contains(sqliteFiles[i].SQL, "key_ciphertext") || !strings.Contains(postgresFiles[i].SQL, "key_ciphertext") {
				t.Fatalf("migration %q missing key_ciphertext in one dialect", want)
			}
		}
		if want == "0011_provider_outbound_profiles.sql" {
			if sqliteFiles[i].SQL != postgresFiles[i].SQL ||
				!strings.Contains(sqliteFiles[i].SQL, "outbound_profile_json TEXT NOT NULL DEFAULT '{}'") ||
				!strings.Contains(sqliteFiles[i].SQL, "auth_config_enc TEXT NOT NULL DEFAULT ''") {
				t.Fatal("provider outbound migration differs across dialects or lacks compatible defaults")
			}
		}
		if want == "0012_auth_security_hardening.sql" {
			sqlite, postgres := sqliteFiles[i].SQL, postgresFiles[i].SQL
			if !strings.Contains(sqlite, "ALTER TABLE users ADD COLUMN totp_last_used_step INTEGER NOT NULL DEFAULT 0") ||
				!strings.Contains(sqlite, "ALTER TABLE api_keys ADD COLUMN allowed_ips_json TEXT NOT NULL DEFAULT '[]'") ||
				strings.Replace(sqlite, "step INTEGER", "step BIGINT", 1) != postgres {
				t.Fatal("auth security migrations lack compatible columns or defaults")
			}
		}
		if want == "0013_model_capabilities.sql" {
			if sqliteFiles[i].SQL != postgresFiles[i].SQL ||
				!strings.Contains(sqliteFiles[i].SQL, "capabilities_json TEXT NOT NULL DEFAULT '{}'") {
				t.Fatal("model capabilities migration differs across dialects or lacks compatible defaults")
			}
		}
		if want == "0015_session_observability.sql" && (sqliteFiles[i].SQL != postgresFiles[i].SQL ||
			!strings.Contains(sqliteFiles[i].SQL, "session_source TEXT NOT NULL DEFAULT ''") ||
			!strings.Contains(sqliteFiles[i].SQL, "CHECK (session_source IN ('', 'explicit', 'fingerprint', 'random'))")) {
			t.Fatal("session source constraint or parity mismatch")
		}
		if want == "0014_m16_modal_isolation.sql" {
			if sqliteFiles[i].SQL != postgresFiles[i].SQL ||
				!strings.Contains(sqliteFiles[i].SQL, "synthetic_hostname TEXT NOT NULL DEFAULT ''") ||
				!strings.Contains(sqliteFiles[i].SQL, "namespace_prefix TEXT NOT NULL DEFAULT ''") ||
				!strings.Contains(sqliteFiles[i].SQL, "last_egress_ip TEXT NOT NULL DEFAULT ''") ||
				!strings.Contains(sqliteFiles[i].SQL, "compute_connection_id TEXT REFERENCES compute_connections(id)") {
				t.Fatal("m16 modal isolation migration differs across dialects or lacks required columns")
			}
		}
		if want == "0033_modal_scaledown_override.sql" {
			sqlite, postgres := sqliteFiles[i].SQL, postgresFiles[i].SQL
			for _, ddl := range []string{
				"ALTER TABLE compute_deployments ADD COLUMN scaledown_window_override INTEGER CHECK (scaledown_window_override BETWEEN 2 AND 3600)",
				"ALTER TABLE compute_deployments ADD COLUMN scaledown_window_observed INTEGER CHECK (scaledown_window_observed BETWEEN 2 AND 3600)",
				"ALTER TABLE compute_deployments ADD COLUMN scaledown_sync_status TEXT NOT NULL DEFAULT 'inherited'",
				"CHECK (scaledown_sync_status IN ('inherited', 'synced', 'pending', 'mismatch', 'failed'))",
				"ALTER TABLE compute_deployments ADD COLUMN scaledown_sync_error TEXT NOT NULL DEFAULT ''",
				"ALTER TABLE compute_deployments ADD COLUMN scaledown_synced_at ",
			} {
				if !strings.Contains(sqlite, ddl) || !strings.Contains(postgres, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
			if !strings.Contains(sqlite, "scaledown_synced_at TEXT;") ||
				!strings.Contains(postgres, "scaledown_synced_at TIMESTAMPTZ;") ||
				strings.Replace(sqlite, "scaledown_synced_at TEXT", "scaledown_synced_at TIMESTAMPTZ", 1) != postgres {
				t.Fatal("scaledown override migration differs across dialects beyond synced_at timestamp type")
			}
		}
		if want == "0034_reference_auto_sync.sql" {
			for _, ddl := range []string{
				"active_version_id TEXT REFERENCES price_reference_versions(id)",
				"pending_version_id TEXT REFERENCES price_reference_versions(id)",
				"breaker_status TEXT NOT NULL DEFAULT 'normal' CHECK (breaker_status IN ('normal', 'tripped'))",
				"breaker_reason TEXT NOT NULL DEFAULT ''",
				"breaker_alerts_json TEXT NOT NULL DEFAULT '[]'",
				"CREATE TABLE model_reference_pricing",
				"CHECK (pricing_mode IN ('fixed', 'follow_reference'))",
				"CHECK (multiplier_ppm > 0)",
			} {
				if !strings.Contains(sqliteFiles[i].SQL, ddl) || !strings.Contains(postgresFiles[i].SQL, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
		}
		if want == "0035_concurrency_shaping.sql" {
			for _, ddl := range []string{
				"ALTER TABLE models ADD COLUMN traffic_policy_json TEXT NOT NULL DEFAULT '{}';",
				"ALTER TABLE providers ADD COLUMN rpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0);",
				"ALTER TABLE providers ADD COLUMN tpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (tpm_limit >= 0);",
				"ALTER TABLE providers ADD COLUMN max_queue_wait_ms INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_wait_ms >= 0);",
				"ALTER TABLE providers ADD COLUMN max_queue_depth INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_depth >= 0);",
			} {
				if !strings.Contains(sqliteFiles[i].SQL, ddl) || !strings.Contains(postgresFiles[i].SQL, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
		}
		if want == "0036_multi_unit_entitlements.sql" {
			for _, ddl := range []string{
				"quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests'))",
				"quota_total",
				"stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel'))",
				"model_weights_json TEXT NOT NULL DEFAULT '{}'",
				"output_token_weight",
				"CHECK (quota_total IS NOT NULL OR quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL)",
				"CHECK (window_kind IN ('total','5h','7d'))",
				"DROP INDEX IF EXISTS idx_active_subscription;",
				"CREATE UNIQUE INDEX idx_active_queue_subscription ON user_subscriptions(user_id) WHERE status = 'active' AND stacking_mode = 'queue';",
				"CREATE INDEX IF NOT EXISTS idx_user_subs_active_lookup ON user_subscriptions(user_id, status, expires_at);",
				"window_total_id TEXT REFERENCES subscription_window_usage(id)",
				"hold_units",
				"settled_units",
			} {
				if !strings.Contains(sqliteFiles[i].SQL, ddl) || !strings.Contains(postgresFiles[i].SQL, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
			for _, trigger := range []string{
				"ledger_gate_subscription_plans_insert",
				"ledger_gate_subscription_plans_update",
				"ledger_gate_subscription_plans_delete",
				"ledger_gate_subscription_window_usage_insert",
				"ledger_gate_subscription_window_usage_update",
				"ledger_gate_subscription_window_usage_delete",
			} {
				if !strings.Contains(sqliteFiles[i].SQL, trigger) {
					t.Fatalf("sqlite migration %q missing recreated trigger %q", want, trigger)
				}
			}
		}
		if want == "0008_m8_compute.sql" {
			for _, ddl := range []string{"drain_state", "idx_async_tasks_route_active", "compute_connections", "compute_artifacts", "compute_deployments", "compute_revisions", "compute_jobs"} {
				if !strings.Contains(sqliteFiles[i].SQL, ddl) || !strings.Contains(postgresFiles[i].SQL, ddl) {
					t.Fatalf("migration %q missing %q in one dialect", want, ddl)
				}
			}
		}
	}
	if !foundM5 {
		t.Fatal("expected 0006_m5_console.sql in dialect parity check")
	}
}
