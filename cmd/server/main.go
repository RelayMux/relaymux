package main

import (
	"context"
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
	"strings"
	"syscall"
	"time"

	"github.com/RelayMux/relaymux/internal/api"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
	webui "github.com/RelayMux/relaymux/web"
)

var version = "0.2.0-m1"

type serverConfig struct {
	Addr            string
	DBDriver        string
	DBDSN           string
	SecretKey       string
	AdminEmail      string
	AdminPassword   string
	BrandSeedJSON   string
	EgressAllowCIDR string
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

	cfg := serverConfig{
		Addr:            envOrDefault("RELAYMUX_ADDR", ":8080"),
		DBDriver:        envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)),
		DBDSN:           envOrDefault("RELAYMUX_DB_DSN", "./relaymux.db"),
		SecretKey:       os.Getenv("RELAYMUX_SECRET_KEY"),
		AdminEmail:      os.Getenv("RELAYMUX_ADMIN_EMAIL"),
		AdminPassword:   os.Getenv("RELAYMUX_ADMIN_PASSWORD"),
		BrandSeedJSON:   os.Getenv("RELAYMUX_BRAND_SEED_JSON"),
		EgressAllowCIDR: os.Getenv("RELAYMUX_EGRESS_ALLOW_CIDRS"),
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
	return cfg, nil
}

func run(ctx context.Context, args []string, logger *slog.Logger, onListening func(addr string)) error {
	cfg, err := parseArgs(args)
	if err != nil {
		return err
	}

	driver, err := store.ParseDriver(cfg.DBDriver)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, store.Config{
		Driver:    driver,
		DSN:       cfg.DBDSN,
		SecretKey: cfg.SecretKey,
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

	var srvOpts []api.Option
	if rawCIDRs := strings.TrimSpace(cfg.EgressAllowCIDR); rawCIDRs != "" {
		var prefixes []netip.Prefix
		for _, part := range strings.Split(rawCIDRs, ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(part))
			if err != nil {
				return fmt.Errorf("parse RELAYMUX_EGRESS_ALLOW_CIDRS %q: %w", part, err)
			}
			prefixes = append(prefixes, p)
		}
		srvOpts = append(srvOpts, api.WithEgressOptions(egress.Options{
			SSRF: egress.SSRFPolicy{AllowedCIDRs: prefixes},
		}))
	}

	handler, err := api.NewServer(st, distFS, version, logger, srvOpts...)
	if err != nil {
		return err
	}
	if handler.AuthService() != nil && cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		if err := handler.AuthService().BootstrapAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
			return fmt.Errorf("bootstrap admin: %w", err)
		}
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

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

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(shutdownCtx)
	case serveErr := <-errCh:
		return serveErr
	}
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
