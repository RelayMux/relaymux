package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"time"

	"github.com/RelayMux/relaymux/internal/store"
)

func runLedgerPreflight(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("ledger-preflight", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	driver := flags.String("db-driver", "sqlite", "database driver")
	rate := flags.Int64("rate-ppm", 0, "CNY per USD in millionths")
	source := flags.String("rate-source", "", "evidence for the proposed conversion rate")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || os.Getenv("RELAYMUX_PREFLIGHT_DSN") == "" {
		return errors.New("ledger-preflight requires RELAYMUX_PREFLIGHT_DSN and explicit rate inputs")
	}
	read, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	report, err := store.ReadLedgerPreflight(read, store.Driver(*driver), os.Getenv("RELAYMUX_PREFLIGHT_DSN"), *rate, *source)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
