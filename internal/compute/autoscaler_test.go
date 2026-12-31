package compute

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestScaledownTargetsCoverPinnedArtifacts(t *testing.T) {
	d := NewModalDriver(ModalDriverConfig{})
	for _, artifact := range BuiltinArtifacts() {
		target, err := d.scaledownTarget(artifact, nil)
		if err != nil {
			t.Fatal(artifact.ID, err)
		}
		bundle, err := trustedModalBundle(artifact)
		if err != nil || !strings.Contains(string(bundle.source), "class "+target.class+":") ||
			!strings.Contains(string(bundle.source), "def "+target.method+"(") {
			t.Fatalf("missing worker or method in %s: %+v", artifact.ID, target)
		}
	}
	build := domain.WorkloadBuild{Artifact: domain.ComputeArtifact{RuntimeSpecJSON: `{"idle_seconds":42}`}}
	target, err := d.scaledownTarget(build.Artifact, &build)
	if err != nil || target.defaultWindow != 42 || target.class != "Worker" || target.method != "run_job" || !target.applyAfterDeploy {
		t.Fatalf("portable target = %+v, %v", target, err)
	}

	// Ensure Python control-plane AUTOSCALER_WORKERS allowlist stays in lockstep
	// with Go scaledownWorkers across both embedded and scripts/compute copies.
	scriptControl, err := os.ReadFile(filepath.Join("..", "..", "scripts", "compute", "modal_control_ops.py"))
	if err != nil {
		t.Fatalf("read scripts/compute/modal_control_ops.py: %v", err)
	}
	embedNorm := bytes.ReplaceAll(embeddedModalControl, []byte("\r\n"), []byte("\n"))
	scriptNorm := bytes.ReplaceAll(scriptControl, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(embedNorm, scriptNorm) {
		t.Fatal("internal/compute/adapters/modal_control_ops.py and scripts/compute/modal_control_ops.py diverged")
	}
	controlText := string(embedNorm)
	for file, worker := range scaledownWorkers {
		entry := `"` + worker.class + `": "` + worker.method + `"`
		if !strings.Contains(controlText, entry) {
			t.Errorf("modal_control_ops.py AUTOSCALER_WORKERS missing %s for %s", entry, file)
		}
	}
}

func TestScopedScaledownUpdateFailuresAndRedeploy(t *testing.T) {
	ctx := t.Context()
	st, _, svc, _, _ := setupComputeTestEnv(t, NewFakeDriver("", ""))
	actor := domain.Actor{UserID: "scaledown-fixture"}
	artifacts := map[string]domain.ComputeArtifact{}
	for _, a := range BuiltinArtifacts() {
		if strings.HasPrefix(a.ID, "art-modal-minimax-h3") {
			saved, err := st.UpsertComputeArtifact(ctx, a)
			if err != nil {
				t.Fatal(err)
			}
			artifacts[a.ID] = saved
		}
	}
	lite, highspeed := artifacts["art-modal-minimax-h3-lite-v1"], artifacts["art-modal-minimax-h3-highspeed-v1"]
	var deps []domain.ComputeDeployment
	targets := map[string]domain.ComputeConnection{}
	for i, target := range []struct{ workspace, environment, namespace string }{
		{"ta-a", "stage", "nsa"}, {"ta-a", "prod", "nsp"}, {"ta-b", "stage", "nsb"},
	} {
		conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
			Name: target.namespace, Driver: domain.ComputeDriverModal, Enabled: true, EgressMode: domain.EgressDirect,
			WorkspaceID: target.workspace, EnvironmentName: target.environment, NamespacePrefix: target.namespace,
			CredentialJSON: `{"token_id":"` + target.workspace + `","token_secret":"fixture-` + target.workspace + `"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		app := target.namespace + "-app"
		if i == 2 {
			app = "nsa-app"
		}
		d, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
			Slug: target.namespace, AppName: app, RemoteAppID: "ap-" + target.namespace, ArtifactID: lite.ID,
			ConnectionID: conn.ID, Driver: conn.Driver, LifecycleState: domain.ComputeStateDeployed,
		})
		if err != nil {
			t.Fatal(err)
		}
		deps, targets[d.ID] = append(deps, d), conn
	}
	a1, a2, b1 := deps[0], deps[1], deps[2]
	windows := map[string]int{a1.ID: 60, a2.ID: 66, b1.ID: 77}
	mode := ""
	driver := NewModalDriver(ModalDriverConfig{})
	driver.exchange = func(_ context.Context, raw []byte) ([]byte, error) {
		var req struct {
			Action, App, ID, Connection, Workspace, Environment, Token, Worker, Method string
		}
		var in map[string]json.RawMessage
		if err := json.Unmarshal(raw, &in); err != nil {
			t.Fatal(err)
		}
		for name, dst := range map[string]*string{
			"action": &req.Action, "app_name": &req.App, "deployment_id": &req.ID, "connection_id": &req.Connection,
			"workspace_id": &req.Workspace, "environment_name": &req.Environment, "modal_token_id": &req.Token,
			"worker_class": &req.Worker, "worker_method": &req.Method,
		} {
			_ = json.Unmarshal(in[name], dst)
		}
		target := targets[req.ID]
		if req.Connection != target.ID || req.Workspace != target.WorkspaceID || req.Token != target.WorkspaceID ||
			req.Environment != target.EnvironmentName || (req.ID == b1.ID && req.App != a1.AppName) {
			t.Fatal("launcher received another target or credential")
		}
		if req.Action == "deploy" {
			var env map[string]string
			_ = json.Unmarshal(in["deploy_env"], &env)
			if env["RELAYMUX_SCALEDOWN_WINDOW"] != "20" {
				t.Fatalf("deploy override = %q", env["RELAYMUX_SCALEDOWN_WINDOW"])
			}
			windows[req.ID], _ = strconv.Atoi(env["RELAYMUX_SCALEDOWN_WINDOW"])
			return []byte(`{"ok":true,"remote_app_id":"ap-live","base_url":"https://worker.example.test"}`), nil
		}
		if req.Worker != "MiniMaxH3Worker" || req.Method != "generate" {
			t.Fatal("launcher received a target other than the H3 GPU Worker")
		}
		if req.Action == "autoscaler_update" {
			if mode == "update-failed" {
				return []byte(`{"ok":false,"error_category":"autoscaler_update","error":"fixture-ta-a"}`), nil
			}
			if mode != "mismatch" {
				if err := json.Unmarshal(in["scaledown_window"], &modeWindow{windows, req.ID}); err != nil {
					t.Fatal(err)
				}
			}
		} else if req.Action != "autoscaler_read" || in["scaledown_window"] != nil {
			t.Fatal("read changed the request target or sent a desired window")
		}
		if mode == "read-failed" {
			return []byte(`{"ok":false,"error_category":"autoscaler_read","error":"fixture-ta-a"}`), nil
		}
		return json.Marshal(map[string]any{"ok": true, "scaledown_window": windows[req.ID]})
	}
	svc.registry.Register(driver)

	check := func(d domain.ComputeDeployment, want domain.ScaledownSyncStatus, observed int, err error) {
		t.Helper()
		if err != nil || d.ScaledownSyncStatus != want || d.ScaledownWindowObserved == nil || *d.ScaledownWindowObserved != observed ||
			strings.Contains(d.ScaledownSyncError, "fixture-ta-a") {
			t.Fatalf("want %s/%d, got %+v, %v", want, observed, d, err)
		}
	}
	others := func() {
		t.Helper()
		for _, pair := range []struct {
			id     string
			window int
		}{{a2.ID, 66}, {b1.ID, 77}} {
			d, err := svc.ReadScaledownWindow(ctx, actor, pair.id)
			check(d, domain.ScaledownMismatch, pair.window, err)
		}
	}
	d, err := svc.ReadScaledownWindow(ctx, actor, a1.ID)
	check(d, domain.ScaledownInherited, 60, err)
	others()
	value := 20
	for _, fail := range []string{"update-failed", "read-failed", "mismatch"} {
		mode = fail
		windows[a1.ID] = 60
		d, err = svc.UpdateScaledownWindow(ctx, actor, a1.ID, &value)
		want := domain.ScaledownFailed
		if fail == "mismatch" {
			want = domain.ScaledownMismatch
		}
		check(d, want, 60, err)
		if d.ScaledownWindowOverride == nil || *d.ScaledownWindowOverride != 20 {
			t.Fatal("did not retain desired value on failure")
		}
	}
	mode = "read-failed"
	d, err = svc.SyncScaledownWindow(ctx, actor, a1.ID)
	last := d.ScaledownSyncedAt
	check(d, domain.ScaledownFailed, 60, err)
	mode = ""
	d, err = svc.ReadScaledownWindow(ctx, actor, a1.ID)
	check(d, domain.ScaledownFailed, 20, err)
	if last == nil || d.ScaledownSyncedAt.Before(*last) {
		t.Fatal("lost readback timestamp")
	}
	d, err = svc.SyncScaledownWindow(ctx, actor, a1.ID)
	check(d, domain.ScaledownSynced, 20, err)
	others()

	// Simulate a deployment that can be safely retried after its failed prior attempt.
	d.LifecycleState = domain.ComputeStateFailed
	if _, err = st.UpdateComputeDeployment(ctx, actor, "fixture", d); err != nil {
		t.Fatal(err)
	}
	_, d, err = svc.Deploy(ctx, actor, a1.ID, "redeploy-fixture")
	check(d, domain.ScaledownSynced, 20, err)
	others()

	next, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		PreviousDeploymentID: a1.ID, Slug: "upgrade", AppName: "nsa-upgrade", ArtifactID: highspeed.ID,
		ConnectionID: a1.ConnectionID, Driver: a1.Driver,
	})
	if err != nil {
		t.Fatal(err)
	}
	targets[next.ID] = targets[a1.ID]
	_, d, err = svc.Deploy(ctx, actor, next.ID, "upgrade-fixture")
	check(d, domain.ScaledownSynced, 20, err)
	d, err = svc.UpdateScaledownWindow(ctx, actor, next.ID, nil)
	check(d, domain.ScaledownSynced, 90, err)
	if d.ScaledownWindowOverride != nil {
		t.Fatal("restore retained override")
	}
	others()
	value = 3601
	if _, err := svc.UpdateScaledownWindow(ctx, actor, a1.ID, &value); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatal("invalid window accepted")
	}
}

type modeWindow struct {
	windows map[string]int
	id      string
}

func (m *modeWindow) UnmarshalJSON(raw []byte) error {
	var seconds int
	if err := json.Unmarshal(raw, &seconds); err != nil {
		return err
	}
	m.windows[m.id] = seconds
	return nil
}
