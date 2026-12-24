package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/RelayMux/relaymux/internal/api"
	"github.com/RelayMux/relaymux/internal/domain"
)

func runStatusFallback(ctx context.Context, args []string, onListening func(string)) error {
	flags := flag.NewFlagSet("status-fallback", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", "127.0.0.1:8082", "fallback listen address")
	site := flags.String("site", domain.DefaultBrandHost, "cached brand host")
	if err := flags.Parse(args); err != nil {
		return err
	}
	dir := strings.TrimSpace(os.Getenv("RELAYMUX_STATUS_CACHE_DIR"))
	if flags.NArg() != 0 || dir == "" {
		return errors.New("status-fallback requires RELAYMUX_STATUS_CACHE_DIR")
	}
	return runLocalHTTP(ctx, *addr, api.StatusFallback(dir, domain.NormalizeHost(*site)), onListening)
}
