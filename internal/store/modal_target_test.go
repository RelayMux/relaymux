package store

import (
	"errors"
	"github.com/RelayMux/relaymux/internal/domain"
	"os"
	"testing"
)

func TestBoundComputeTarget(t *testing.T) {
	run := func(t *testing.T, st *Store) {
		ctx := t.Context()
		actor := domain.Actor{UserID: "operator"}
		c := domain.ComputeConnection{Name: "first", Driver: domain.ComputeDriverModal, Enabled: true, WorkspaceID: "ta-test", EnvironmentName: "staging"}
		first, err := st.CreateComputeConnection(ctx, actor, c)
		if err != nil {
			t.Fatal(err)
		}
		if first.WorkspaceID != c.WorkspaceID || first.EnvironmentName != c.EnvironmentName {
			t.Fatal("connection target was lost")
		}
		c.Name = "second"
		if _, err = st.CreateComputeConnection(ctx, actor, c); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("duplicate target: %v", err)
		}
		first.EnvironmentName = "production"
		if _, err = st.UpdateComputeConnection(ctx, actor, first); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("retargeted connection: %v", err)
		}
		c.EgressMode = domain.EgressProxyRequired
		if _, err = st.CreateComputeConnection(ctx, actor, c); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("missing required proxy: %v", err)
		}
		c.EgressMode = domain.EgressDirect
		c.WorkspaceID = ""
		if _, err = st.CreateComputeConnection(ctx, actor, c); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatalf("partial target: %v", err)
		}
		c.EnvironmentName = ""
		draft, err := st.CreateComputeConnection(ctx, actor, c)
		if err != nil {
			t.Fatal(err)
		}
		draft.WorkspaceID, draft.EnvironmentName = "ta-other", "development"
		if _, err = st.UpdateComputeConnection(ctx, actor, draft); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("sqlite", func(t *testing.T) { run(t, upgradeCommerce(t, DriverSQLite, ":memory:")) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { run(t, upgradeCommerce(t, DriverPostgres, dsn)) })
	}
}
