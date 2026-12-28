package main

import (
	"testing"
	"time"
)

func TestParsePoolConfigDefaultsAndCustom(t *testing.T) {
	cfg, err := parsePoolConfig(func(string) string { return "" })
	if err != nil {
		t.Fatalf("default parsePoolConfig: %v", err)
	}
	if cfg.DBMaxOpenConns != 50 || cfg.DBMaxIdleConns != 15 || cfg.DBConnMaxLifetime != 1800*time.Second {
		t.Fatalf("unexpected DB defaults: %+v", cfg)
	}
	if cfg.EgressMaxIdlePerHost != 128 || cfg.EgressMaxIdleConns != 256 || cfg.EgressMaxPooledProxy != 256 {
		t.Fatalf("unexpected egress defaults: %+v", cfg)
	}

	// Omitted DBMaxIdleConns auto-clamps to DBMaxOpenConns when max_open < 15.
	cfg, err = parsePoolConfig(mapEnv(map[string]string{
		"RELAYMUX_DB_MAX_OPEN_CONNS":         "10",
		"RELAYMUX_EGRESS_MAX_IDLE_PER_HOST":  "512",
		"RELAYMUX_EGRESS_MAX_POOLED_PROXIES": "400",
	}))
	if err != nil {
		t.Fatalf("custom parsePoolConfig: %v", err)
	}
	if cfg.DBMaxOpenConns != 10 || cfg.DBMaxIdleConns != 10 {
		t.Fatalf("expected DBMaxIdleConns clamped to 10, got %+v", cfg)
	}
	if cfg.EgressMaxIdlePerHost != 512 || cfg.EgressMaxIdleConns != 512 || cfg.EgressMaxPooledProxy != 400 {
		t.Fatalf("expected EgressMaxIdleConns auto-bumped to 512, got %+v", cfg)
	}
}

func TestParsePoolConfigValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"db_open_too_low", map[string]string{"RELAYMUX_DB_MAX_OPEN_CONNS": "2"}},
		{"db_open_too_high", map[string]string{"RELAYMUX_DB_MAX_OPEN_CONNS": "999"}},
		{"db_idle_gt_open", map[string]string{"RELAYMUX_DB_MAX_OPEN_CONNS": "10", "RELAYMUX_DB_MAX_IDLE_CONNS": "12"}},
		{"db_life_too_low", map[string]string{"RELAYMUX_DB_CONN_MAX_LIFETIME_SEC": "10"}},
		{"egress_per_host_bad", map[string]string{"RELAYMUX_EGRESS_MAX_IDLE_PER_HOST": "abc"}},
		{"egress_idle_lt_per_host", map[string]string{"RELAYMUX_EGRESS_MAX_IDLE_PER_HOST": "200", "RELAYMUX_EGRESS_MAX_IDLE_CONNS": "100"}},
		{"egress_proxies_too_high", map[string]string{"RELAYMUX_EGRESS_MAX_POOLED_PROXIES": "5000"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parsePoolConfig(mapEnv(tc.env)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}
