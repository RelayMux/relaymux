package store

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM10GuardrailBatchParity(t *testing.T) {
	test := func(t *testing.T, st *Store) {
		ctx := t.Context()
		actor := domain.Actor{UserID: "test"}
		template := domain.GuardrailRule{Scope: "post", Action: "shadow", Enabled: true}
		rules, err := st.BatchCreateGuardrailRules(ctx, actor, "  Alpha\r\n\nalpha\nbeta", template)
		if err != nil || len(rules) != 2 || rules[0].Pattern != "Alpha" || rules[1].Scope != "post" || rules[1].Action != "shadow" {
			t.Fatalf("imported rules: %+v %v", rules, err)
		}
		if rules, err := st.BatchCreateGuardrailRules(ctx, actor, "ALPHA\nBETA", template); err != nil || len(rules) != 0 {
			t.Fatalf("repeated import: %+v %v", rules, err)
		}
		if _, err := st.BatchCreateGuardrailRules(ctx, actor, "gamma\n"+strings.Repeat("x", 4097), template); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("oversize keyword was accepted: %v", err)
		}
		all, err := st.ListGuardrailRules(ctx, false)
		if err != nil || len(all) != 2 {
			t.Fatalf("failed import partially inserted rules: %+v %v", all, err)
		}
		logs, err := st.ListAuditLogs(ctx, 10)
		if err != nil || len(logs) != 1 || logs[0].Action != "guardrails.rule.batch_create" {
			t.Fatalf("expected one audit for the entire import: %+v %v", logs, err)
		}
	}
	t.Run("sqlite", func(t *testing.T) { test(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { test(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}
