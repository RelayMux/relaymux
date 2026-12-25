package compute

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestModalOnboardingConcurrentAccounts(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-discovery-store-secret-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	drv := NewModalDriver(ModalDriverConfig{})
	var identities sync.Map
	drv.exchange = func(_ context.Context, data []byte) ([]byte, error) {
		var req map[string]string
		if err := json.Unmarshal(data, &req); err != nil {
			return nil, err
		}
		if req["action"] == "health" {
			if len(req) != 1 {
				t.Error("readiness sent a task or credentials")
			}
			return json.Marshal(LauncherReadiness{OK: true, Status: "ready", LauncherVersion: "v0.3.1",
				ProtocolVersion: 1, RunnerSHA256: EmbeddedModalRunnerSHA256()})
		}
		account := req["modal_token_id"]
		if req["modal_token_secret"] != "secret-"+account || req["egress_mode"] != "direct" ||
			req["proxy_url"] != "" || req["deployment_id"] != "" {
			t.Error("unexpected credential or target in the isolated request")
		}
		for _, key := range []string{"connection_id", "job_id"} {
			if _, seen := identities.LoadOrStore(req[key], true); req[key] == "" || seen {
				t.Errorf("missing or reused %s", key)
			}
		}
		workspace, environment := "ta-"+account, "stage-"+account
		switch req["action"] {
		case "discover_target":
			if req["workspace_id"] != "" || req["environment_name"] != "" {
				t.Error("discovery used an existing target")
			}
			return json.Marshal(runnerResponse{
				OK: true, WorkspaceID: workspace, WorkspaceName: account, Environments: []string{environment},
			})
		case "list_secrets":
			if req["workspace_id"] != workspace || req["environment_name"] != environment {
				t.Error("Secret inventory used another account's target")
			}
			return json.Marshal(runnerResponse{OK: true, SecretNames: []string{"registry-" + account}})
		default:
			return nil, errors.New("unexpected action")
		}
	}
	svc := NewService(st, nil, nil, nil, WithEnabled(true), WithDrivers(drv))
	if _, err := svc.CheckModalLauncherReadiness(ctx, "0.3.1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckModalLauncherReadiness(ctx, "0.3.0"); ControlErrorCategory(err) != "launcher" {
		t.Fatalf("launcher release mismatch: %v", err)
	}
	for _, account := range []string{"alpha", "beta"} {
		t.Run(account, func(t *testing.T) {
			t.Parallel()
			input := ConnectionDiscoveryInput{TokenID: account, TokenSecret: "secret-" + account, EgressMode: domain.EgressDirect}
			got, err := svc.DiscoverModalTarget(t.Context(), input)
			if err != nil || got.WorkspaceID != "ta-"+account || len(got.Environments) != 1 || got.Environments[0].Name != "stage-"+account {
				t.Fatalf("incorrect discovery: %+v, %v", got, err)
			}
			input.WorkspaceID, input.EnvironmentName = got.WorkspaceID, got.Environments[0].Name
			names, err := svc.ListModalSecrets(t.Context(), input)
			if err != nil || len(names) != 1 || names[0] != "registry-"+account {
				t.Fatalf("incorrect Secret names: %v, %v", names, err)
			}
		})
	}
}

func TestModalOnboardingRejectsUnavailableProxyBeforeDispatch(t *testing.T) {
	drv := NewModalDriver(ModalDriverConfig{})
	drv.exchange = func(context.Context, []byte) ([]byte, error) {
		t.Fatal("dispatched an invalid proxy selection")
		return nil, nil
	}
	svc := NewService(nil, nil, nil, nil, WithEnabled(true), WithDrivers(drv))
	_, err := svc.DiscoverModalTarget(t.Context(), ConnectionDiscoveryInput{
		TokenID: "fixture", TokenSecret: "fixture-secret", EgressMode: domain.EgressProxyRequired,
	})
	if ControlErrorCategory(err) != "proxy" {
		t.Fatalf("required proxy without a binding: %v", err)
	}
}
