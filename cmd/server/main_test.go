package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestTrustedProxyConfigAtStartup(t *testing.T) {
	t.Setenv("RELAYMUX_TRUSTED_PROXY_CIDRS", "")
	if cfg, err := parseArgs(nil); err != nil || len(cfg.TrustedProxyCIDRs) != 0 {
		t.Fatalf("default trusted proxies: %v, %v", cfg.TrustedProxyCIDRs, err)
	}
	t.Setenv("RELAYMUX_TRUSTED_PROXY_CIDRS", "127.0.0.1, 2001:db8::3/64")
	if cfg, err := parseArgs(nil); err != nil || len(cfg.TrustedProxyCIDRs) != 2 ||
		cfg.TrustedProxyCIDRs[0].String() != "127.0.0.1/32" || cfg.TrustedProxyCIDRs[1].String() != "2001:db8::/64" {
		t.Fatalf("configured proxies: %v, %v", cfg.TrustedProxyCIDRs, err)
	}
	t.Setenv("RELAYMUX_TRUSTED_PROXY_CIDRS", "127.0.0.1,")
	err := run(t.Context(), []string{"serve"}, discardLogger(), func(string) { t.Error("invalid trusted proxies reached the listener") })
	if err == nil || !strings.Contains(err.Error(), "RELAYMUX_TRUSTED_PROXY_CIDRS") {
		t.Fatalf("invalid proxy configuration did not stop startup: %v", err)
	}
}

func startTestServer(t *testing.T, ctx context.Context, args []string, logger *slog.Logger) (string, <-chan error) {
	t.Helper()
	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- run(ctx, args, logger, func(addr string) {
			addrCh <- addr
		})
	}()

	select {
	case addr := <-addrCh:
		return addr, errCh
	case err := <-errCh:
		t.Fatalf("server exited prematurely: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for server to listen")
	}
	return "", errCh
}

func waitForServerExit(t *testing.T, errCh <-chan error) {
	t.Helper()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("server exited with error: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for server shutdown")
	}
}

func TestServerLifecycleAndBrandSeed(t *testing.T) {
	t.Setenv("RELAYMUX_ENV", "development")
	t.Setenv("RELAYMUX_SECRET_KEY", "")
	t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)

	seed := `[{"host":"tenant.example.test","brandName":"Tenant Gateway","accentDark":"#3B82A6","accentLight":"#1F5A7A","commercialLicense":true}]`
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	go func() {
		errCh <- run(ctx, []string{
			"serve",
			"--addr", "127.0.0.1:0",
			"--db-driver", "sqlite",
			"--db-dsn", ":memory:",
			"--brand-seed", seed,
		}, logger, func(addr string) {
			addrCh <- addr
		})
	}()

	var listenAddr string
	select {
	case listenAddr = <-addrCh:
	case err := <-errCh:
		t.Fatalf("server exited prematurely: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for server to listen")
	}

	resp, err := http.Get("http://" + listenAddr + "/health")
	if err != nil {
		t.Fatalf("GET /health failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}

	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode /health json: %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("unexpected /health payload: %+v", payload)
	}

	// Probe per-Host dynamic white-label brand injection against live TCP server.
	req, err := http.NewRequest(http.MethodGet, "http://"+listenAddr+"/docs", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Host = "tenant.example.test"
	htmlResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /docs failed: %v", err)
	}
	defer func() { _ = htmlResp.Body.Close() }()
	htmlBytes, _ := io.ReadAll(htmlResp.Body)
	if htmlResp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), "Tenant Gateway") {
		t.Fatalf("expected seeded tenant brand in HTML, status=%d body=%s", htmlResp.StatusCode, string(htmlBytes))
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("graceful shutdown returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for graceful shutdown")
	}
}

func TestVersionSubcommand(t *testing.T) {
	origVersion, origCommit, origBuildTime := version, commit, buildTime
	t.Cleanup(func() {
		version, commit, buildTime = origVersion, origCommit, origBuildTime
	})
	version, commit, buildTime = "v0.4.0-test", "abc1234", "2026-12-16T00:00:00Z"

	logger := discardLogger()
	var stdout bytes.Buffer
	if err := runWithIO(context.Background(), []string{"version"}, &stdout, logger, nil); err != nil {
		t.Fatalf("version subcommand failed: %v", err)
	}
	want := "relaymux v0.4.0-test (commit=abc1234 build_time=2026-12-16T00:00:00Z)\n"
	if stdout.String() != want {
		t.Fatalf("version output = %q, want %q", stdout.String(), want)
	}

	if err := runWithIO(context.Background(), []string{"version", "extra"}, &bytes.Buffer{}, logger, nil); err == nil {
		t.Fatal("expected version with positional argument to fail")
	}
	if err := runWithIO(context.Background(), []string{"version", "--bogus"}, &bytes.Buffer{}, logger, nil); err == nil {
		t.Fatal("expected version with unknown flag to fail")
	}
}

func TestHealthcheckSubcommand(t *testing.T) {
	logger := discardLogger()
	ctx := context.Background()

	t.Run("healthy endpoint", func(t *testing.T) {
		t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
		t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("healthcheck method = %s, want GET", r.Method)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		defer srv.Close()
		if err := run(ctx, []string{"healthcheck", "--url", srv.URL, "--timeout", "2s"}, logger, nil); err != nil {
			t.Fatalf("healthcheck on healthy endpoint failed: %v", err)
		}
	})

	t.Run("default url from RELAYMUX_ADDR", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}))
		defer srv.Close()
		t.Setenv("RELAYMUX_ADDR", strings.TrimPrefix(srv.URL, "http://"))
		if err := run(ctx, []string{"healthcheck"}, logger, nil); err != nil {
			t.Fatalf("healthcheck with RELAYMUX_ADDR default failed: %v", err)
		}
	})

	t.Run("service unavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"degraded"}`))
		}))
		defer srv.Close()
		if err := run(ctx, []string{"healthcheck", "--url", srv.URL}, logger, nil); err == nil {
			t.Fatal("expected healthcheck to fail on HTTP 503")
		}
	})

	t.Run("non-json body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`not json`))
		}))
		defer srv.Close()
		if err := run(ctx, []string{"healthcheck", "--url", srv.URL}, logger, nil); err == nil {
			t.Fatal("expected healthcheck to fail on non-JSON 200 response")
		}
	})

	t.Run("wrong status payload", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"status":"degraded"}`))
		}))
		defer srv.Close()
		if err := run(ctx, []string{"healthcheck", "--url", srv.URL}, logger, nil); err == nil {
			t.Fatal("expected healthcheck to fail when status is not ok")
		}
	})

	t.Run("unreachable endpoint", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve ephemeral port: %v", err)
		}
		addr := ln.Addr().String()
		if err := ln.Close(); err != nil {
			t.Fatalf("close reserved port: %v", err)
		}
		if err := run(ctx, []string{"healthcheck", "--url", "http://" + addr + "/health", "--timeout", "1s"}, logger, nil); err == nil {
			t.Fatal("expected healthcheck to fail on unreachable endpoint")
		}
	})

	t.Run("invalid flags", func(t *testing.T) {
		if err := run(ctx, []string{"healthcheck", "--url", "http://127.0.0.1:1", "--timeout", "0s"}, logger, nil); err == nil {
			t.Fatal("expected non-positive timeout to fail")
		}
		if err := run(ctx, []string{"healthcheck", "--url", "http://127.0.0.1:1", "extra"}, logger, nil); err == nil {
			t.Fatal("expected positional argument to fail")
		}
	})

	t.Run("default url mapping", func(t *testing.T) {
		cases := []struct {
			envAddr string
			want    string
		}{
			{"", "http://127.0.0.1:8080/health"},
			{":9090", "http://127.0.0.1:9090/health"},
			{"0.0.0.0:8081", "http://127.0.0.1:8081/health"},
			{"[::]:8082", "http://127.0.0.1:8082/health"},
			{"127.0.0.1:8083", "http://127.0.0.1:8083/health"},
			{"not-an-address", "http://127.0.0.1:8080/health"},
		}
		for _, tc := range cases {
			if got := defaultHealthcheckURL(tc.envAddr); got != tc.want {
				t.Errorf("defaultHealthcheckURL(%q) = %q, want %q", tc.envAddr, got, tc.want)
			}
		}
	})
}

func TestProductionEnvRequiresStrongSecretKey(t *testing.T) {
	logger := discardLogger()
	blockedPath := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("create sentinel file: %v", err)
	}
	blockedDSN := filepath.Join(blockedPath, "relaymux.db")
	baseArgs := []string{
		"serve",
		"--addr", "127.0.0.1:0",
		"--db-driver", "sqlite",
		"--db-dsn", blockedDSN,
	}
	t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", "")

	cases := []struct {
		name    string
		env     string
		key     string
		wantErr string
	}{
		{"production missing key", "production", "", "RELAYMUX_SECRET_KEY"},
		{"production short key", "production", strings.Repeat("s", 31), "RELAYMUX_SECRET_KEY"},
		{"production dev fallback key", "production", devFallbackSecretKey, "RELAYMUX_SECRET_KEY"},
		{"production whitespace padded short key", "production", " " + strings.Repeat("s", 31) + " ", "RELAYMUX_SECRET_KEY"},
		{"invalid env", "prod", strings.Repeat("s", 32), "invalid RELAYMUX_ENV"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RELAYMUX_ENV", tc.env)
			t.Setenv("RELAYMUX_SECRET_KEY", tc.key)
			err := run(context.Background(), baseArgs, logger, nil)
			if err == nil {
				t.Fatal("expected startup validation error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want containing %q", err, tc.wantErr)
			}
			if strings.Contains(err.Error(), "ssss") {
				t.Fatalf("error must not leak secret key material: %v", err)
			}
		})
	}

	t.Run("production accepts 32-byte key", func(t *testing.T) {
		t.Setenv("RELAYMUX_ENV", "production")
		t.Setenv("RELAYMUX_SECRET_KEY", strings.Repeat("k", 32))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		_, errCh := startTestServer(t, ctx, []string{
			"serve",
			"--addr", "127.0.0.1:0",
			"--db-driver", "sqlite",
			"--db-dsn", ":memory:",
		}, discardLogger())
		cancel()
		waitForServerExit(t, errCh)
	})
}

func TestDevelopmentEnvWarnsOnMissingSecretKey(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	t.Setenv("RELAYMUX_ENV", "development")
	t.Setenv("RELAYMUX_SECRET_KEY", "")
	t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, errCh := startTestServer(t, ctx, []string{
		"serve",
		"--addr", "127.0.0.1:0",
		"--db-driver", "sqlite",
		"--db-dsn", ":memory:",
	}, logger)
	cancel()
	waitForServerExit(t, errCh)

	text := logs.String()
	if !strings.Contains(text, "level=WARN") || !strings.Contains(text, "RELAYMUX_SECRET_KEY") {
		t.Fatalf("expected development warning mentioning RELAYMUX_SECRET_KEY, logs=%q", text)
	}
}

func TestShutdownTimeoutConfig(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		want        time.Duration
		wantClamped bool
		wantErr     bool
	}{
		{"default", "", 15 * time.Second, false, false},
		{"blank spaces", "   ", 15 * time.Second, false, false},
		{"custom", "30", 30 * time.Second, false, false},
		{"max boundary", "120", 120 * time.Second, false, false},
		{"over max clamps", "300", 120 * time.Second, true, false},
		{"zero rejected", "0", 0, false, true},
		{"negative rejected", "-1", 0, false, true},
		{"non-numeric rejected", "abc", 0, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", tc.raw)
			cfg, err := parseArgs(nil)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for RELAYMUX_SHUTDOWN_TIMEOUT_SEC=%q", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseArgs failed: %v", err)
			}
			if cfg.ShutdownTimeout != tc.want {
				t.Fatalf("ShutdownTimeout = %s, want %s", cfg.ShutdownTimeout, tc.want)
			}
			if cfg.ShutdownTimeoutClamped != tc.wantClamped {
				t.Fatalf("ShutdownTimeoutClamped = %v, want %v", cfg.ShutdownTimeoutClamped, tc.wantClamped)
			}
		})
	}

	httpSrv := newHTTPServer(nil)
	if httpSrv.WriteTimeout != 0 {
		t.Fatalf("newHTTPServer WriteTimeout = %s, want 0 to protect SSE streams", httpSrv.WriteTimeout)
	}
	if httpSrv.ReadHeaderTimeout != 10*time.Second || httpSrv.IdleTimeout != 60*time.Second {
		t.Fatalf("unexpected server timeouts: read_header=%s idle=%s", httpSrv.ReadHeaderTimeout, httpSrv.IdleTimeout)
	}

	t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", "")
	if _, err := parseArgs([]string{"serve", "unexpected"}); err == nil {
		t.Fatal("expected unexpected positional argument for serve to be rejected")
	}
}

func TestGracefulShutdownDrainsActiveRequest(t *testing.T) {
	t.Setenv("RELAYMUX_ENV", "development")
	t.Setenv("RELAYMUX_SECRET_KEY", "")
	t.Setenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC", "5")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, errCh := startTestServer(t, ctx, []string{
		"serve",
		"--addr", "127.0.0.1:0",
		"--db-driver", "sqlite",
		"--db-dsn", ":memory:",
	}, discardLogger())

	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Get("http://" + addr + "/health")
	if err != nil {
		t.Fatalf("GET /health failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", resp.StatusCode)
	}

	cancel()
	waitForServerExit(t, errCh)

	// Verify newHTTPServer waits for an active handler before Shutdown completes.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("done"))
	}))
	serveDone := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveDone <- err
			return
		}
		serveDone <- nil
	}()

	reqDone := make(chan error, 1)
	go func() {
		resp, err := client.Get("http://" + ln.Addr().String() + "/slow")
		if err != nil {
			reqDone <- err
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			reqDone <- err
			return
		}
		if resp.StatusCode != http.StatusOK || string(body) != "done" {
			reqDone <- fmt.Errorf("slow response status=%d body=%q", resp.StatusCode, string(body))
			return
		}
		reqDone <- nil
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight request to enter handler")
	}

	shutdownDone := make(chan error, 1)
	go func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		shutdownDone <- srv.Shutdown(shutdownCtx)
	}()

	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned before active request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	select {
	case err := <-reqDone:
		if err != nil {
			t.Fatalf("in-flight request failed during drain: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight request to complete")
	}
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatalf("Shutdown failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Shutdown")
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Serve to return")
	}
}

func TestUnknownSubcommandRejected(t *testing.T) {
	err := run(context.Background(), []string{"bogus"}, discardLogger(), nil)
	if err == nil {
		t.Fatal("expected unknown subcommand to return an error")
	}
	if !strings.Contains(err.Error(), "unknown subcommand") || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unexpected error: %v", err)
	}
}
