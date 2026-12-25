package compute

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func findPythonForTest(t *testing.T) string {
	t.Helper()
	for _, cand := range []string{"python3", "python"} {
		if p, err := exec.LookPath(cand); err == nil {
			// Verify it actually runs (Windows Store stub exits non-zero on --version).
			if out, runErr := exec.Command(p, "--version").CombinedOutput(); runErr == nil && strings.Contains(strings.ToLower(string(out)), "python 3") {
				return p
			}
		}
	}
	t.Skip("python 3 interpreter not available in PATH")
	return ""
}

func repoRunnerPath(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "scripts", "compute", "relaymux-modal-runner.py"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("runner script missing at %s: %v", p, err)
	}
	return p
}

func TestModalRunnerProxyFailClosedZeroDirectConnectAndAllowlist(t *testing.T) {
	py := findPythonForTest(t)
	runner := repoRunnerPath(t)

	// Local TCP canary server representing a remote endpoint: MUST receive 0 connections on bad/missing proxy.
	canaryLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = canaryLn.Close() }()
	var canaryHits atomic.Int32
	go func() {
		for {
			conn, aErr := canaryLn.Accept()
			if aErr != nil {
				return
			}
			canaryHits.Add(1)
			_ = conn.Close()
		}
	}()
	canaryHost, canaryPortStr, _ := net.SplitHostPort(canaryLn.Addr().String())
	canaryPort := 0
	for _, ch := range canaryPortStr {
		canaryPort = canaryPort*10 + int(ch-'0')
	}

	// Find a guaranteed closed local port to simulate a dead/unreachable proxy.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadProxyAddr := deadLn.Addr().String()
	_ = deadLn.Close()

	runRaw := func(payload map[string]any) (int, runnerResponse) {
		b, _ := json.Marshal(payload)
		cmd := exec.Command(py, runner)
		cmd.Stdin = bytes.NewReader(b)
		out, runErr := cmd.CombinedOutput()
		var resp runnerResponse
		_ = json.Unmarshal(bytes.TrimSpace(out), &resp)
		code := 0
		if runErr != nil {
			code = 1
		}
		return code, resp
	}

	// 1. Missing proxy under proxy_required -> fail closed, 0 canary connections.
	rc, resp := runRaw(map[string]any{
		"action":             "verify_connection",
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "proxy_required",
		"proxy_url":          "",
		"proxy_probe_host":   canaryHost,
		"proxy_probe_port":   canaryPort,
	})
	if rc == 0 || resp.OK {
		t.Fatalf("expected failure for missing proxy under proxy_required, got rc=%d resp=%+v", rc, resp)
	}

	// 2. Disallowed https:// proxy scheme under proxy_required -> fail closed, 0 canary connections.
	rc, resp = runRaw(map[string]any{
		"action":             "verify_connection",
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "proxy_required",
		"proxy_url":          "https://user:pass@" + deadProxyAddr,
		"proxy_probe_host":   canaryHost,
		"proxy_probe_port":   canaryPort,
	})
	if rc == 0 || resp.OK || strings.Contains(resp.Error, "pass") {
		t.Fatalf("expected scrubbed failure for https proxy, got rc=%d resp=%+v", rc, resp)
	}

	// 3. Unreachable dead proxy under proxy_required -> fail closed, 0 canary connections.
	rc, resp = runRaw(map[string]any{
		"action":             "verify_connection",
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "proxy_required",
		"proxy_url":          "socks5h://u:supersecretpw@" + deadProxyAddr,
		"proxy_probe_host":   canaryHost,
		"proxy_probe_port":   canaryPort,
	})
	if rc == 0 || resp.OK || strings.Contains(resp.Error, "supersecretpw") {
		t.Fatalf("expected scrubbed failure for unreachable proxy, got rc=%d resp=%+v", rc, resp)
	}

	// Assert ZERO direct connections ever touched the canary target!
	if canaryHits.Load() != 0 {
		t.Fatalf("FAIL-CLOSED VIOLATION: canary target received %d direct connections", canaryHits.Load())
	}

	// 4. A locale-specific parent process must not corrupt UTF-8 requests or errors.
	t.Setenv("PYTHONIOENCODING", "gbk")
	rc, resp = runRaw(map[string]any{"action": "校验✓"})
	if rc == 0 || resp.OK || !strings.Contains(resp.Error, "校验✓") {
		t.Fatalf("expected UTF-8 allowlist error, got rc=%d resp=%+v", rc, resp)
	}

	// Command allowlist rejects arbitrary/unknown actions and shell injection in app_name.
	for _, badAction := range []string{"exec", "shell", "eval", "run_python", ""} {
		rc, resp = runRaw(map[string]any{
			"action":             badAction,
			"modal_token_id":     "ak-test-12345678",
			"modal_token_secret": "as-secret-12345678",
		})
		if rc == 0 || resp.OK || !strings.Contains(strings.ToLower(resp.Error), "allowlist") {
			t.Fatalf("expected allowlist rejection for action %q, got rc=%d resp=%+v", badAction, rc, resp)
		}
	}
	rc, resp = runRaw(map[string]any{
		"action":             "stop",
		"app_name":           "evil;rm -rf /",
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "direct",
		"modal_bin":          py, // any existing file passes binary check before app_name validation
	})
	if rc == 0 || resp.OK || !strings.Contains(resp.Error, "invalid modal app_name") {
		t.Fatalf("expected shell-injection app_name rejection, got rc=%d resp=%+v", rc, resp)
	}

	// 5. Artifact SHA-256 tamper & path traversal rejected.
	tmpDir := t.TempDir()
	artFile := filepath.Join(tmpDir, "worker.py")
	if err := os.WriteFile(artFile, []byte("print('trusted')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, resp = runRaw(map[string]any{
		"action":             "deploy",
		"app_name":           "rm-valid-app",
		"artifact_source":    []byte("print(1)"),
		"artifact_file":      "worker.py",
		"expected_sha256":    strings.Repeat("0", 64),
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "direct",
		"modal_bin":          py,
	})
	if rc == 0 || resp.OK || !strings.Contains(resp.Error, "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch rejection, got rc=%d resp=%+v", rc, resp)
	}
	rc, resp = runRaw(map[string]any{
		"action":             "deploy",
		"app_name":           "rm-valid-app",
		"artifact_source":    []byte("print(1)"),
		"artifact_file":      "../escape.py",
		"expected_sha256":    strings.Repeat("a", 64),
		"modal_token_id":     "ak-test-12345678",
		"modal_token_secret": "as-secret-12345678",
		"egress_mode":        "direct",
		"modal_bin":          py,
	})
	if rc == 0 || resp.OK || !strings.Contains(resp.Error, "outside trusted artifact_dir") {
		t.Fatalf("expected path traversal rejection, got rc=%d resp=%+v", rc, resp)
	}
}

func TestModalDriverMockCLIRoundTripAndSecretScrub(t *testing.T) {
	// The CLI emits Unicode even when the runner inherits a legacy pipe encoding.
	t.Setenv("PYTHONIOENCODING", "gbk")
	py := findPythonForTest(t)
	runner := repoRunnerPath(t)
	tmpDir := t.TempDir()

	// Create a cross-platform mock modal CLI executable (Python script invoked via wrapper).
	mockPy := filepath.Join(tmpDir, "mock_modal.py")
	mockCode := `import json, os, sys
args = sys.argv[1:]
if args == ["token", "info"]:
    print("Workspace: sandbox (ta-fixture)")
elif args[:3] == ["app", "list", "--json"]:
    print(json.dumps([
        {"description": "rm-ace-demo", "app_id": "ap-12345", "state": "deployed"},
        {"Description": "rm-transitional", "App ID": "ap-stopping", "State": "stopping", "Tasks": "1", "Created at": "2026-01-01"},
        {"Description": "rm-transitional", "App ID": "ap-older-prewarm", "State": "stopped", "Tasks": "0", "Created at": "2025-12-31"},
        {"Description": "rm-stopped", "App ID": "ap-deployment", "State": "stopped", "Tasks": "0", "Created at": "2026-01-02"},
        {"Description": "rm-stopped", "App ID": "ap-prewarm", "State": "stopped", "Tasks": "0", "Created at": "2026-01-01"},
        {"description": "rm-still-live", "app_id": "ap-draining", "state": "stopped", "tasks": "1", "created_at": "2026-01-01"},
    ]))
elif args[:3] == ["volume", "list", "--json"]:
    print(json.dumps([{"Name":"verified-volume"}]))
elif args[:3] == ["secret", "list", "--json"]:
    print(json.dumps([{"Name":"pull-private"},{"Name":"other-secret-do-not-log"}]))
elif args[:3] == ["workspace", "proxy-tokens", "create"]:
    if "rm-no-auth-edge" in args:
        sys.exit(1)
    print(json.dumps({"Modal-Key": "wk-mockkey123456", "Modal-Secret": "ws-mocksecret789012"}))
elif args[:3] == ["workspace", "proxy-tokens", "allow"]:
    sys.exit(0)
elif args[:2] == ["secret", "create"]:
    assert not any(arg.startswith("HF_TOKEN=") for arg in args)
    assert "RELAYMUX_APP_NAME=" + os.environ["RELAYMUX_APP_NAME"] in args
    assert "RELAYMUX_AUTH_SECRET_NAME=" + os.environ["RELAYMUX_AUTH_SECRET_NAME"] in args
    if "--from-dotenv" in args:
        with open(args[args.index("--from-dotenv") + 1]) as ref:
            assert ref.read().strip() == "HF_TOKEN=${RELAYMUX_JOB_HF_TOKEN}"
        assert os.environ["RELAYMUX_JOB_HF_TOKEN"] == "hf_mock_test_value"
    print("created secret with token " + os.environ.get("MODAL_TOKEN_SECRET", ""))
elif args[:1] == ["run"]:
    assert args[1].endswith("::download_weights")
elif args[:1] == ["deploy"]:
    if os.environ["RELAYMUX_APP_NAME"] == "rm-no-url":
        sys.exit(0)
    assert os.environ["RELAYMUX_PROXY_AUTH"] == "true"
    if args[1].endswith("relaymux_asgi.py"):
        import base64
        assert "@sha256:" in os.environ["RM_IMAGE"]
        assert os.environ["RM_PULL_SECRET"] == "pull-private"
        import ast
        with open(args[1], "rb") as script:
            module = ast.parse(script.read())
        names = [n.name for n in module.body if isinstance(n, ast.FunctionDef)]
        assert names.count("activate_runtime") == 1 and names.count("modal_volume_root") == 1
        assert os.environ["RM_VOLUME"] == "verified-volume"
        assert os.environ["RM_ARCHIVE"] == "d" * 64
        assert json.loads(base64.b64decode(os.environ["RM_PLAN"]))["engine"] == "comfyui"
    if args[1].endswith("minimax_h3.py"):
        tier = os.environ["RELAYMUX_H3_TIER"]
        assert os.environ["RELAYMUX_GPU"] == "RTX-PRO-6000"
        assert os.environ["RELAYMUX_SCALEDOWN_WINDOW"] == {"pro":"120","highspeed":"90","lite":"60"}[tier]
    with open(args[1], "rb") as source:
        compile(source.read(), args[1], "exec")
    print("Deployment preview: https://org--rm-ace-demo-preview.modal.run")
    print("✓ Created web function web_app => https://org--rm-ace-demo-web-app.modal.run")
elif args[:2] == ["app", "stop"]:
    print("Stopped app at https://org--rm-ace-demo-web-app.modal.run")
else:
    sys.stderr.write("unexpected args: " + str(args))
    sys.exit(2)
`
	if err := os.WriteFile(mockPy, []byte(mockCode), 0o600); err != nil {
		t.Fatal(err)
	}
	var mockBin string
	if runtime.GOOS == "windows" {
		mockBin = filepath.Join(tmpDir, "modal.cmd")
		bat := "@echo off\r\n\"" + py + "\" \"" + mockPy + "\" %*\r\n"
		if err := os.WriteFile(mockBin, []byte(bat), 0o700); err != nil {
			t.Fatal(err)
		}
	} else {
		mockBin = filepath.Join(tmpDir, "modal")
		sh := "#!/bin/sh\nexec \"" + py + "\" \"" + mockPy + "\" \"$@\"\n"
		if err := os.WriteFile(mockBin, []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	drv := newFixtureModalDriver(t, modalFixtureConfig{
		PythonBin:      py,
		RunnerPath:     runner,
		ModalBin:       mockBin,
		CommandTimeout: 30 * time.Second,
	})
	dctx := DriverContext{
		Connection: domain.ComputeConnection{
			ID:              "ccn_1",
			Name:            "modal-mock",
			Driver:          domain.ComputeDriverModal,
			WorkspaceID:     "ta-fixture",
			EnvironmentName: "staging",
			CredentialJSON:  `{"token_id":"ak-mock-id-9999","token_secret":"as-mock-secret-8888","hf_token":"hf_mock_test_value"}`,
			EgressMode:      domain.EgressDirect,
			Enabled:         true,
		},
		Secrets: []string{"ak-mock-id-9999", "as-mock-secret-8888", "hf_mock_test_value"},
	}

	ctx := context.Background()
	vRes, err := drv.VerifyConnection(ctx, dctx)
	if err != nil || !strings.Contains(vRes.Summary, "6 apps") {
		t.Fatalf("VerifyConnection failed: res=%+v err=%v", vRes, err)
	}

	dep := domain.ComputeDeployment{ID: "cdp_1", Slug: "ace", AppName: "rm-ace-demo", Revision: 1}
	art := BuiltinArtifacts()[0]
	dRes, err := drv.Deploy(ctx, dctx, DeploySpec{JobID: "cjb_1", Deployment: dep, Artifact: art})
	if err != nil {
		t.Fatalf("Deploy failed: %v", err)
	}
	if dRes.BaseURL != "https://org--rm-ace-demo-web-app.modal.run" || dRes.InferenceSecret != "wk-mockkey123456.ws-mocksecret789012" {
		t.Fatalf("unexpected deploy result: %+v", dRes)
	}
	if !strings.Contains(dRes.Logs, "✓ Created web function") {
		t.Fatal("missing UTF-8 deployment log")
	}
	if strings.Contains(dRes.Logs, "as-mock-secret-8888") || strings.Contains(dRes.Logs, "ws-mocksecret789012") {
		t.Fatalf("modal deploy logs leaked secret: %s", dRes.Logs)
	}
	if strings.Contains(dRes.Logs, "modal.run") {
		t.Fatal("deployment endpoint leaked in the job log")
	}

	for _, other := range BuiltinArtifacts()[1:] {
		if _, err := drv.Deploy(ctx, dctx, DeploySpec{Deployment: dep, Artifact: other}); err != nil {
			t.Fatalf("mock CLI %s: %v", other.ID, err)
		}
	}
	target, _ := drv.Target(domain.Serverless, "auto")
	target.DeliveryRoot = strings.Repeat("a", 64)
	target.Driver, target.Image, target.ConnectionID = drv.Type(), "ghcr.io/example/worker@sha256:"+strings.Repeat("a", 64), dctx.Connection.ID
	flow := starter()
	build, err := makeBuild(PlanRequest{Engine: "comfyui", Name: "lake", Version: "1", Workflow: &flow}, target)
	if err != nil {
		t.Fatal(err)
	}
	dctx.Connection.CredentialJSON = strings.Replace(dctx.Connection.CredentialJSON, "{", `{"registry_secret":"pull-missing",`, 1)
	if err = drv.Preflight(ctx, dctx, build); err == nil {
		t.Fatal("missing private registry secret was accepted")
	}
	dctx.Connection.CredentialJSON = strings.Replace(dctx.Connection.CredentialJSON, "pull-missing", "pull-private", 1)
	if res, e := drv.VerifyConnection(ctx, dctx); e != nil || strings.Contains(res.Logs, "other-secret-do-not-log") {
		t.Fatal("unexpected registry response", e)
	}
	manifest, _, _ := recipe("comfyui")
	build.Target.Prepared = &domain.PreparedAssets{Account: accountDigest(dctx.Connection.ID, "ak-mock-id-9999"), Version: 2, Manifest: manifest, Engine: "comfyui", Volume: "missing-volume", Archive: strings.Repeat("d", 64), WeightBytes: 6938081905}
	if err = drv.Preflight(ctx, dctx, build); err == nil {
		t.Fatal("missing volume accepted")
	}
	build.Target.Prepared.Volume = "verified-volume"
	if err = drv.Preflight(ctx, dctx, build); err != nil {
		t.Fatal(err)
	}
	if _, err = drv.Deploy(ctx, dctx, DeploySpec{Deployment: dep, Artifact: build.Artifact, Build: &build}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("remote name collision", err)
	}
	fresh := dep
	fresh.AppName = "rm-unique-worker"
	if _, err = drv.Deploy(ctx, dctx, DeploySpec{Deployment: fresh, Artifact: build.Artifact, Build: &build}); err != nil {
		t.Fatal(err)
	}
	missing := dep
	missing.AppName = "rm-no-url"
	if _, err := drv.Deploy(ctx, dctx, DeploySpec{Deployment: missing, Artifact: art}); !errors.Is(err, ErrUncertainOutcome) {
		t.Errorf("successful deploy without endpoint must require reconciliation, got %v", err)
	}
	unauth := dep
	unauth.AppName = "rm-no-auth"
	if _, err := drv.Deploy(ctx, dctx, DeploySpec{Deployment: unauth, Artifact: art}); err == nil || !strings.Contains(err.Error(), "proxy token") {
		t.Errorf("deployment must fail when proxy token creation fails, got %v", err)
	}

	oRes, err := drv.Observe(ctx, dctx, dep)
	if err != nil || oRes.State != RemoteStateRunning || oRes.RemoteAppID != "ap-12345" {
		t.Fatalf("Observe failed: res=%+v err=%v", oRes, err)
	}

	for _, tc := range []struct {
		app, remote string
		state       RemoteState
	}{
		{"rm-transitional", "ap-stopping", RemoteStateUnknown},
		{"rm-stopped", "ap-deployment", RemoteStateStopped},
		{"rm-still-live", "ap-draining", RemoteStateUnknown},
	} {
		target := dep
		target.AppName = tc.app
		res, err := drv.Observe(ctx, dctx, target)
		if err != nil || res.State != tc.state || res.RemoteAppID != tc.remote {
			t.Fatalf("Observe(%s): state=%s app=%s err=%v", tc.app, res.State, res.RemoteAppID, err)
		}
	}

	sRes, err := drv.Stop(ctx, dctx, dep)
	if err != nil || !sRes.Stopped || strings.Contains(sRes.Logs, "modal.run") {
		t.Fatalf("Stop failed: res=%+v err=%v", sRes, err)
	}
}

func TestEmbeddedModalRunnerMatchesRepoScript(t *testing.T) {
	script := repoRunnerPath(t)
	for path, embedded := range map[string][]byte{
		script: embeddedModalRunner,
		filepath.Join(filepath.Dir(script), "modal_control_ops.py"): embeddedModalControl,
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(normalizeRunnerSource(raw), embedded) {
			t.Fatalf("embedded source drifted from %s", path)
		}
	}
}

func TestModalDriverChecksExpectedWorkspace(t *testing.T) {
	py := findPythonForTest(t)
	tmpDir := t.TempDir()
	mockPy := filepath.Join(tmpDir, "mock_modal.py")
	if err := os.WriteFile(mockPy, []byte("import json, sys\nif sys.argv[1:] == [\x27token\x27,\x27info\x27]: print(\x27Workspace: sandbox (ta-fixture)\x27); sys.exit()\nprint(json.dumps([{\"description\":\"rm-embed\",\"app_id\":\"ap-embed\",\"state\":\"deployed\"}]))\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mockBin string
	if runtime.GOOS == "windows" {
		mockBin = filepath.Join(tmpDir, "modal.cmd")
		if err := os.WriteFile(mockBin, []byte("@echo off\r\n\""+py+"\" \""+mockPy+"\" %*\r\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	} else {
		mockBin = filepath.Join(tmpDir, "modal")
		if err := os.WriteFile(mockBin, []byte("#!/bin/sh\nexec \""+py+"\" \""+mockPy+"\" \"$@\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	drv := newFixtureModalDriver(t, modalFixtureConfig{PythonBin: py, ModalBin: mockBin, CommandTimeout: 15 * time.Second})
	if !drv.Capabilities().RunnerAvailable {
		t.Fatal("expected embedded modal runner to be available when python exists")
	}
	dctx := DriverContext{
		Connection: domain.ComputeConnection{
			ID:              "ccn_embed",
			Driver:          domain.ComputeDriverModal,
			WorkspaceID:     "ta-fixture",
			EnvironmentName: "staging",
			CredentialJSON:  `{"token_id":"ak-embed","token_secret":"as-embed"}`,
			EgressMode:      domain.EgressDirect,
			Enabled:         true,
		},
	}
	res, err := drv.VerifyConnection(context.Background(), dctx)
	if err != nil || !strings.Contains(res.Summary, "1 apps") {
		t.Fatalf("embedded runner VerifyConnection failed: res=%+v err=%v", res, err)
	}

	dctx.Connection.WorkspaceID = "ta-other"
	if _, err := drv.VerifyConnection(context.Background(), dctx); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatched workspace: %v", err)
	}
}

func TestModalLauncherRejectsIncompleteReadiness(t *testing.T) {
	dir, err := os.MkdirTemp("", "rmhs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "ready.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		var length uint32
		if err := binary.Read(conn, binary.BigEndian, &length); err != nil {
			done <- err
			return
		}
		if _, err := io.CopyN(io.Discard, conn, int64(length)); err != nil {
			done <- err
			return
		}
		body, err := json.Marshal(map[string]any{"ok": true, "runner_sha256": EmbeddedModalRunnerSHA256()})
		if err == nil {
			err = binary.Write(conn, binary.BigEndian, uint32(len(body)))
		}
		if err == nil {
			_, err = conn.Write(body)
		}
		done <- err
	}()
	available := NewModalDriver(ModalDriverConfig{SocketPath: socket}).runnerAvailable()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if available {
		t.Fatal("launcher without a release version, protocol version and readiness was accepted")
	}
}
