package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func runLedgerRetailPreview(args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet("ledger-retail-preview", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	rate := flags.Int64("rate-ppm", 0, "CNY per USD in millionths")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("ledger-retail-preview expects model JSON on stdin")
	}
	var model domain.Model
	decoder := json.NewDecoder(io.LimitReader(in, 256<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&model) != nil || decoder.Decode(new(any)) != io.EOF {
		return domain.ErrInvalidConfig
	}
	result, err := pricing.PreserveCNYRetail(model, *rate)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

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
