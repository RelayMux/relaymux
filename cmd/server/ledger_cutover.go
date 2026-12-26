package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

const ledgerCLITimeout = 5 * time.Minute

type ledgerMaintenanceResponse struct {
	Maintenance store.LedgerMaintenance `json:"maintenance"`
	Currency    store.LedgerCurrency    `json:"currency"`
}

type ledgerMaintenanceTransitionResponse struct {
	Previous store.LedgerMaintenance `json:"previous"`
	Current  store.LedgerMaintenance `json:"current"`
	Currency store.LedgerCurrency    `json:"currency"`
}

type ledgerVerifyResponse struct {
	Mode     string              `json:"mode"`
	Released bool                `json:"released"`
	Report   store.CutoverReport `json:"report"`
}

func openExistingLedgerStore(ctx context.Context, driverStr, dsnStr string) (*store.Store, error) {
	driver, err := store.ParseDriver(driverStr)
	if err != nil {
		return nil, err
	}
	if driver != store.DriverSQLite && driver != store.DriverPostgres {
		return nil, fmt.Errorf("%w: unsupported ledger driver %q", domain.ErrUnsupportedDriver, driver)
	}
	dsn := strings.TrimSpace(dsnStr)
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("RELAYMUX_DB_DSN"))
	}
	if dsn == "" {
		return nil, fmt.Errorf("%w: explicit --db-dsn or RELAYMUX_DB_DSN is required", domain.ErrInvalidConfig)
	}
	if driver == store.DriverSQLite {
		filePath, err := existingSQLitePath(dsn)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(filePath)
		if err != nil {
			return nil, fmt.Errorf("existing sqlite database %q is required: %w", filePath, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: sqlite database path %q must be a regular file", domain.ErrInvalidConfig, filePath)
		}
	} else if _, _, err := store.ValidateConfig(store.Config{Driver: driver, DSN: dsn}); err != nil {
		return nil, err
	}
	return store.Open(ctx, store.Config{
		Driver:    driver,
		DSN:       dsn,
		SecretKey: os.Getenv("RELAYMUX_SECRET_KEY"),
	})
}

func existingSQLitePath(dsn string) (string, error) {
	if strings.EqualFold(dsn, ":memory:") {
		return "", fmt.Errorf("%w: in-memory sqlite database is not allowed for ledger cutover commands", domain.ErrInvalidConfig)
	}
	filePath := dsn
	if strings.HasPrefix(strings.ToLower(dsn), "file:") {
		uri, err := url.Parse(dsn)
		if err != nil {
			return "", fmt.Errorf("%w: invalid sqlite file URI: %v", domain.ErrInvalidConfig, err)
		}
		if strings.EqualFold(uri.Query().Get("mode"), "memory") {
			return "", fmt.Errorf("%w: in-memory sqlite database is not allowed for ledger cutover commands", domain.ErrInvalidConfig)
		}
		filePath = uri.Path
		if uri.Opaque != "" {
			filePath, err = url.PathUnescape(uri.Opaque)
			if err != nil {
				return "", fmt.Errorf("%w: invalid sqlite file URI path: %v", domain.ErrInvalidConfig, err)
			}
		}
	} else if idx := strings.IndexByte(filePath, '?'); idx >= 0 {
		query, err := url.ParseQuery(filePath[idx+1:])
		if err == nil && strings.EqualFold(query.Get("mode"), "memory") {
			return "", fmt.Errorf("%w: in-memory sqlite database is not allowed for ledger cutover commands", domain.ErrInvalidConfig)
		}
		filePath = filePath[:idx]
	}
	if filePath == "" || strings.EqualFold(filePath, ":memory:") {
		return "", fmt.Errorf("%w: sqlite database file path is required", domain.ErrInvalidConfig)
	}
	// Strip leading slash on Windows drive-letter URIs such as file:///C:/path/db.
	if len(filePath) >= 3 && filePath[0] == '/' && filepath.VolumeName(filePath[1:]) != "" {
		filePath = filePath[1:]
	}
	return filepath.FromSlash(filePath), nil
}

func validateLedgerToken(name, value string) error {
	if value == "" || strings.TrimSpace(value) != value || len(value) > 128 {
		return fmt.Errorf("%w: --%s must be non-empty, without leading/trailing whitespace, and <= 128 bytes", domain.ErrInvalidConfig, name)
	}
	return nil
}

func validateLedgerRate(ratePPM int64, rateSource string) error {
	if ratePPM < domain.FXMinPPM || ratePPM > domain.FXMaxPPM {
		return fmt.Errorf("%w: --rate-ppm must be between %d and %d", domain.ErrInvalidConfig, domain.FXMinPPM, domain.FXMaxPPM)
	}
	return validateLedgerToken("rate-source", rateSource)
}

func writeIndentedJSON(out io.Writer, value any) error {
	if out == nil {
		out = os.Stdout
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func runLedgerMaintenance(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ledger-maintenance", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	driver := fs.String("db-driver", envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)), "Database driver: sqlite or postgres")
	dsn := fs.String("db-dsn", "", "Database DSN or existing SQLite file path (falls back to RELAYMUX_DB_DSN)")
	to := fs.String("to", "", "Target maintenance state: draining, frozen, or normal (omit for read-only query)")
	batchID := fs.String("batch-id", "", "Explicit cutover batch ID (required with --to)")
	operator := fs.String("operator", "", "Operator actor ID for audit log (required with --to)")
	ip := fs.String("ip", "cli", "Operator IP metadata for audit log")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments for ledger-maintenance: %s", strings.Join(fs.Args(), " "))
	}

	target := strings.TrimSpace(*to)
	if target == "" {
		if *batchID != "" || *operator != "" {
			return fmt.Errorf("%w: --batch-id and --operator require --to", domain.ErrInvalidConfig)
		}
	} else {
		switch target {
		case "draining", "frozen", "normal":
		default:
			return fmt.Errorf("%w: --to must be draining, frozen, or normal", domain.ErrInvalidConfig)
		}
		if err := validateLedgerToken("batch-id", *batchID); err != nil {
			return err
		}
		if err := validateLedgerToken("operator", *operator); err != nil {
			return err
		}
		if strings.TrimSpace(*ip) == "" {
			*ip = "cli"
		}
	}

	ctx, cancel := context.WithTimeout(ctx, ledgerCLITimeout)
	defer cancel()
	st, err := openExistingLedgerStore(ctx, *driver, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	if target == "" {
		state, err := st.LedgerMaintenance(ctx)
		if err != nil {
			return err
		}
		currency, err := st.LedgerCurrency(ctx)
		if err != nil {
			return err
		}
		return writeIndentedJSON(out, ledgerMaintenanceResponse{
			Maintenance: state,
			Currency:    currency,
		})
	}

	prev, err := st.LedgerMaintenance(ctx)
	if err != nil {
		return err
	}
	if prev.Mode == "verifying" {
		return fmt.Errorf("%w: verifying ledger must be released via ledger-verify --release", domain.ErrLedgerMaintenance)
	}
	actor := domain.Actor{UserID: *operator, IP: strings.TrimSpace(*ip)}
	if err := st.SetLedgerMaintenance(ctx, actor, prev, target, *batchID); err != nil {
		return err
	}
	curr, err := st.LedgerMaintenance(ctx)
	if err != nil {
		return err
	}
	currency, err := st.LedgerCurrency(ctx)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, ledgerMaintenanceTransitionResponse{
		Previous: prev,
		Current:  curr,
		Currency: currency,
	})
}

func runLedgerManifest(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ledger-manifest", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	driver := fs.String("db-driver", envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)), "Database driver: sqlite or postgres")
	dsn := fs.String("db-dsn", "", "Database DSN or existing SQLite file path (falls back to RELAYMUX_DB_DSN)")
	ratePPM := fs.Int64("rate-ppm", 0, "Approved CNY per USD exchange rate in millionths")
	rateSource := fs.String("rate-source", "", "Evidence/source identifier for --rate-ppm")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments for ledger-manifest: %s", strings.Join(fs.Args(), " "))
	}
	if err := validateLedgerRate(*ratePPM, *rateSource); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, ledgerCLITimeout)
	defer cancel()
	st, err := openExistingLedgerStore(ctx, *driver, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	manifest, err := st.FrozenLedgerManifest(ctx, *ratePPM, *rateSource)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, manifest)
}

func runLedgerCutover(ctx context.Context, args []string, out io.Writer) error {
	return runLedgerCutoverWithConverter(ctx, args, out, pricing.ConvertLedgerRetail)
}

func runLedgerCutoverWithConverter(ctx context.Context, args []string, out io.Writer, convert store.RetailConverter) error {
	fs := flag.NewFlagSet("ledger-cutover", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	driver := fs.String("db-driver", envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)), "Database driver: sqlite or postgres")
	dsn := fs.String("db-dsn", "", "Database DSN or existing SQLite file path (falls back to RELAYMUX_DB_DSN)")
	batchID := fs.String("batch-id", "", "Explicit cutover batch ID matching frozen maintenance state")
	sourceDigest := fs.String("source-digest", "", "64-hex SHA-256 source digest from ledger-manifest")
	ratePPM := fs.Int64("rate-ppm", 0, "Approved CNY per USD exchange rate in millionths")
	rateSource := fs.String("rate-source", "", "Evidence/source identifier for --rate-ppm")
	rateAtStr := fs.String("rate-at", "", "RFC3339 timestamp of the approved exchange rate")
	operator := fs.String("operator", "", "Operator actor ID")
	reviewer := fs.String("reviewer", "", "Independent reviewer actor ID (must differ from --operator)")
	backupID := fs.String("backup-id", "", "Verified pre-cutover backup identifier/checksum")
	allowTinyBudgets := fs.Bool("allow-tiny-budgets", false, "Allow positive key-budget remainders below one USD micro-unit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments for ledger-cutover: %s", strings.Join(fs.Args(), " "))
	}
	if convert == nil {
		return errors.New("retail converter is required")
	}

	for name, value := range map[string]string{
		"batch-id":    *batchID,
		"rate-source": *rateSource,
		"operator":    *operator,
		"reviewer":    *reviewer,
		"backup-id":   *backupID,
	} {
		if err := validateLedgerToken(name, value); err != nil {
			return err
		}
	}
	if *operator == *reviewer {
		return fmt.Errorf("%w: --reviewer must differ from --operator", domain.ErrInvalidConfig)
	}
	if len(*sourceDigest) != 64 {
		return fmt.Errorf("%w: --source-digest must be a 64-character hex SHA-256 digest", domain.ErrInvalidConfig)
	}
	if _, err := hex.DecodeString(*sourceDigest); err != nil {
		return fmt.Errorf("%w: --source-digest must be valid hexadecimal", domain.ErrInvalidConfig)
	}
	if err := validateLedgerRate(*ratePPM, *rateSource); err != nil {
		return err
	}
	rateAt, err := time.Parse(time.RFC3339Nano, *rateAtStr)
	if err != nil {
		return fmt.Errorf("%w: --rate-at must be strict RFC3339 timestamp: %v", domain.ErrInvalidConfig, err)
	}
	if rateAt.IsZero() || rateAt.After(time.Now()) {
		return fmt.Errorf("%w: --rate-at must be a non-zero timestamp not in the future", domain.ErrInvalidConfig)
	}

	ctx, cancel := context.WithTimeout(ctx, ledgerCLITimeout)
	defer cancel()
	st, err := openExistingLedgerStore(ctx, *driver, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	approval := store.CutoverApproval{
		BatchID:          *batchID,
		SourceDigest:     *sourceDigest,
		RatePPM:          *ratePPM,
		RateSource:       *rateSource,
		RateAt:           rateAt.UTC(),
		Operator:         *operator,
		Reviewer:         *reviewer,
		BackupID:         *backupID,
		AllowTinyBudgets: *allowTinyBudgets,
	}
	report, err := st.ApplyLedgerCutover(ctx, approval, convert)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, report)
}

func runLedgerVerify(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("ledger-verify", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	driver := fs.String("db-driver", envOrDefault("RELAYMUX_DB_DRIVER", string(store.DriverSQLite)), "Database driver: sqlite or postgres")
	dsn := fs.String("db-dsn", "", "Database DSN or existing SQLite file path (falls back to RELAYMUX_DB_DSN)")
	batchID := fs.String("batch-id", "", "Cutover batch ID to verify")
	release := fs.Bool("release", false, "Release verified ledger back to normal mode (requires --reviewer)")
	reviewer := fs.String("reviewer", "", "Independent reviewer matching cutover approval (required with --release)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments for ledger-verify: %s", strings.Join(fs.Args(), " "))
	}
	if err := validateLedgerToken("batch-id", *batchID); err != nil {
		return err
	}
	if !*release && *reviewer != "" {
		return fmt.Errorf("%w: --reviewer is only allowed with --release=true", domain.ErrInvalidConfig)
	}
	if *release {
		if err := validateLedgerToken("reviewer", *reviewer); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, ledgerCLITimeout)
	defer cancel()
	st, err := openExistingLedgerStore(ctx, *driver, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	var report store.CutoverReport
	if *release {
		report, err = st.ReleaseVerifiedLedger(ctx, *batchID, *reviewer)
	} else {
		report, err = st.VerifyLedgerCutover(ctx, *batchID)
	}
	if err != nil {
		return err
	}
	state, err := st.LedgerMaintenance(ctx)
	if err != nil {
		return err
	}
	return writeIndentedJSON(out, ledgerVerifyResponse{
		Mode:     state.Mode,
		Released: *release,
		Report:   report,
	})
}
