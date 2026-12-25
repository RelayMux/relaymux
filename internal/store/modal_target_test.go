package store

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestBoundComputeTarget(t *testing.T) {
	run := func(t *testing.T, st *Store) {
		ctx := t.Context()
		actor := domain.Actor{UserID: "operator"}
		c := domain.ComputeConnection{Name: "first", Driver: domain.ComputeDriverModal, Enabled: true, WorkspaceID: "ta-test", EnvironmentName: "stage.legacy"}
		first, err := st.CreateComputeConnection(ctx, actor, c)
		if err != nil {
			t.Fatal(err)
		}
		if first.WorkspaceID != c.WorkspaceID || first.EnvironmentName != c.EnvironmentName {
			t.Fatal("connection target was lost")
		}
		c.Name = "second"
		if _, err = st.CreateComputeConnection(ctx, actor, c); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), first.Name) {
			t.Fatalf("duplicate target: %v", err)
		}
		other := c
		other.Name, other.WorkspaceID = "other account", "ta-other"
		otherConn, err := st.CreateComputeConnection(ctx, actor, other)
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := st.GetComputeConnection(ctx, first.ID, false); err != nil ||
			saved.WorkspaceID != first.WorkspaceID || saved.Name != first.Name || otherConn.ID == first.ID {
			t.Fatalf("duplicate save changed an existing binding: %+v, %v", saved, err)
		}
		type outcome struct {
			connection domain.ComputeConnection
			err        error
		}
		results := make(chan outcome, 2)
		for _, name := range []string{"racer A", "racer B"} {
			candidate := c
			candidate.Name, candidate.EnvironmentName = name, "concurrent"
			go func() {
				saved, err := st.CreateComputeConnection(ctx, actor, candidate)
				results <- outcome{saved, err}
			}()
		}
		winner, loser := <-results, <-results
		if winner.err != nil {
			winner, loser = loser, winner
		}
		if winner.err != nil || !errors.Is(loser.err, domain.ErrConflict) ||
			!strings.Contains(loser.err.Error(), winner.connection.Name) {
			t.Fatalf("concurrent target save: winner error %v, loser error %v", winner.err, loser.err)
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
