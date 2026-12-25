package ops

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openUpdateFixture(t *testing.T, cfg UpdateConfig) *UpdaterService {
	t.Helper()
	prefixes := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	cfg.AllowLoopbackHTTP = AllowLoopbackUpdateBase(cfg.APIBase, prefixes)
	u, err := NewUpdaterService(cfg, updateFixtureBackup(t, prefixes), nil)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func updateFixtureBackup(t *testing.T, prefixes []netip.Prefix) *BackupService {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowedCIDRs: prefixes}})
	return NewBackupService(st, pool, nil)
}

func TestUpdaterRequiresExplicitLoopbackCIDRForHTTP(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/RelayMux/relaymux/releases/latest" {
			t.Errorf("unexpected release path %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(updateRelease{Tag: "v1.2.3"})
	}))
	t.Cleanup(fixture.Close)

	for _, tc := range []struct {
		name, base, cidr string
		want             bool
	}{
		{"no CIDR", fixture.URL, "", false},
		{"private CIDR", fixture.URL, "172.18.0.0/16", false},
		{"catch-all CIDR", fixture.URL, "127.0.0.1/0", false},
		{"different loopback IP", fixture.URL, "127.0.0.2/32", false},
		{"explicit loopback IP", fixture.URL, "127.0.0.1/32", true},
		{"localhost", strings.Replace(fixture.URL, "127.0.0.1", "localhost", 1), "127.0.0.1/32", true},
		{"public HTTP host", "http://example.com", "127.0.0.1/32", false},
		{"private HTTP host", "http://172.18.0.2", "172.18.0.0/16", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var prefixes []netip.Prefix
			if tc.cidr != "" {
				prefixes = append(prefixes, netip.MustParsePrefix(tc.cidr))
			}
			cfg := UpdateConfig{Version: "1.2.2", APIBase: tc.base}
			cfg.AllowLoopbackHTTP = AllowLoopbackUpdateBase(cfg.APIBase, prefixes)
			if cfg.AllowLoopbackHTTP != tc.want {
				t.Fatalf("loopback exception = %v, want %v", cfg.AllowLoopbackHTTP, tc.want)
			}
			u, err := NewUpdaterService(cfg, updateFixtureBackup(t, prefixes), nil)
			if !tc.want {
				if !errors.Is(err, domain.ErrInvalidConfig) {
					t.Fatalf("HTTP release base was not rejected: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if r, err := u.latest(t.Context(), false); err != nil || r.Tag != "v1.2.3" {
				t.Fatalf("mock release tag = %q, error = %v", r.Tag, err)
			}
		})
	}

	cfg := UpdateConfig{APIBase: "http://example.com", AllowLoopbackHTTP: true}
	if _, err := NewUpdaterService(cfg, updateFixtureBackup(t, nil), nil); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("enabled loopback exception admitted a public HTTP host: %v", err)
	}
}

func TestUpdateSemanticVersionOrdering(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"v1.10.0", "1.9.9", true}, {"1.2.3", "1.2.3-rc.9", true},
		{"1.2.3-rc.10", "1.2.3-rc.9", true}, {"1.2.3-1", "1.2.3-alpha", false},
		{"1.2.3+build.5", "v1.2.3+build.4", false}, {"1.2.3-01", "1.2.2", false},
		{"1.2.3", "dev", true}, {"unreleased", "1.2.3", false},
	} {
		if newerVersion(tc.a, tc.b) != tc.want {
			t.Errorf("newer(%q, %q) != %v", tc.a, tc.b, tc.want)
		}
	}
}

func TestUpdaterReleaseCacheRefreshAndTimeout(t *testing.T) {
	var hits atomic.Int32
	var slow atomic.Bool
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.URL.Path != "/repos/RelayMux/relaymux/releases/latest" {
			t.Errorf("release path %s", r.URL.Path)
		}
		if slow.Load() {
			<-r.Context().Done()
			return
		}
		tag := "v1.2.3"
		if n > 1 {
			tag = "v1.2.4"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": tag, "body": "Includes database migrations"})
	}))
	t.Cleanup(fixture.Close)
	u := openUpdateFixture(t, UpdateConfig{Version: "1.2.2", APIBase: fixture.URL, releaseTimeout: 500 * time.Millisecond})
	u.mode = modeManual
	status := u.Status(t.Context(), false)
	if status.LatestVersion != "1.2.3" || !status.HasUpdate || !status.HasNewMigrations ||
		strings.Count(status.ManualCommand, "RELAYMUX_IMAGE=ghcr.io/relaymux/relaymux:1.2.3") != 2 {
		t.Fatalf("status: %+v", status)
	}
	u.Status(t.Context(), false)
	if hits.Load() != 1 {
		t.Fatal("cached status refetched")
	}
	if status := u.Status(t.Context(), true); status.LatestVersion != "1.2.4" || hits.Load() != 2 {
		t.Fatalf("refresh: %+v", status)
	}
	slow.Store(true)
	if status := u.Status(t.Context(), true); status.LatestVersion != "1.2.4" || status.CheckError == "" {
		t.Fatalf("timeout did not return stale status: %+v", status)
	}
}

func TestUpdaterUsesConfiguredProxyAndNoDirectFallback(t *testing.T) {
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Host != "127.0.0.1:1" {
			t.Errorf("proxy request destination %s", r.URL.Host)
		}
		_, _ = w.Write([]byte("{\"tag_name\":\"v2.0.0\"}"))
	}))
	t.Cleanup(proxy.Close)
	cfg := UpdateConfig{Version: "1.0.0", APIBase: "http://127.0.0.1:1", ProxyID: "release-proxy"}
	u := openUpdateFixture(t, cfg)
	host, port, ok := strings.Cut(strings.TrimPrefix(proxy.URL, "http://"), ":")
	if !ok {
		t.Fatal("missing proxy port")
	}
	p, err := egress.ParseProxyURL("http://" + host + ":" + port)
	if err != nil {
		t.Fatal(err)
	}
	row, err := u.backup.store.CreateProxy(t.Context(), domain.EgressProxy{Name: "release proxy", Protocol: "http", Host: p.Host, Port: int(p.Port), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	u.cfg.ProxyID = row.ID
	if status := u.Status(t.Context(), true); status.LatestVersion != "2.0.0" || hits.Load() != 1 {
		t.Fatalf("proxy not used: %+v", status)
	}
	u.cfg.ProxyID = "missing"
	if _, err := u.latest(t.Context(), true); err == nil || hits.Load() != 1 {
		t.Fatalf("missing proxy did not fail closed: %v", err)
	}
}

func TestUpdaterRestrictsRedirectOrigin(t *testing.T) {
	var outsideCalls atomic.Int32
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsideCalls.Add(1)
	}))
	t.Cleanup(outside.Close)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/relative":
			http.Redirect(w, r, "/asset", http.StatusFound)
		case "/outside":
			http.Redirect(w, r, outside.URL, http.StatusFound)
		default:
			_, _ = w.Write([]byte("fixture"))
		}
	}))
	t.Cleanup(fixture.Close)
	u := openUpdateFixture(t, UpdateConfig{APIBase: fixture.URL})
	resp, err := u.fetchReleaseURL(t.Context(), fixture.URL+"/relative")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if _, err := u.fetchReleaseURL(t.Context(), fixture.URL+"/outside"); err == nil || outsideCalls.Load() != 0 {
		t.Fatal("cross-origin redirect reached unapproved endpoint")
	}
}

func TestUpdaterSidecarSigningAndJobs(t *testing.T) {
	var matched atomic.Bool
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"status":"ok","grouped_upgrade":true,"self_upgrade":true}`))
			return
		}
		if r.Header.Get("X-Updater-Timestamp") == "" || len(r.Header.Get("X-Updater-Signature")) != 64 {
			t.Error("sidecar call lacked authentication")
		}
		if r.Method == "POST" && r.URL.Path == "/update" {
			var payload map[string]string
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload["image"] != imagePrefix+"2.0.0" {
				t.Error("unexpected sidecar payload")
			}
			matched.Store(true)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_ = json.NewEncoder(w).Encode(UpdateJob{})
	}))
	t.Cleanup(sidecar.Close)
	u := openUpdateFixture(t, UpdateConfig{Version: "1.2.3", UpdaterEndpoint: sidecar.URL, UpdaterSecret: strings.Repeat("u", 32)})
	if u.deployMode(t.Context()) != modeDocker {
		t.Fatal("sidecar mode unavailable")
	}
	if err := u.sidecarRequest(context.Background(), "/update", map[string]string{"id": newUpdateID(), "image": imagePrefix + "2.0.0"}, nil); err != nil || !matched.Load() {
		t.Fatalf("dispatch failed: %v", err)
	}
}

func TestComputeUpgradeRequiresVariantAwareHelper(t *testing.T) {
	var supports atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if supports.Load() {
				_, _ = w.Write([]byte(`{"status":"ok","preserves_compute":true,"grouped_upgrade":true,"self_upgrade":true}`))
			} else {
				_, _ = w.Write([]byte(`{"status":"ok","preserves_compute":true}`))
			}
		} else if r.URL.Path == "/job" {
			_, _ = w.Write([]byte("{}"))
		} else {
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
		}
	}))
	t.Cleanup(server.Close)
	u := openUpdateFixture(t, UpdateConfig{Version: "1.2.3", APIBase: server.URL,
		computeImage: true, UpdaterEndpoint: server.URL, UpdaterSecret: strings.Repeat("u", 32)})
	status := u.Status(t.Context(), true)
	if status.CanOneClickUpgrade || strings.Count(status.ManualCommand, imagePrefix+"2.0.0-compute ") != 2 {
		t.Fatalf("legacy helper: mode=%s command=%s", status.DeployMode, status.ManualCommand)
	}
	supports.Store(true)
	if status = u.Status(t.Context(), false); !status.CanOneClickUpgrade || status.DeployMode != modeDocker {
		t.Fatal("compute-aware helper unavailable")
	}
}
