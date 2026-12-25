package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const allowedImage = imagePrefixForTest + "2.0.0-rc.1"
const imagePrefixForTest = "ghcr.io/relaymux/relaymux:"

func testUpdater(t *testing.T) *updater {
	t.Helper()
	return &updater{secret: []byte(strings.Repeat("x", 32)), seen: make(map[[32]byte]time.Time),
		project: "fixture", name: "fixture-relaymux-1", probeTimeout: 120 * time.Millisecond}
}

func signedUpdate(t *testing.T, u *updater, method, path, body string, at time.Time, sign bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if sign {
		stamp := at.UTC().Format(time.RFC3339Nano)
		mac := hmac.New(sha256.New, u.secret)
		_, _ = fmt.Fprintf(mac, "%s\n%s\n%s\n%s", stamp, method, req.URL.Path, body)
		req.Header.Set("X-Updater-Timestamp", stamp)
		req.Header.Set("X-Updater-Signature", hex.EncodeToString(mac.Sum(nil)))
	}
	w := httptest.NewRecorder()
	u.handle(w, req)
	return w
}

func TestUpdaterHMACReplayAndInputWhitelist(t *testing.T) {
	u := testUpdater(t)
	now := time.Now()
	if rec := signedUpdate(t, u, "GET", "/job", "", now, false); rec.Code != 401 {
		t.Fatalf("unsigned request: %d", rec.Code)
	}
	if rec := signedUpdate(t, u, "GET", "/job", "", now.Add(-61*time.Second), true); rec.Code != 401 {
		t.Fatalf("expired request: %d", rec.Code)
	}
	if rec := signedUpdate(t, u, "GET", "/job", "", now.Add(61*time.Second), true); rec.Code != 401 {
		t.Fatalf("future request: %d", rec.Code)
	}
	if rec := signedUpdate(t, u, "GET", "/job", "", now, true); rec.Code != 200 {
		t.Fatalf("signed request: %d", rec.Code)
	}
	if rec := signedUpdate(t, u, "GET", "/job", "", now, true); rec.Code != 401 {
		t.Fatalf("replayed request: %d", rec.Code)
	}
	for _, body := range []string{
		`{"id":"aaaaaaaaaaaaaaaaaaaaaaaa","image":"ghcr.io/relaymux/relaymux:latest"}`,
		`{"id":"aaaaaaaaaaaaaaaaaaaaaaaa","image":"ghcr.io/relaymux/relaymux:1.2.3; id"}`,
		`{"id":"aaaaaaaaaaaaaaaaaaaaaaaa","image":"example.invalid/relaymux/relaymux:1.2.3"}`,
		`{"id":"aaaaaaaaaaaaaaaaaaaaaaaa","image":"ghcr.io/relaymux/relaymux:1.2.3","container":"unrelated"}`,
	} {
		if rec := signedUpdate(t, u, "POST", "/update", body, now, true); rec.Code != 400 {
			t.Fatalf("invalid input was accepted: %d", rec.Code)
		}
	}
	req := httptest.NewRequest("GET", "/job", nil)
	req.Header.Set("X-Updater-Timestamp", now.Format(time.RFC3339Nano))
	req.Header.Set("X-Updater-Signature", strings.Repeat("a", 64))
	w := httptest.NewRecorder()
	u.handle(w, req)
	if w.Code != 401 {
		t.Fatalf("wrong signature: %d", w.Code)
	}
}

func TestDockerUpgradeKeepsConfigAndRestoresOnUnhealthy(t *testing.T) {
	for _, tc := range []struct{ compute, failHealth bool }{{}, {false, true}, {true, false}, {true, true}} {
		t.Run(fmt.Sprintf("compute=%v/healthFailure=%v", tc.compute, tc.failHealth), func(t *testing.T) {
			failHealth := tc.failHealth
			u := testUpdater(t)
			u.pinDir = t.TempDir()
			pin := filepath.Join(u.pinDir, "gateway-image.yml")
			if err := os.WriteFile(pin, []byte("old pin\n"), 0644); err != nil {
				t.Fatal(err)
			}
			targetImage := allowedImage
			var imageEnv []string
			if tc.compute {
				targetImage += "-compute"
				imageEnv = []string{"RELAYMUX_COMPUTE_MODAL_BIN=/opt/relaymux/venv/bin/modal"}
			}
			oldImageID := "sha256:" + strings.Repeat("f", 64)
			helperID := strings.Repeat("1", 64)
			helperImage := "sha256:" + strings.Repeat("2", 64)
			gatewayLabels := u.labels(gatewayRole)
			oldID := strings.Repeat("a", 64)
			newID := strings.Repeat("b", 64)
			newImageID := "sha256:" + strings.Repeat("c", 64)
			oldExecID := strings.Repeat("d", 64)
			newExecID := strings.Repeat("e", 64)
			name := "/" + u.name
			oldName := name
			probePolls := 0
			oldStopped, newStarted, oldRestarted, oldDeleted, newDeleted := false, false, false, false, false
			var config map[string]json.RawMessage
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := strings.TrimPrefix(r.URL.Path, "/v1.44")
				switch r.Method + " " + p {
				case "GET /containers/" + u.name + "/json":
					if newStarted && !newDeleted {
						_ = json.NewEncoder(w).Encode(map[string]any{
							"Id": newID, "Name": name, "Config": map[string]json.RawMessage{"Labels": config["Labels"]},
						})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"Id": oldID, "Image": oldImageID, "Name": name, "State": map[string]bool{"Running": true},
						"Config": map[string]any{"Image": "old-digest", "User": "65532:65532", "Env": []string{"FIXTURE=ok", "RELAYMUX_COMPUTE_ENABLED=false"},
							"Labels": gatewayLabels},
						"HostConfig": map[string]any{"ReadonlyRootfs": true, "SecurityOpt": []string{"no-new-privileges:true"},
							"Binds": []string{"fixture-data:/data"}, "NetworkMode": "fixture_net"},
						"Mounts": []map[string]any{{"Type": "volume", "Name": "fixture-data", "Destination": "/data", "RW": true},
							{"Type": "volume", "Name": "anonymous-cache", "Destination": "/cache", "RW": false}},
						"NetworkSettings": map[string]any{"Networks": map[string]any{"fixture_net": map[string]any{"Aliases": []string{"relaymux"}}}},
					})
				case "GET /containers/" + u.serviceName(updaterRole) + "/json":
					_ = json.NewEncoder(w).Encode(map[string]any{
						"Id": helperID, "Image": helperImage, "Name": "/" + u.serviceName(updaterRole),
						"State":  map[string]bool{"Running": true},
						"Config": map[string]any{"User": "0:0", "Labels": u.labels(updaterRole)},
						"HostConfig": map[string]any{"ReadonlyRootfs": true, "CapDrop": []string{"ALL"},
							"SecurityOpt": []string{"no-new-privileges"}},
						"Mounts": []map[string]any{
							{"Type": "bind", "Source": dockerSocket, "Destination": dockerSocket},
							{"Type": "volume", "Name": "state", "Destination": u.pinDir, "RW": true},
						},
					})
				case "GET /images/" + oldImageID + "/json":
					_ = json.NewEncoder(w).Encode(map[string]any{"Id": oldImageID, "Config": map[string]any{"Env": imageEnv}})
				case "POST /images/create":
					if r.URL.Query().Get("fromImage") != targetImage {
						t.Error("incorrect image requested")
					}
					_, _ = w.Write([]byte("{\"status\":\"done\"}\n"))
				case "GET /images/" + targetImage + "/json":
					_ = json.NewEncoder(w).Encode(map[string]any{"Id": newImageID, "Config": map[string]any{"Env": imageEnv}})
				case "POST /containers/" + oldID + "/stop":
					oldStopped = true
					w.WriteHeader(204)
				case "POST /containers/" + oldID + "/rename":
					oldName = "/" + r.URL.Query().Get("name")
					w.WriteHeader(204)
				case "POST /containers/create":
					if !oldStopped || oldName == name || r.URL.Query().Get("name") != u.name {
						t.Error("new container created before reserving name")
					}
					if json.NewDecoder(r.Body).Decode(&config) != nil {
						t.Error("invalid create payload")
					}
					_ = json.NewEncoder(w).Encode(map[string]string{"Id": newID})
				case "POST /containers/" + newID + "/start":
					newStarted = true
					w.WriteHeader(204)
				case "POST /containers/" + newID + "/exec":
					probePolls = 0
					_ = json.NewEncoder(w).Encode(map[string]string{"Id": newExecID})
				case "POST /containers/" + oldID + "/exec":
					_ = json.NewEncoder(w).Encode(map[string]string{"Id": oldExecID})
				case "POST /exec/" + newExecID + "/start", "POST /exec/" + oldExecID + "/start":
					w.WriteHeader(200)
				case "GET /exec/" + newExecID + "/json":
					probePolls++
					if probePolls == 1 {
						_ = json.NewEncoder(w).Encode(map[string]any{"Running": true, "ExitCode": nil})
						return
					}
					code := 0
					if failHealth {
						code = 1
					}
					_ = json.NewEncoder(w).Encode(map[string]int{"ExitCode": code})
				case "GET /exec/" + oldExecID + "/json":
					_ = json.NewEncoder(w).Encode(map[string]int{"ExitCode": 0})
				case "GET /containers/" + oldID + "/json":
					_ = json.NewEncoder(w).Encode(map[string]any{"Id": oldID, "Name": oldName, "Config": map[string]any{"Labels": gatewayLabels}})
				case "POST /containers/" + oldID + "/start":
					oldRestarted = true
					w.WriteHeader(204)
				case "DELETE /containers/" + newID:
					newDeleted = true
					w.WriteHeader(204)
				case "DELETE /containers/" + oldID:
					oldDeleted = true
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected mock request: %s %s", r.Method, r.URL)
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			u.docker = mockEngineClient(srv)
			j := job{ID: strings.Repeat("d", 24), TargetVersion: "2.0.0-rc.1", Stage: "downloading"}
			tx := transaction{ID: j.ID}
			err := u.applyGroup(t.Context(), &tx, &j, helperImage)
			if err != nil != failHealth {
				t.Fatalf("update: %v", err)
			}
			wantPin := "# relaymux-upgrade " + j.ID + "\nservices:\n  relaymux:\n    image: " + targetImage +
				"\n  updater:\n    image: " + allowedImage + "-updater\n"
			if failHealth {
				if rollbackErr := u.failTransaction(&tx, j, err.Error()); rollbackErr != nil {
					t.Fatal(rollbackErr)
				}
				failed, readErr := u.readJob()
				if readErr != nil || failed.FailedStage != "restarting" || failed.Rollback != "succeeded" {
					t.Fatalf("invalid rollback result: %+v, %v", failed, readErr)
				}
			} else if err := u.finalize(t.Context(), &tx, j); err != nil {
				t.Fatal(err)
			}
			if failHealth {
				wantPin = "old pin\n"
			}
			if got, err := os.ReadFile(pin); err != nil || string(got) != wantPin {
				t.Fatalf("Compose pin after swap: %q, %v", got, err)
			}
			if !newStarted || oldDeleted == failHealth || oldRestarted != failHealth || newDeleted != failHealth || (failHealth && oldName != name) {
				t.Fatalf("invalid replacement cleanup: newStarted=%v oldDeleted=%v restored=%v newDeleted=%v", newStarted, oldDeleted, oldRestarted, newDeleted)
			}
			for key, want := range map[string]string{"Env": "FIXTURE=ok", "Image": newImageID, "HostConfig": "anonymous-cache",
				"NetworkingConfig": "fixture_net", "User": "65532:65532"} {
				if !strings.Contains(string(config[key]), want) {
					t.Errorf("replacement lost %s", key)
				}
			}
		})
	}
}

func TestDockerUpdaterRejectsWrongTargetBeforePull(t *testing.T) {
	u := testUpdater(t)
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/"+u.name+"/json") {
			t.Error("Docker mutation attempted")
		}
		_, _ = w.Write([]byte(`{"Id":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Name":"/unrelated","State":{"Running":true}}`))
	}))
	defer srv.Close()
	u.docker = mockEngineClient(srv)
	u.pinDir = t.TempDir()
	if err := u.startHandoff(t.Context(), job{ID: strings.Repeat("a", 24), TargetVersion: "2.0.0-rc.1"}); err == nil || calls != 1 {
		t.Fatalf("wrong target accepted: %v / %d calls", err, calls)
	}
}

type engineTransport struct {
	base      string
	transport http.RoundTripper
}

func (tr engineTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c := req.Clone(context.Background())
	c = c.WithContext(req.Context())
	c.URL.Scheme = "http"
	c.URL.Host = tr.base
	return tr.transport.RoundTrip(c)
}

func mockEngineClient(server *httptest.Server) *http.Client {
	return &http.Client{Transport: engineTransport{base: strings.TrimPrefix(server.URL, "http://"), transport: server.Client().Transport}}
}
