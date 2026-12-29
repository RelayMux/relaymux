package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/RelayMux/relaymux/internal/api"
	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/store"
	webui "github.com/RelayMux/relaymux/web"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

const (
	devFallbackSecretKey = "relaymux-local-dev-secret-key-change-in-production"
	minSecretKeyBytes    = 32
	defaultShutdownSecs  = 15
	maxShutdownSecs      = 120
	healthcheckBodyLimit = 64 << 10
)

type serverConfig struct {
	Addr               string
	DBDriver           string
	DBDSN              string
	SecretKey          string
	SecretKeyFile      string
	SetupToken         string
	AdminEmail         string
	AdminPassword      string
	AdminAPIToken      string
	StorefrontAPIToken string
	BrandSeedJSON      string
	EgressAllowCIDR    string
	TrustedProxyCIDRs  []netip.Prefix
	CORSAllowedOrigins []string
	Env                string
	ComputeEnabled     bool

	ShutdownTimeout        time.Duration
	ShutdownTimeoutClamped bool
	Pool                   poolConfig
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(ctx, os.Args[1:], logger, nil); err != nil {
		logger.Error("relaymux exited with error", "error", err)
		os.Exit(1)
	}
}

func parseArgs(args []string) (serverConfig, error) {
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	envName := strings.ToLower(strings.TrimSpace(os.Getenv("RELAYMUX_ENV")))
	if envName == "" {
		envName = "development"
	}
	shutdownTimeout, shutdownClamped, err := parseShutdownTimeout(os.Getenv("RELAYMUX_SHUTDOWN_TIMEOUT_SEC"))
	if err != nil {
		return serverConfig{}, err
	}
	trustedProxies, err := auth.ParseTrustedProxyCIDRs(os.Getenv("RELAYMUX_TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return serverConfig{}, fmt.Errorf("parse RELAYMUX_TRUSTED_PROXY_CIDRS: %w", err)
	}
	corsOrigins, err := domain.ParseCORSAllowedOriginsEnv(os.Getenv("RELAYMUX_CORS_ALLOWED_ORIGINS"))
	if err != nil {
		return serverConfig{}, fmt.Errorf("parse RELAYMUX_CORS_ALLOWED_ORIGINS: %w", err)
	}
	poolCfg, err := parsePoolConfigFromEnv()
	if err != nil {
		return serverConfig{}, err
	}

	cfg := serverConfig{
		Addr:               envOrDefault("RELAYMUX_ADDR", ":8080"),
		DBDriver:           envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)),
		DBDSN:              envOrDefault("RELAYMUX_DB_DSN", "./relaymux.db"),
		SecretKey:          os.Getenv("RELAYMUX_SECRET_KEY"),
		SecretKeyFile:      strings.TrimSpace(os.Getenv("RELAYMUX_SECRET_KEY_FILE")),
		SetupToken:         os.Getenv("RELAYMUX_SETUP_TOKEN"),
		AdminEmail:         os.Getenv("RELAYMUX_ADMIN_EMAIL"),
		AdminPassword:      os.Getenv("RELAYMUX_ADMIN_PASSWORD"),
		AdminAPIToken:      strings.TrimSpace(os.Getenv("RELAYMUX_ADMIN_API_TOKEN")),
		StorefrontAPIToken: strings.TrimSpace(os.Getenv("RELAYMUX_STOREFRONT_API_TOKEN")),
		BrandSeedJSON:      os.Getenv("RELAYMUX_BRAND_SEED_JSON"),
		EgressAllowCIDR:    os.Getenv("RELAYMUX_EGRESS_ALLOW_CIDRS"),
		TrustedProxyCIDRs:  trustedProxies,
		CORSAllowedOrigins: corsOrigins,
		Env:                envName,
		ComputeEnabled:     strings.EqualFold(strings.TrimSpace(os.Getenv("RELAYMUX_COMPUTE_ENABLED")), "true") || strings.TrimSpace(os.Getenv("RELAYMUX_COMPUTE_ENABLED")) == "1",

		ShutdownTimeout:        shutdownTimeout,
		ShutdownTimeoutClamped: shutdownClamped,
		Pool:                   poolCfg,
	}

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.Addr, "addr", cfg.Addr, "HTTP listen address")
	fs.StringVar(&cfg.DBDriver, "db-driver", cfg.DBDriver, "Database driver: sqlite or postgres")
	fs.StringVar(&cfg.DBDSN, "db-dsn", cfg.DBDSN, "Database DSN or SQLite file path")
	fs.StringVar(&cfg.BrandSeedJSON, "brand-seed", cfg.BrandSeedJSON, "Optional JSON array of BrandConfig records to upsert on boot")

	if err := fs.Parse(args); err != nil {
		return serverConfig{}, err
	}
	if fs.NArg() > 0 {
		return serverConfig{}, fmt.Errorf("unexpected positional arguments for serve: %s", strings.Join(fs.Args(), " "))
	}
	return cfg, nil
}

func parseShutdownTimeout(raw string) (time.Duration, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Duration(defaultShutdownSecs) * time.Second, false, nil
	}
	secs, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, false, fmt.Errorf("invalid RELAYMUX_SHUTDOWN_TIMEOUT_SEC %q: %w", trimmed, err)
	}
	if secs <= 0 {
		return 0, false, fmt.Errorf("invalid RELAYMUX_SHUTDOWN_TIMEOUT_SEC %q: must be positive", trimmed)
	}
	if secs > maxShutdownSecs {
		return time.Duration(maxShutdownSecs) * time.Second, true, nil
	}
	return time.Duration(secs) * time.Second, false, nil
}

func validateEnvConfig(cfg serverConfig, logger *slog.Logger) error {
	if cfg.AdminAPIToken != "" && len(cfg.AdminAPIToken) < minSecretKeyBytes {
		return fmt.Errorf("RELAYMUX_ADMIN_API_TOKEN must be at least %d bytes when configured (got %d)", minSecretKeyBytes, len(cfg.AdminAPIToken))
	}
	if cfg.StorefrontAPIToken != "" && len(cfg.StorefrontAPIToken) < minSecretKeyBytes {
		return fmt.Errorf("RELAYMUX_STOREFRONT_API_TOKEN must be at least %d bytes when configured (got %d)", minSecretKeyBytes, len(cfg.StorefrontAPIToken))
	}
	if cfg.AdminAPIToken != "" && cfg.StorefrontAPIToken != "" &&
		subtle.ConstantTimeCompare([]byte(cfg.AdminAPIToken), []byte(cfg.StorefrontAPIToken)) == 1 {
		return errors.New("RELAYMUX_STOREFRONT_API_TOKEN must be distinct from RELAYMUX_ADMIN_API_TOKEN")
	}
	switch cfg.Env {
	case "development", "production":
	default:
		return fmt.Errorf("invalid RELAYMUX_ENV %q: must be \"development\" or \"production\"", cfg.Env)
	}

	trimmed := strings.TrimSpace(cfg.SecretKey)
	if cfg.Env == "production" {
		switch {
		case trimmed == "":
			return errors.New("RELAYMUX_SECRET_KEY is required in production")
		case len(trimmed) < minSecretKeyBytes:
			return fmt.Errorf("RELAYMUX_SECRET_KEY must be at least %d bytes in production (got %d)", minSecretKeyBytes, len(trimmed))
		case trimmed == devFallbackSecretKey:
			return errors.New("RELAYMUX_SECRET_KEY must not use the insecure local development fallback key in production")
		}
		return nil
	}

	if trimmed == "" {
		logger.Warn("RELAYMUX_SECRET_KEY is not set; falling back to insecure local development key — set a >= 32-byte RELAYMUX_SECRET_KEY for production", "env", cfg.Env)
	} else if len(trimmed) < minSecretKeyBytes {
		logger.Warn("RELAYMUX_SECRET_KEY is shorter than 32 bytes; use a >= 32-byte secret in production", "env", cfg.Env)
	}
	return nil
}

func run(ctx context.Context, args []string, logger *slog.Logger, onListening func(addr string)) error {
	return runWithIO(ctx, args, os.Stdout, logger, onListening)
}

func runWithIO(ctx context.Context, args []string, stdout io.Writer, logger *slog.Logger, onListening func(addr string)) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || args[0] == "serve" {
		return runServe(ctx, args, logger, onListening)
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:], stdout)
	case "compute-artifact-digests":
		return json.NewEncoder(stdout).Encode(compute.ModalArtifactDigests())
	case "launcher-handshake":
		if len(args) != 1 {
			return errors.New("launcher-handshake takes no arguments")
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		driver := compute.NewModalDriver(compute.ModalDriverConfig{SocketPath: os.Getenv("RELAYMUX_COMPUTE_LAUNCHER_SOCKET")})
		readiness, err := driver.LauncherHandshake(ctx, version)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(readiness)
	case "healthcheck":
		return runHealthcheck(ctx, args[1:])
	case "payment-inbox":
		return runPaymentInbox(ctx, args[1:], logger, onListening)
	case "status-fallback":
		return runStatusFallback(ctx, args[1:], onListening)
	case "ledger-rehearsal":
		return runLedgerRehearsal(ctx, args[1:], stdout)
	case "ledger-preflight":
		return runLedgerPreflight(ctx, args[1:], stdout)
	case "ledger-retail-preview":
		return runLedgerRetailPreview(args[1:], os.Stdin, stdout)
	case "ledger-maintenance":
		return runLedgerMaintenance(ctx, args[1:], stdout)
	case "ledger-manifest":
		return runLedgerManifest(ctx, args[1:], stdout)
	case "ledger-cutover":
		return runLedgerCutover(ctx, args[1:], stdout)
	case "ledger-verify":
		return runLedgerVerify(ctx, args[1:], stdout)
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}

func runServe(ctx context.Context, args []string, logger *slog.Logger, onListening func(addr string)) error {
	cfg, err := parseArgs(args)
	if err != nil {
		return err
	}
	if cfg.ShutdownTimeoutClamped {
		logger.Warn("RELAYMUX_SHUTDOWN_TIMEOUT_SEC exceeds maximum; clamping shutdown timeout", "timeout", cfg.ShutdownTimeout.String())
	}

	driver, err := store.ParseDriver(cfg.DBDriver)
	if err != nil {
		return err
	}
	secretKey, secretKeyAutoGenerated, err := resolveSecretKey(ctx, cfg, driver, logger)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.Config{
		Driver:          driver,
		DSN:             cfg.DBDSN,
		SecretKey:       secretKey,
		MaxOpenConns:    cfg.Pool.DBMaxOpenConns,
		MaxIdleConns:    cfg.Pool.DBMaxIdleConns,
		ConnMaxLifetime: cfg.Pool.DBConnMaxLifetime,
	})
	if err != nil {
		return fmt.Errorf("init store: %w", err)
	}
	defer func() { _ = st.Close() }()

	if err := seedBrands(ctx, st, cfg.BrandSeedJSON); err != nil {
		return err
	}

	distFS, err := webui.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded web assets: %w", err)
	}

	srvOpts := []api.Option{
		api.WithTrustedProxyCIDRs(cfg.TrustedProxyCIDRs),
		api.WithCORSAllowedOrigins(cfg.CORSAllowedOrigins),
		api.WithSetupToken(cfg.SetupToken),
		api.WithSecretKeyAutoGenerated(secretKeyAutoGenerated),
		api.WithAdminAPIToken(cfg.AdminAPIToken),
		api.WithStorefrontAPIToken(cfg.StorefrontAPIToken),
		api.WithStatusCache(strings.TrimSpace(os.Getenv("RELAYMUX_STATUS_CACHE_DIR"))),
	}
	if path := strings.TrimSpace(os.Getenv("RELAYMUX_PAYMENT_INBOX_FILE")); path != "" {
		inbox, closeInbox, err := openConfiguredPaymentInbox(ctx, path)
		if err != nil {
			return err
		}
		defer closeInbox()
		srvOpts = append(srvOpts, api.WithPaymentInbox(inbox))
	}
	var prefixes []netip.Prefix
	if rawCIDRs := strings.TrimSpace(cfg.EgressAllowCIDR); rawCIDRs != "" {
		for _, part := range strings.Split(rawCIDRs, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(part))
			if err != nil {
				return fmt.Errorf("parse RELAYMUX_EGRESS_ALLOW_CIDRS %q: %w", part, err)
			}
			prefixes = append(prefixes, p)
		}
	}
	srvOpts = append(srvOpts, api.WithEgressOptions(egress.Options{
		SSRF:                egress.SSRFPolicy{AllowedCIDRs: prefixes},
		MaxIdleConns:        cfg.Pool.EgressMaxIdleConns,
		MaxIdleConnsPerHost: cfg.Pool.EgressMaxIdlePerHost,
		MaxPooledProxies:    cfg.Pool.EgressMaxPooledProxy,
	}))
	updateCfg := ops.UpdateConfigFromEnv(version, commit)
	updateCfg.AllowLoopbackHTTP = ops.AllowLoopbackUpdateBase(updateCfg.APIBase, prefixes)
	srvOpts = append(srvOpts, api.WithUpdateConfig(updateCfg))
	if cfg.ComputeEnabled {
		portable, err := compute.WithPortableProfiles(os.Getenv("RELAYMUX_PORTABLE_PROFILES"))
		if err != nil {
			return fmt.Errorf("invalid reviewed portable profiles: %w", err)
		}
		assets, err := compute.WithCheckpoints(os.Getenv("RELAYMUX_COMFY_CHECKPOINTS"))
		if err != nil {
			return fmt.Errorf("invalid reviewed checkpoint manifest: %w", err)
		}
		rp := compute.NewRunpodDriver()
		if lifetime := os.Getenv("RELAYMUX_POD_LIFETIME"); lifetime != "" {
			rp.PodLifetime, err = time.ParseDuration(lifetime)
			if err != nil || rp.PodLifetime < time.Minute {
				return fmt.Errorf("invalid RELAYMUX_POD_LIFETIME")
			}
		}
		srvOpts = append(srvOpts, api.WithComputeOptions(
			compute.WithEnabled(true),
			compute.WithPreparedDir(os.Getenv("RELAYMUX_PREPARED_DIR")),
			compute.WithWorkerImages(os.Getenv("RELAYMUX_COMFY_IMAGE"), os.Getenv("RELAYMUX_VLLM_IMAGE")),
			assets, portable, compute.WithDrivers(rp, compute.NewModalDriver(compute.ModalDriverConfig{
				SocketPath:       os.Getenv("RELAYMUX_COMPUTE_LAUNCHER_SOCKET"),
				EgressIPProbeURL: os.Getenv("RELAYMUX_COMPUTE_EGRESS_IP_PROBE_URL"),
			})),
		))
	}

	handler, err := api.NewServer(st, distFS, version, logger, srvOpts...)
	if err != nil {
		return err
	}
	if err := bootstrapConfiguredAdmin(ctx, st, cfg); err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}

	httpSrv := newHTTPServer(handler)

	if onListening != nil {
		onListening(ln.Addr().String())
	}
	logger.Info("relaymux server listening", "addr", ln.Addr().String(), "driver", st.Driver(), "version", version)

	workersCtx, stopWorkers := context.WithCancel(ctx)
	workersDone := make(chan struct{})
	go func() { defer close(workersDone); handler.RunCommerceWorkers(workersCtx) }()
	defer func() { stopWorkers(); <-workersDone }()
	errCh := make(chan error, 1)
	go func() {
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()
	if os.Getenv("INVOCATION_ID") != "" || os.Getenv("RELAYMUX_ALLOW_SELF_UPDATE") == "1" {
		if err := runHealthcheck(ctx, []string{"--url", defaultHealthcheckURL(ln.Addr().String()), "--timeout", "3s"}); err == nil {
			if err := ops.ClearUpgradePendingMarker(version); err != nil {
				logger.Warn("could not record upgrade readiness", "error", err)
			}
		}
	}

	select {
	case <-ctx.Done():
		logger.Info("relaymux shutting down gracefully", "timeout", cfg.ShutdownTimeout.String())
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	case serveErr := <-errCh:
		return serveErr
	}
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Keep WriteTimeout at 0 so long-lived SSE streams are never severed.
		WriteTimeout: 0,
		IdleTimeout:  60 * time.Second,
	}
}

func runVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments for version: %s", strings.Join(fs.Args(), " "))
	}
	if stdout == nil {
		stdout = os.Stdout
	}
	_, err := fmt.Fprintf(stdout, "relaymux %s (commit=%s build_time=%s)\n", version, commit, buildTime)
	return err
}

func defaultHealthcheckURL(envAddr string) string {
	const fallback = "http://127.0.0.1:8080/health"
	trimmed := strings.TrimSpace(envAddr)
	if trimmed == "" {
		return fallback
	}
	host, port, err := net.SplitHostPort(trimmed)
	if err != nil || port == "" {
		return fallback
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/health"
}

func runHealthcheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	urlStr := fs.String("url", defaultHealthcheckURL(os.Getenv("RELAYMUX_ADDR")), "Health endpoint URL")
	expected := fs.String("expect-version", "", "Required gateway release version")
	timeout := fs.Duration("timeout", 5*time.Second, "HTTP probe timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected positional arguments for healthcheck: %s", strings.Join(fs.Args(), " "))
	}
	if *timeout <= 0 {
		return fmt.Errorf("invalid --timeout %s: must be positive", timeout.String())
	}

	client := &http.Client{
		Timeout:   *timeout,
		Transport: &http.Transport{Proxy: nil},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *urlStr, nil)
	if err != nil {
		return fmt.Errorf("build healthcheck request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck %s failed: %w", *urlStr, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck %s returned HTTP %d (expected 200)", *urlStr, resp.StatusCode)
	}
	var payload struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, healthcheckBodyLimit)).Decode(&payload); err != nil {
		return fmt.Errorf("decode healthcheck response from %s: %w", *urlStr, err)
	}
	if !strings.EqualFold(payload.Status, "ok") {
		return fmt.Errorf("healthcheck %s reported status %q (expected \"ok\")", *urlStr, payload.Status)
	}
	if *expected != "" && strings.TrimPrefix(payload.Version, "v") != strings.TrimPrefix(*expected, "v") {
		return errors.New("gateway health reported a different release version")
	}
	return nil
}

func seedBrands(ctx context.Context, st *store.Store, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var brands []domain.BrandConfig
	if err := json.Unmarshal([]byte(trimmed), &brands); err != nil {
		return fmt.Errorf("parse brand seed json: %w", err)
	}
	for _, b := range brands {
		if _, err := st.UpsertBrand(ctx, b); err != nil {
			return fmt.Errorf("seed brand %q: %w", b.Host, err)
		}
	}
	return nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
