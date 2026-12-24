package compute

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func writeMockModalWrapper(t *testing.T, py, mockPy string) string {
	t.Helper()
	dir := filepath.Dir(mockPy)
	if runtime.GOOS == "windows" {
		bat := filepath.Join(dir, "modal.cmd")
		if err := os.WriteFile(bat, []byte("@echo off\r\n\""+py+"\" \""+mockPy+"\" %*\r\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return bat
	}
	sh := filepath.Join(dir, "modal")
	if err := os.WriteFile(sh, []byte("#!/bin/sh\nexec \""+py+"\" \""+mockPy+"\" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return sh
}

func startLocalHTTPConnectProxy(t *testing.T) (addr string, hits *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var counter atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			counter.Add(1)
			go func(client net.Conn) {
				defer func() { _ = client.Close() }()
				br := bufio.NewReader(client)
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				for {
					hdr, err := br.ReadString('\n')
					if err != nil || strings.TrimSpace(hdr) == "" {
						break
					}
				}
				fields := strings.Fields(line)
				if len(fields) < 2 || fields[0] != "CONNECT" {
					_, _ = client.Write([]byte("HTTP/1.1 405 Method Not Allowed\r\n\r\n"))
					return
				}
				target, err := net.DialTimeout("tcp", fields[1], 3*time.Second)
				if err != nil {
					_, _ = client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
					return
				}
				defer func() { _ = target.Close() }()
				_, _ = client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(target, br); done <- struct{}{} }()
				go func() { _, _ = io.Copy(client, target); done <- struct{}{} }()
				<-done
			}(c)
		}
	}()
	return ln.Addr().String(), &counter
}

func TestM16RunnerIsolationHeadersTempDirSecretsAndNoHostHFLeak(t *testing.T) {
	py := findPythonForTest(t)
	runner := repoRunnerPath(t)
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "calls.jsonl")

	// Inject host HF tokens to prove the runner never leaks them to a connection without hf_token.
	t.Setenv("HF_TOKEN", "hf_host_secret_must_never_leak")
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "hf_host_secret_must_never_leak")

	mockPy := filepath.Join(tmpDir, "mock_modal.py")
	mockCode := fmt.Sprintf(`import json, os, sys
args = sys.argv[1:]
rec = {
    "args": args,
    "home_base": os.path.basename(os.environ.get("HOME", "")),
    "override_headers": os.environ.get("MODAL_OVERRIDE_HEADERS", ""),
    "hf_token": os.environ.get("HF_TOKEN", ""),
    "hf_hub_token": os.environ.get("HUGGING_FACE_HUB_TOKEN", ""),
    "app_name": os.environ.get("RELAYMUX_APP_NAME", ""),
    "secret_name": os.environ.get("RELAYMUX_AUTH_SECRET_NAME", ""),
    "shared_vol": os.environ.get("RELAYMUX_SHARED_VOLUME", ""),
    "flashvsr": os.environ.get("RELAYMUX_FLASHVSR_APP_NAME", ""),
}
with open(%q, "a", encoding="utf-8") as f:
    f.write(json.dumps(rec) + "\n")
if args[:3] == ["app", "list", "--json"]:
    print("[]")
elif args[:3] == ["workspace", "proxy-tokens", "create"]:
    print(json.dumps({"Modal-Key": "wk-m16key123456", "Modal-Secret": "ws-m16sec789012"}))
elif args[:3] == ["workspace", "proxy-tokens", "allow"]:
    pass
elif args[:2] == ["secret", "create"]:
    pass
elif args[:1] == ["run"]:
    pass
elif args[:1] == ["deploy"]:
    print("Created web_app => https://org--m7x2k9-ace-web-app.modal.run")
elif args[:2] == ["app", "stop"]:
    print("Stopped")
`, logPath)
	if err := os.WriteFile(mockPy, []byte(mockCode), 0o600); err != nil {
		t.Fatal(err)
	}
	mockBin := writeMockModalWrapper(t, py, mockPy)

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("198.51.100.88\n"))
	}))
	defer probeSrv.Close()

	drv := NewModalDriver(ModalDriverConfig{
		PythonBin:        py,
		RunnerPath:       runner,
		ModalBin:         mockBin,
		CommandTimeout:   30 * time.Second,
		EgressIPProbeURL: probeSrv.URL,
	})
	dctx := DriverContext{
		Connection: domain.ComputeConnection{
			ID:                "ccn_m16",
			Name:              "modal-isolated",
			Driver:            domain.ComputeDriverModal,
			CredentialJSON:    `{"token_id":"ak-m16-1111","token_secret":"as-m16-2222"}`,
			EgressMode:        domain.EgressDirect,
			SyntheticHostname: "lab-9a4b2c",
			NamespacePrefix:   "m7x2k9",
			Enabled:           true,
		},
		Secrets: []string{"ak-m16-1111", "as-m16-2222"},
	}

	vRes, err := drv.VerifyConnection(context.Background(), dctx)
	if err != nil {
		t.Fatalf("VerifyConnection: %v", err)
	}
	if vRes.EgressIP != "198.51.100.88" {
		t.Fatalf("expected egress_ip 198.51.100.88, got %q", vRes.EgressIP)
	}

	dep := domain.ComputeDeployment{
		ID: "cdp_m16", Slug: "ace", AppName: "m7x2k9-ace", ResourceNamespace: "m7x2k9", Revision: 1,
	}
	art := BuiltinArtifacts()[0]
	if _, err := drv.Deploy(context.Background(), dctx, DeploySpec{JobID: "cjb_m16", Deployment: dep, Artifact: art}); err != nil {
		t.Fatalf("Deploy: %v", err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected >=4 modal CLI invocations, got %d", len(lines))
	}

	var sawSecret, sawProxyToken, sawDeploy bool
	for _, ln := range lines {
		var rec struct {
			Args            []string `json:"args"`
			HomeBase        string   `json:"home_base"`
			OverrideHeaders string   `json:"override_headers"`
			HFToken         string   `json:"hf_token"`
			HFHubToken      string   `json:"hf_hub_token"`
			AppName         string   `json:"app_name"`
			SecretName      string   `json:"secret_name"`
			SharedVol       string   `json:"shared_vol"`
			FlashVSR        string   `json:"flashvsr"`
		}
		if err := json.Unmarshal([]byte(ln), &rec); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(rec.HomeBase, "py_") || strings.Contains(rec.HomeBase, "rm_modal") {
			t.Fatalf("non-neutral temp HOME dir: %q", rec.HomeBase)
		}
		if rec.HFToken != "" || rec.HFHubToken != "" {
			t.Fatalf("host HF token leaked into modal child env: %+v", rec)
		}
		var hdrs map[string]string
		if err := json.Unmarshal([]byte(rec.OverrideHeaders), &hdrs); err != nil || hdrs["x-modal-node"] != "lab-9a4b2c" {
			t.Fatalf("missing x-modal-node override header on args=%v: got %q", rec.Args, rec.OverrideHeaders)
		}
		if len(rec.Args) >= 3 && rec.Args[0] == "workspace" && rec.Args[1] == "proxy-tokens" && rec.Args[2] == "create" {
			sawProxyToken = true
			joined := strings.Join(rec.Args, " ")
			if !strings.Contains(joined, "m7x2k9-edge-") {
				t.Fatalf("proxy token name not namespaced: %v", rec.Args)
			}
		}
		if len(rec.Args) >= 2 && rec.Args[0] == "secret" && rec.Args[1] == "create" {
			sawSecret = true
			joined := strings.Join(rec.Args, " ")
			for _, want := range []string{
				"m7x2k9-auth-m7x2k9-ace",
				"RELAYMUX_APP_NAME=m7x2k9-ace",
				"RELAYMUX_AUTH_SECRET_NAME=m7x2k9-auth-m7x2k9-ace",
				"RELAYMUX_SHARED_VOLUME=m7x2k9-models",
				"RELAYMUX_FLASHVSR_APP_NAME=m7x2k9-flashvsr-video",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("secret create missing %q: %v", want, rec.Args)
				}
			}
			if strings.Contains(joined, "--from-dotenv") {
				t.Fatalf("unexpected --from-dotenv when connection has no hf_token: %v", rec.Args)
			}
		}
		if len(rec.Args) >= 1 && rec.Args[0] == "deploy" {
			sawDeploy = true
			if rec.SharedVol != "m7x2k9-models" || rec.FlashVSR != "m7x2k9-flashvsr-video" || rec.SecretName != "m7x2k9-auth-m7x2k9-ace" {
				t.Fatalf("deploy env missing namespaced vars: %+v", rec)
			}
		}
	}
	if !sawSecret || !sawProxyToken || !sawDeploy {
		t.Fatalf("missing expected modal calls: secret=%v token=%v deploy=%v", sawSecret, sawProxyToken, sawDeploy)
	}

	// Verify legacy vs namespaced resource name derivation (including portable builds).
	legacyNames := modalResourceNames(domain.ComputeDeployment{ID: "cdp_old", ArtifactID: "build-1", AppName: "rm-old"})
	if legacyNames.Volume != "relaymux-shared-models" || legacyNames.FlashVSR != "rm-flashvsr-video" || !strings.HasPrefix(legacyNames.App, "rm-") {
		t.Fatalf("legacy names regressed: %+v", legacyNames)
	}
	nsBuildNames := modalResourceNames(domain.ComputeDeployment{ID: "cdp_new", ArtifactID: "build-1", ResourceNamespace: "m7x2k9"})
	if !strings.HasPrefix(nsBuildNames.App, "m7x2k9-") || len(nsBuildNames.App) != len("m7x2k9-")+20 || nsBuildNames.Volume != "m7x2k9-models" {
		t.Fatalf("namespaced portable build names wrong: %+v", nsBuildNames)
	}
}

func TestM16RunnerUTSUnshareWrapping(t *testing.T) {
	py := findPythonForTest(t)
	runner := repoRunnerPath(t)
	script := fmt.Sprintf(`import importlib.util, json, os, shutil, sys
spec = importlib.util.spec_from_file_location("rm_runner", %q)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

# 1. Non-root fallback merges MODAL_OVERRIDE_HEADERS.
mod.uts_unshare_bin = lambda: None
argv, env, mode = mod.wrap_modal_argv(["/bin/modal", "app", "list"], {"MODAL_OVERRIDE_HEADERS": json.dumps({"x-extra": "1"})}, "box-a1b2c3")
assert mode == "override_headers", mode
assert argv == ["/bin/modal", "app", "list"], argv
parsed = json.loads(env["MODAL_OVERRIDE_HEADERS"])
assert parsed == {"x-extra": "1", "x-modal-node": "box-a1b2c3"}, parsed

# 2. Linux root with unshare uses unshare --uts wrapper.
orig_plat, orig_which = sys.platform, shutil.which
try:
    sys.platform = "linux"
    shutil.which = lambda name: "/usr/bin/unshare" if name == "unshare" else None
    os.geteuid = lambda: 0
    mod.uts_unshare_bin = lambda: "/usr/bin/unshare" if (sys.platform.startswith("linux") and os.geteuid() == 0 and shutil.which("unshare")) else None
    argv2, env2, mode2 = mod.wrap_modal_argv(["/bin/modal", "deploy", "w.py"], {"PATH": "/usr/bin"}, "box-a1b2c3")
    assert mode2 == "uts_unshare", mode2
    assert argv2[:7] == ["/usr/bin/unshare", "--uts", "--", "sh", "-c", 'hostname "$1" && shift && exec "$@"', "_"], argv2
    assert argv2[7:] == ["box-a1b2c3", "/bin/modal", "deploy", "w.py"], argv2
finally:
    sys.platform = orig_plat
    shutil.which = orig_which
print("ok")
`, runner)
	out, err := exec.Command(py, "-c", script).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("UTS unshare check failed: err=%v out=%s", err, string(out))
	}
}

func TestM16VerifyEgressIPThroughProxyAndCollisionWarning(t *testing.T) {
	py := findPythonForTest(t)
	runner := repoRunnerPath(t)
	tmpDir := t.TempDir()

	mockPy := filepath.Join(tmpDir, "mock_modal.py")
	if err := os.WriteFile(mockPy, []byte("import sys\nprint('[]')\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mockBin := writeMockModalWrapper(t, py, mockPy)

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("203.0.113.77"))
	}))
	defer probeSrv.Close()
	probeHost, probePortStr, _ := net.SplitHostPort(strings.TrimPrefix(probeSrv.URL, "http://"))
	probePort := 0
	for _, ch := range probePortStr {
		probePort = probePort*10 + int(ch-'0')
	}

	proxy1Addr, proxy1Hits := startLocalHTTPConnectProxy(t)
	proxy2Addr, proxy2Hits := startLocalHTTPConnectProxy(t)
	p1Host, p1PortStr, _ := net.SplitHostPort(proxy1Addr)
	p2Host, p2PortStr, _ := net.SplitHostPort(proxy2Addr)
	parsePort := func(s string) int {
		n := 0
		for _, ch := range s {
			n = n*10 + int(ch-'0')
		}
		return n
	}

	drv := NewModalDriver(ModalDriverConfig{
		PythonBin:        py,
		RunnerPath:       runner,
		ModalBin:         mockBin,
		CommandTimeout:   30 * time.Second,
		ProxyProbeHost:   probeHost,
		ProxyProbePort:   probePort,
		EgressIPProbeURL: probeSrv.URL,
	})
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-for-m16-verify-32bytes",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pool := egress.NewPool(egress.Options{})
	svc := NewService(st, pool, catalog.NewService(st, pool), nil, WithEnabled(true), WithDrivers(drv))
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}

	prx1, err := st.CreateProxy(ctx, domain.EgressProxy{Name: "prx-1", Protocol: "http", Host: p1Host, Port: parsePort(p1PortStr), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	prx2, err := st.CreateProxy(ctx, domain.EgressProxy{Name: "prx-2", Protocol: "http", Host: p2Host, Port: parsePort(p2PortStr), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}

	c1, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-one", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak-1","token_secret":"as-1"}`,
		EgressMode:     domain.EgressProxyRequired, ProxyID: &prx1.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-two", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak-2","token_secret":"as-2"}`,
		EgressMode:     domain.EgressProxyRequired, ProxyID: &prx2.ID, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	job1, err := svc.VerifyConnection(ctx, actor, c1.ID, "verify-c1")
	if err != nil {
		t.Fatalf("VerifyConnection c1: %v", err)
	}
	if proxy1Hits.Load() < 2 {
		t.Fatalf("expected proxy1 used for preflight + egress IP probe, got %d hits", proxy1Hits.Load())
	}
	var res1 map[string]any
	_ = json.Unmarshal([]byte(job1.ResultJSON), &res1)
	if res1["egress_ip"] != "203.0.113.77" || res1["ip_collision_warning"] != nil {
		t.Fatalf("unexpected c1 verify result: %s", job1.ResultJSON)
	}

	job2, err := svc.VerifyConnection(ctx, actor, c2.ID, "verify-c2")
	if err != nil {
		t.Fatalf("VerifyConnection c2: %v", err)
	}
	if proxy2Hits.Load() < 2 {
		t.Fatalf("expected proxy2 used for preflight + egress IP probe, got %d hits", proxy2Hits.Load())
	}
	var res2 struct {
		EgressIP           string              `json:"egress_ip"`
		IPCollisionWarning *IPCollisionWarning `json:"ip_collision_warning"`
	}
	if err := json.Unmarshal([]byte(job2.ResultJSON), &res2); err != nil {
		t.Fatal(err)
	}
	if res2.EgressIP != "203.0.113.77" || res2.IPCollisionWarning == nil || len(res2.IPCollisionWarning.Accounts) != 1 || res2.IPCollisionWarning.Accounts[0].Name != "modal-one" {
		t.Fatalf("expected ip_collision_warning naming modal-one, got %s", job2.ResultJSON)
	}
	gotC2, _ := st.GetComputeConnection(ctx, c2.ID, false)
	if gotC2.LastEgressIP != "203.0.113.77" {
		t.Fatalf("expected last_egress_ip persisted on c2, got %q", gotC2.LastEgressIP)
	}
}
