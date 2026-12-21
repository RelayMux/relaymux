package ops

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestSelfUpdateVerifiesAndRollsBack(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("runs real Linux executable fixtures")
	}
	for _, scenario := range []string{"checksum", "preflight", "success"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "relaymux")
			old := "#!/bin/sh\nprintf '%s\\n' 'relaymux 1.2.3 (commit=old)'\n"
			next := "#!/bin/sh\nprintf '%s\\n' 'relaymux 1.2.4 (commit=new)'\n"
			if scenario == "preflight" {
				next = strings.Replace(next, "1.2.4", "9.9.9", 1)
			}
			if err := os.WriteFile(exe, []byte(old), 0o755); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte(next))
			if scenario == "checksum" {
				sum[0] ^= 1
			}
			arch := "relaymux-linux-" + runtime.GOARCH
			fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/RelayMux/relaymux/releases/latest":
					origin := "http://" + r.Host
					_ = json.NewEncoder(w).Encode(updateRelease{Tag: "v1.2.4", Assets: []releaseAsset{
						{Name: arch, URL: origin + "/redirect"}, {Name: "checksums.txt", URL: origin + "/sums"},
					}})
				case "/sums":
					_, _ = fmt.Fprintf(w, "%x  %s\n", sum, arch)
				case "/redirect":
					http.Redirect(w, r, "/binary", http.StatusFound)
				case "/binary":
					_, _ = w.Write([]byte(next))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(fixture.Close)
			signaled := make(chan struct{}, 2)
			cfg := UpdateConfig{Version: "1.2.3", APIBase: fixture.URL, execPath: exe, dataDir: dir, restart: func() error {
				signaled <- struct{}{}
				return nil
			}}
			u := openUpdateFixture(t, cfg)
			u.mode = modeBinary
			if _, err := u.backup.store.CreateUser(t.Context(), domain.User{Email: "fixture@example.test", PasswordHash: "fixture"}); err != nil {
				t.Fatal(err)
			}
			if _, err := u.Apply(t.Context(), "1.2.4", false, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := u.Apply(t.Context(), "1.2.4", false, nil); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("second job: %v", err)
			}
			if scenario != "success" {
				job := waitUpdateJob(t, u, "failed")
				expected := "verifying"
				if scenario == "preflight" {
					expected = "preflight"
				}
				if !strings.Contains(job.Error, expected) {
					t.Fatalf("failure stage: %+v", job)
				}
				assertUpdateFile(t, exe, old)
				for _, name := range []string{pendingMarker, previousBinary, previousMetadata} {
					if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("%s present after failure", name)
					}
				}
				if matches, _ := filepath.Glob(filepath.Join(dir, ".relaymux-release-*")); len(matches) != 0 {
					t.Fatalf("staged download survived: %v", matches)
				}
				return
			}
			awaitUpdateSignal(t, signaled)
			assertUpdateFile(t, exe, next)
			assertUpdateFile(t, filepath.Join(dir, previousBinary), old)
			prev, err := u.previous()
			if err != nil || prev.Version != cfg.Version {
				t.Fatalf("previous metadata: %+v %v", prev, err)
			}
			backups, _ := filepath.Glob(filepath.Join(dir, "backups", "pre-upgrade-1.2.3-*.db"))
			if len(backups) != 1 {
				t.Fatalf("missing backup: %v", backups)
			}
			db, err := sql.Open("sqlite", backups[0])
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var count int
			if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil || count != 1 {
				t.Fatalf("backup contents: %d %v", count, err)
			}
			if err := clearUpgradeMarker(dir, "1.2.4"); err != nil {
				t.Fatal(err)
			}
			cfg = u.cfg
			cfg.Version = "1.2.4"
			restarted, err := NewUpdaterService(cfg, u.backup, nil)
			if err != nil {
				t.Fatal(err)
			}
			restarted.mode = modeBinary
			if job := restarted.Job(t.Context()); job.Stage != "completed" {
				t.Fatalf("result after restart: %+v", job)
			}
			if _, err := restarted.Rollback(t.Context(), nil); err != nil {
				t.Fatal(err)
			}
			awaitUpdateSignal(t, signaled)
			assertUpdateFile(t, exe, old)
		})
	}
}

func waitUpdateJob(t *testing.T, u *UpdaterService, stage string) UpdateJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j := u.Job(t.Context()); j.Stage == stage {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("wanted stage %q, got %+v", stage, u.Job(t.Context()))
	return UpdateJob{}
}

func awaitUpdateSignal(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(6 * time.Second):
		t.Fatal("restart not requested")
	}
}

func assertUpdateFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("unexpected executable contents: %s (%v)", path, err)
	}
}
