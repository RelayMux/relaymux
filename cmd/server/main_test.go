package main

import (
	"bytes"
	"context"
	"encoding/hex"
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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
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

func TestCORSAllowedOriginsConfigAtStartup(t *testing.T) {
	t.Setenv("RELAYMUX_CORS_ALLOWED_ORIGINS", "")
	if cfg, err := parseArgs(nil); err != nil || len(cfg.CORSAllowedOrigins) != 1 || cfg.CORSAllowedOrigins[0] != "*" {
		t.Fatalf("default CORS origins: %v, %v", cfg.CORSAllowedOrigins, err)
	}
	t.Setenv("RELAYMUX_CORS_ALLOWED_ORIGINS", "none")
	if cfg, err := parseArgs(nil); err != nil || cfg.CORSAllowedOrigins == nil || len(cfg.CORSAllowedOrigins) != 0 {
		t.Fatalf("disabled CORS origins: %#v, %v", cfg.CORSAllowedOrigins, err)
	}
	t.Setenv("RELAYMUX_CORS_ALLOWED_ORIGINS", "https://Studio.Example.Test/, http://localhost:5173")
	if cfg, err := parseArgs(nil); err != nil || len(cfg.CORSAllowedOrigins) != 2 ||
		cfg.CORSAllowedOrigins[0] != "https://studio.example.test" || cfg.CORSAllowedOrigins[1] != "http://localhost:5173" {
		t.Fatalf("configured CORS origins: %v, %v", cfg.CORSAllowedOrigins, err)
	}
	t.Setenv("RELAYMUX_CORS_ALLOWED_ORIGINS", "https://example.test/with-path")
	if _, err := parseArgs(nil); err == nil || !strings.Contains(err.Error(), "RELAYMUX_CORS_ALLOWED_ORIGINS") {
		t.Fatalf("invalid CORS origin should fail startup parsing: %v", err)
	}
}

func TestStorefrontAPITokenConfigValidation(t *testing.T) {
	base := serverConfig{
		Env:       "development",
		SecretKey: strings.Repeat("s", 32),
	}

	short := base
	short.StorefrontAPIToken = "too-short"
	if err := validateEnvConfig(short, discardLogger()); err == nil || !strings.Contains(err.Error(), "RELAYMUX_STOREFRONT_API_TOKEN") {
		t.Fatalf("expected short storefront token error, got %v", err)
	}

	same := base
	same.AdminAPIToken = strings.Repeat("a", 32)
	same.StorefrontAPIToken = strings.Repeat("a", 32)
	if err := validateEnvConfig(same, discardLogger()); err == nil || !strings.Contains(err.Error(), "distinct") {
		t.Fatalf("expected identical admin/storefront token error, got %v", err)
	}

	valid := base
	valid.AdminAPIToken = strings.Repeat("a", 32)
	valid.StorefrontAPIToken = strings.Repeat("b", 32)
	if err := validateEnvConfig(valid, discardLogger()); err != nil {
		t.Fatalf("expected distinct >=32-byte tokens to pass, got %v", err)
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
	_ = resp.Body.Close()
	_ = htmlResp.Body.Close()
	http.DefaultClient.CloseIdleConnections()

	cancel()
	waitForServerExit(t, errCh)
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
	// Finish the probe and release its idle connection before measuring shutdown.
	_, readErr := io.Copy(io.Discard, resp.Body)
	closeErr := resp.Body.Close()
	client.CloseIdleConnections()
	if err := errors.Join(readErr, closeErr); err != nil {
		t.Fatalf("finish /health response: %v", err)
	}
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

	// Serve returns once Shutdown closes the listener, even with a handler in flight.
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Serve to return")
	}
	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned before active request finished: %v", err)
	default:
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

func TestM11ProductionKeyPersistsAcrossServerRestarts(t *testing.T) {
	dir := t.TempDir()
	dsn, path := filepath.Join(dir, "relaymux.db"), filepath.Join(dir, ".relaymux.key")
	t.Setenv("RELAYMUX_ENV", "production")
	t.Setenv("RELAYMUX_SECRET_KEY", "")
	t.Setenv("RELAYMUX_SECRET_KEY_FILE", "")
	t.Setenv("RELAYMUX_SETUP_TOKEN", "setup-fixture")
	t.Setenv("RELAYMUX_ADMIN_EMAIL", "")
	t.Setenv("RELAYMUX_ADMIN_PASSWORD", "")

	args := []string{"serve", "--addr", "127.0.0.1:0", "--db-driver", "sqlite", "--db-dsn", dsn}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	readStatus := func(want string) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		addr, done := startTestServer(t, ctx, args, logger)
		client := &http.Client{Timeout: 5 * time.Second}
		client.CloseIdleConnections()
		defer client.CloseIdleConnections()
		resp, err := client.Get("http://" + addr + "/api/v1/public/setup/status")
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		cancel()
		waitForServerExit(t, done)
		if err != nil || resp.StatusCode != 200 || strings.TrimSpace(string(body)) != want {
			t.Fatalf("status returned %d: %s (%v)", resp.StatusCode, body, err)
		}
	}

	readStatus(`{"needs_setup":true,"requires_token":true,"secret_key_auto_generated":true}`)
	key, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(string(key))
	if err != nil || len(raw) != 32 {
		t.Fatal("persisted key is not a 32-byte hex value")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %o, want 0600", info.Mode().Perm())
	}

	// The existing environment bootstrap accepts the legacy six-character minimum.
	t.Setenv("RELAYMUX_ADMIN_EMAIL", "existing-automation@example.test")
	t.Setenv("RELAYMUX_ADMIN_PASSWORD", "legacy")
	readStatus(`{"needs_setup":false,"requires_token":false}`)
	reopened, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(reopened, key) {
		t.Fatal("restart did not preserve the original key")
	}
	if strings.Contains(logs.String(), string(key)) || !strings.Contains(logs.String(), "Back up the generated RelayMux secret key") {
		t.Fatal("startup log leaked key material or omitted the backup warning")
	}
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: dsn, SecretKey: string(key)})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	u, err := st.GetUserByEmail(t.Context(), "existing-automation@example.test")
	if err != nil || u.Role != domain.RoleAdmin {
		t.Fatalf("environment bootstrap did not create the administrator: %v", err)
	}
}

func TestM11SecretKeyMissingWithStoredData(t *testing.T) {
	for _, seed := range []string{"user", "encrypted settings"} {
		t.Run(seed, func(t *testing.T) {
			dir := t.TempDir()
			cfg := serverConfig{Env: "production", DBDSN: filepath.Join(dir, "relaymux.db")}
			st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: cfg.DBDSN, SecretKey: strings.Repeat("x", 32)})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			switch seed {
			case "user":
				_, err = st.CreateUser(t.Context(), domain.User{Email: "existing@example.test", PasswordHash: "fixture"})
			case "encrypted settings":
				_, err = st.SaveMediaS3Settings(t.Context(), domain.Actor{UserID: "fixture"}, domain.S3Config{
					Enabled: true, Endpoint: "https://storage.example.test", Region: "auto", Bucket: "fixtures",
					AccessKeyID: "fixture-id", SecretAccessKey: "fixture-credential",
				}, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			_, _, err = resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger())
			if err == nil || !strings.Contains(err.Error(), "RELAYMUX_SECRET_KEY") || !strings.Contains(err.Error(), "contains data") {
				t.Fatalf("expected missing-original-key error, got %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, ".relaymux.key")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("non-empty database resulted in key creation: %v", err)
			}
		})
	}
}

func TestM11SecretKeyFileAndExplicitKeyPriority(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "my.key")
	cfg := serverConfig{Env: "production", DBDSN: filepath.Join(dir, "missing.db"), SecretKeyFile: path}
	if err := os.WriteFile(path, []byte("short-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.SecretKey = strings.Repeat("e", 32)
	if key, auto, err := resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger()); err != nil || auto || key != cfg.SecretKey {
		t.Fatalf("explicit key did not take priority: auto=%v, err=%v", auto, err)
	}

	cfg.SecretKey = ""
	if _, _, err := resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger()); err == nil {
		t.Fatal("short key file was accepted")
	}
	fileKey := strings.Repeat("f", 32)
	if err := os.WriteFile(path, []byte(fileKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, auto, err := resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger()); err != nil || !auto || key != fileKey {
		t.Fatalf("explicit file was not read: auto=%v, err=%v", auto, err)
	}

	cfg.SecretKeyFile = ""
	for _, dsn := range []string{":memory:", "file::memory:?cache=shared", "file:virtual?mode=memory"} {
		cfg.DBDSN = dsn
		if _, _, err := resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger()); err == nil {
			t.Fatalf("automatic key allowed for in-memory DSN %q", dsn)
		}
	}
}

func TestM11ConcurrentKeyResolutionReusesOneKey(t *testing.T) {
	dir := t.TempDir()
	cfg := serverConfig{Env: "production", DBDSN: filepath.Join(dir, "relaymux.db")}
	type result struct {
		key  string
		auto bool
		err  error
	}
	start := make(chan struct{})
	results := make(chan result, 4)
	for range 4 {
		go func() {
			<-start
			key, auto, err := resolveSecretKey(t.Context(), cfg, store.DriverSQLite, discardLogger())
			results <- result{key: key, auto: auto, err: err}
		}()
	}
	close(start)
	var key string
	for range 4 {
		r := <-results
		if r.err != nil || !r.auto || len(r.key) != 64 {
			t.Fatalf("concurrent key resolution failed: automatic=%v err=%v", r.auto, r.err)
		}
		if key != "" && key != r.key {
			t.Fatal("concurrent starts received different keys")
		}
		key = r.key
	}
	if files, err := filepath.Glob(filepath.Join(dir, ".relaymux*")); err != nil || len(files) != 1 ||
		filepath.Base(files[0]) != ".relaymux.key" {
		t.Fatalf("unexpected key directory entries: %v %v", files, err)
	}
}
