package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	fixtureVersion = "2.19.0"
	fixtureState   = "/state"
)

// Only the fixture binary resolves release tags to locally built images.
// Container creation, execs, named volumes, handoff and rollback use Docker.
type localReleaseTransport struct {
	base            http.RoundTripper
	prefix, variant string
}

func (tr localReleaseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if ref := r.URL.Query().Get("fromImage"); r.URL.Path == "/v1.44/images/create" && strings.HasPrefix(ref, releasePrefix) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{\"status\":\"local fixture\"}\n"))}, nil
	}
	path := "/v1.44/images/" + releasePrefix + fixtureVersion
	if strings.HasPrefix(r.URL.Path, path) {
		suffix := strings.TrimPrefix(r.URL.Path, path)
		var tag string
		switch suffix {
		case "-updater/json":
			tag = "worker"
		case "-compute/json":
			tag = tr.variant
			if tag == "disabled" {
				tag = "compute"
			}
		case "/json":
			tag = "base"
		default:
			return nil, fmt.Errorf("unexpected release fixture")
		}
		r = r.Clone(r.Context())
		r.URL.Path = "/v1.44/images/" + tr.prefix + ":" + tag + "/json"
	}
	return tr.base.RoundTrip(r)
}

func fixtureUpdater(project, secret string) *updater {
	prefix, _, _ := strings.Cut(project, "-")
	variant, _ := os.ReadFile(filepath.Join(fixtureState, "fixture-variant"))
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", dockerSocket)
	}}
	return &updater{project: project, name: project + "-relaymux-1", pinDir: fixtureState, secret: []byte(secret),
		probeTimeout: 8 * time.Second, seen: make(map[[32]byte]time.Time),
		docker: &http.Client{Transport: localReleaseTransport{transport, prefix, strings.TrimSpace(string(variant))}}}
}

func TestMain(m *testing.M) {
	if os.Getenv("RELAYMUX_T2_FIXTURE") == "1" {
		switch {
		case len(os.Args) == 3 && os.Args[1] == "handoff":
			u := fixtureUpdater(os.Getenv("RELAYMUX_UPDATER_PROJECT"), os.Getenv("RELAYMUX_UPDATER_SECRET"))
			if err := u.runHandoff(os.Args[2]); err != nil {
				fmt.Fprintln(os.Stderr, "fixture worker failed to persist or recover its state")
				os.Exit(1)
			}
			return
		case len(os.Args) == 1 || os.Args[1] == "probe":
			if err := syscall.Exec("/release-updater", os.Args, os.Environ()); err != nil {
				os.Exit(1)
			}
		}
	}
	os.Exit(m.Run())
}

func TestDockerUpgradeIntegration(t *testing.T) {
	prefix := os.Getenv("RELAYMUX_T2_PREFIX")
	if prefix == "" {
		t.Skip("run scripts/compute/check-upgrade.py for the isolated Docker fixture")
	}
	if !regexp.MustCompile("^rmt2[0-9a-f]{12}$").MatchString(prefix) {
		t.Fatal("invalid test resource prefix")
	}
	for _, tt := range []struct {
		variant, failedStage string
		enabled, repeat      bool
	}{
		{variant: "compute", enabled: true, repeat: true},
		{variant: "startfail", failedStage: "starting_launcher", enabled: true},
		{variant: "wrongversion", failedStage: "checking_launcher", enabled: true},
		{variant: "disabled", enabled: false},
	} {
		t.Run(tt.variant, func(t *testing.T) {
			for _, filename := range []string{stateFile, transactionFile, "gateway-image.yml"} {
				if err := os.Remove(filepath.Join(fixtureState, filename)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(fixtureState, "fixture-variant"), []byte(tt.variant), 0600); err != nil {
				t.Fatal(err)
			}
			var key [32]byte
			_, _ = rand.Read(key[:])
			secret := hex.EncodeToString(key[:])
			u := fixtureUpdater(prefix+"-"+tt.variant, secret)
			gateway, helper := startFixtureServices(t, u, prefix, secret, tt.enabled, tt.failedStage != "")
			var prior []accountBinding
			if tt.failedStage != "" {
				prior = fixtureBindings(t, u, gateway, true)
			}
			receipt := dispatchFixtureUpgrade(t, u)
			assertFixtureResult(t, u, receipt, gateway, helper, tt.enabled, tt.failedStage)
			if tt.repeat {
				current, err := u.service(t.Context(), gatewayRole)
				if err != nil {
					t.Fatal(err)
				}
				prior = fixtureBindings(t, u, current.ID, true)
				control, jobs := fixtureVolumes(t, u)
				receipt = dispatchFixtureUpgrade(t, u)
				assertFixtureResult(t, u, receipt, gateway, helper, true, "")
				nextControl, nextJobs := fixtureVolumes(t, u)
				if control.Labels[upgradeLabel] != nextControl.Labels[upgradeLabel] ||
					jobs.Labels[upgradeLabel] != nextJobs.Labels[upgradeLabel] {
					t.Fatal("retry replaced the existing launcher volumes")
				}
				pin, err := os.ReadFile(filepath.Join(fixtureState, "gateway-image.yml"))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(fixtureState, "fixture-compute-pin.yml"), pin, 0644); err != nil {
					t.Fatal(err)
				}
				rollbackExistingGroup(t, u, secret)
			}
			if tt.failedStage != "" {
				assertFixtureBindings(t, u, prior)
				// Retry the failed release from the same restored deployment.
				if err := os.WriteFile(filepath.Join(fixtureState, "fixture-variant"), []byte("compute"), 0600); err != nil {
					t.Fatal(err)
				}
				u = fixtureUpdater(u.project, secret)
				receipt = dispatchFixtureUpgrade(t, u)
				assertFixtureResult(t, u, receipt, gateway, helper, true, "")
			}
			if len(prior) > 0 {
				assertFixtureBindings(t, u, prior)
			}
		})
	}
}

func startFixtureServices(t *testing.T, u *updater, prefix, secret string, enabled, withTargets bool) (string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	serviceHost := map[string]any{"ReadonlyRootfs": true, "SecurityOpt": []string{"no-new-privileges"},
		"NetworkMode": "none", "CapDrop": []string{"ALL"}}
	serviceHost["Mounts"] = []map[string]any{volumeMount(u.project+"_data", "/data", false)}
	serviceHost["Tmpfs"] = map[string]string{"/tmp": "rw,noexec,nosuid,nodev"}
	flag := "false"
	if enabled {
		flag = "true"
	}
	legacyImage := "ghcr.io/relaymux/relaymux:0.2.0-compute"
	if withTargets {
		// Use the old layout with a schema that can already store workspace
		// and environment bindings for the rollback data preservation cases.
		legacyImage = prefix + ":compute"
	}
	gateway, err := u.activate(ctx, gatewayRole, map[string]any{
		"Image": legacyImage, "User": "65532:65532", "Labels": u.labels(gatewayRole),
		"Env": []string{"RELAYMUX_ADDR=:8080", "RELAYMUX_COMPUTE_ENABLED=" + flag, "RELAYMUX_SECRET_KEY=" + secret,
			"RELAYMUX_ADMIN_EMAIL=fixture@relaymux.test", "RELAYMUX_ADMIN_PASSWORD=Fixture-" + secret},
		"HostConfig": serviceHost,
	})
	if err != nil || u.gatewayProbe(ctx, gateway, "") != nil {
		t.Fatalf("legacy gateway could not start: %v", err)
	}
	serviceHost["Mounts"] = []map[string]any{
		{"Type": "bind", "Source": dockerSocket, "Target": dockerSocket, "ReadOnly": true},
		volumeMount(prefix+"_state", fixtureState, false),
	}
	helper, err := u.activate(ctx, updaterRole, map[string]any{
		"Image": prefix + ":updater", "User": "0:0", "Labels": u.labels(updaterRole),
		"Env":        []string{"RELAYMUX_UPDATER_PROJECT=" + u.project, "RELAYMUX_UPDATER_SECRET=" + secret, "RELAYMUX_UPDATER_PIN_DIR=" + fixtureState},
		"HostConfig": serviceHost,
	})
	if err != nil {
		t.Fatal(err)
	}
	return gateway, helper
}

func dispatchFixtureUpgrade(t *testing.T, u *updater) job {
	t.Helper()
	var rawID [12]byte
	_, _ = rand.Read(rawID[:])
	id := hex.EncodeToString(rawID[:])
	body := fmt.Sprintf(`{"id":"%s","image":"%s%s"}`, id, releasePrefix, fixtureVersion)
	rec := signedUpdate(t, u, "POST", "/update", body, time.Now(), true)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("signed update returned %d", rec.Code)
	}
	until := time.Now().Add(70 * time.Second)
	for time.Now().Before(until) {
		j, err := u.readJob()
		if err == nil && j.ID == id && !j.active() {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			_, workerErr := u.worker(ctx, j.ID)
			cancel()
			if missing(workerErr) {
				return j
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	j, _ := u.readJob()
	t.Fatalf("signed update did not settle: %s %s %s", j.Stage, j.FailedStage, j.Rollback)
	return job{}
}

func fixtureVolumes(t *testing.T, u *updater) (dockerVolume, dockerVolume) {
	t.Helper()
	var control, jobs dockerVolume
	for key, vol := range map[string]*dockerVolume{"relaymux_control": &control, "relaymux_jobs": &jobs} {
		if err := u.call(t.Context(), "GET", "/volumes/"+u.project+"_"+key, nil, vol); err != nil {
			t.Fatal(err)
		}
	}
	return control, jobs
}

func assertFixtureResult(t *testing.T, u *updater, receipt job, oldGateway, oldHelper string, enabled bool, failedStage string) {
	t.Helper()
	ctx := t.Context()
	gateway, err := u.service(ctx, gatewayRole)
	if err != nil {
		t.Fatal(err)
	}
	helper, err := u.service(ctx, updaterRole)
	if err != nil {
		t.Fatal(err)
	}
	launcher, launcherErr := u.service(ctx, launcherRole)
	switch {
	case failedStage != "":
		if receipt.Stage != "failed" || receipt.FailedStage != failedStage || receipt.Rollback != "succeeded" ||
			gateway.ID != oldGateway || helper.ID != oldHelper || !missing(launcherErr) || u.pinCommitted(receipt.ID) {
			t.Fatalf("upgrade did not restore the legacy group: %+v", receipt)
		}
	case receipt.Stage != "completed" || gateway.ID == oldGateway || helper.ID == oldHelper || !u.pinCommitted(receipt.ID):
		t.Fatalf("upgrade did not commit the new group: %+v", receipt)
	case enabled:
		if launcherErr != nil || !launcher.State.Running || launcher.Image != gateway.Image ||
			!launcherMounts(launcher, u.project+"_relaymux_control", u.project+"_relaymux_jobs") {
			t.Fatal("launcher did not use a matching, hardened layout")
		}
	default:
		if !missing(launcherErr) {
			t.Fatal("launcher was created when Modal was disabled")
		}
	}
	if failedStage != "" || !enabled {
		for _, key := range []string{"relaymux_control", "relaymux_jobs"} {
			if !missing(u.call(ctx, "GET", "/volumes/"+u.project+"_"+key, nil, &dockerVolume{})) {
				t.Fatal("unexpected launcher volume")
			}
		}
	}
}

type accountBinding struct {
	Connection, Deployment, Namespace, Workspace, Environment, Seal string
}

const bindingScript = `
import hashlib, json, os, sqlite3, sys
from urllib.error import HTTPError
from urllib.request import Request, urlopen

headers = {"Content-Type": "application/json"}
def post(path, data):
    try:
        with urlopen(Request("http://127.0.0.1:8080/api/v1/" + path, json.dumps(data).encode(), headers), timeout=5) as response:
            return json.load(response), response.headers
    except HTTPError as exc:
        print(json.dumps({"error": f"{path} returned {exc.code}"}))
        sys.exit(1)

if sys.argv[1] == "true":
    login, response_headers = post("auth/login", {"email":"fixture@relaymux.test", "password":os.environ["RELAYMUX_ADMIN_PASSWORD"]})
    headers["Cookie"] = response_headers["Set-Cookie"].split(";", 1)[0]
    headers["X-CSRF-Token"] = login["csrf_token"]
    for index, name in enumerate(("a", "b")):
        proxy, _ = post("admin/proxies", {"name":"fixture-"+name, "protocol":"http", "host":"127.0.0.1",
                                         "port":19800+index, "enabled":True})
        conn, _ = post("admin/compute/connections", {"name":"upgrade-fixture-"+name, "driver":"modal",
            "credential_json":json.dumps({"token_id":"offline-"+name,"token_secret":"fixture-"+name}),
            "egress_mode":"proxy_required","proxy_id":proxy["id"],"namespace_prefix":"test-"+name,
            "workspace_id":"ta-"+name,"environment_name":"stage-"+name})
        post("admin/compute/deployments", {"slug":"fixture-"+name, "connection_id":conn["id"],
                                         "artifact_id":"art-modal-vllm-serverless-llm-v2"})
db = sqlite3.connect("file:/data/relaymux.db?mode=ro", uri=True)
rows = db.execute("""
    SELECT c.id,d.id,d.resource_namespace,c.workspace_id,c.environment_name,c.credential_enc
    FROM compute_connections c JOIN compute_deployments d ON d.connection_id=c.id
    WHERE c.name LIKE 'upgrade-fixture-%' ORDER BY c.name
""")
print(json.dumps({"rows":[dict(Connection=c,Deployment=d,Namespace=n,Workspace=w,Environment=e,
    Seal=hashlib.sha256(seal.encode()).hexdigest() if seal else "") for c,d,n,w,e,seal in rows]}))
`

func fixtureBindings(t *testing.T, u *updater, gatewayID string, seed bool) []accountBinding {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var check struct {
		ID string `json:"Id"`
	}
	cmd := []string{launcherPython, "-B", "-c", bindingScript, fmt.Sprint(seed)}
	if err := u.call(ctx, "POST", "/containers/"+gatewayID+"/exec", map[string]any{
		"Cmd": cmd, "AttachStdout": true, "Tty": true,
	}, &check); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Error string
		Rows  []accountBinding
	}
	if err := u.call(ctx, "POST", "/exec/"+check.ID+"/start", map[string]bool{"Tty": true}, &result); err != nil {
		t.Fatalf("binding fixture did not return a receipt: %v", err)
	}
	if result.Error != "" || len(result.Rows) != 2 {
		t.Fatalf("binding fixture did not return two accounts: %s", result.Error)
	}
	a, b := result.Rows[0], result.Rows[1]
	if a.Connection == b.Connection || a.Deployment == b.Deployment || a.Namespace == "" || a.Namespace == b.Namespace ||
		a.Workspace != "ta-a" || b.Workspace != "ta-b" || a.Environment != "stage-a" || b.Environment != "stage-b" ||
		a.Seal == "" || a.Seal == b.Seal {
		t.Fatal("account fixture lost its separate deployment, credential or workspace bindings")
	}
	return result.Rows
}

func assertFixtureBindings(t *testing.T, u *updater, want []accountBinding) {
	t.Helper()
	gateway, err := u.service(t.Context(), gatewayRole)
	if err != nil {
		t.Fatal(err)
	}
	if actual := fixtureBindings(t, u, gateway.ID, false); !slices.Equal(actual, want) {
		t.Fatal("upgrade changed credential ciphertext or deployment ownership")
	}
}

func rollbackExistingGroup(t *testing.T, u *updater, secret string) {
	t.Helper()
	previous := map[string]string{}
	for _, role := range []string{gatewayRole, launcherRole, updaterRole} {
		current, err := u.service(t.Context(), role)
		if err != nil {
			t.Fatal(err)
		}
		previous[role] = current.ID
	}
	pinPath := filepath.Join(fixtureState, "gateway-image.yml")
	pin, err := os.ReadFile(pinPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixtureState, "fixture-variant"), []byte("wrongversion"), 0600); err != nil {
		t.Fatal(err)
	}
	u = fixtureUpdater(u.project, secret)
	receipt := dispatchFixtureUpgrade(t, u)
	if receipt.Stage != "failed" || receipt.FailedStage != "checking_launcher" || receipt.Rollback != "succeeded" {
		t.Fatal("upgrade did not roll back an existing launcher group")
	}
	for role, oldID := range previous {
		current, err := u.service(t.Context(), role)
		if err != nil || current.ID != oldID || !current.State.Running {
			t.Fatalf("rollback did not restore running %s", role)
		}
	}
	actual, err := os.ReadFile(pinPath)
	if err != nil || string(pin) != string(actual) {
		t.Fatal("failed upgrade changed the committed Compose pin")
	}
}
