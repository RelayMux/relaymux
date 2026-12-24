package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/api"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/store"
)

func openConfiguredPaymentInbox(ctx context.Context, path string) (*payment.Inbox, func() error, error) {
	st, err := store.OpenPaymentInbox(ctx, path)
	if err != nil {
		return nil, nil, fmt.Errorf("open payment inbox: %w", err)
	}
	inbox, err := payment.NewInbox(st, os.Getenv("RELAYMUX_PAYMENT_INBOX_WEBHOOK_SECRET"), os.Getenv("RELAYMUX_PAYMENT_INBOX_RECEIPT_SECRET"))
	if err != nil {
		st.Close()
		return nil, nil, err
	}
	return inbox, st.Close, nil
}

func runPaymentInbox(ctx context.Context, args []string, logger *slog.Logger, onListening func(string)) error {
	flags := flag.NewFlagSet("payment-inbox", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	addr := flags.String("addr", "127.0.0.1:8081", "payment receiver listen address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected payment-inbox arguments")
	}
	inbox, closeInbox, err := openConfiguredPaymentInbox(ctx, strings.TrimSpace(os.Getenv("RELAYMUX_PAYMENT_INBOX_FILE")))
	if err != nil {
		return err
	}
	defer closeInbox()
	return runLocalHTTP(ctx, *addr, api.PaymentInboxHandler(inbox, logger), onListening)
}

func runLocalHTTP(ctx context.Context, addr string, handler http.Handler, onListening func(string)) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := newHTTPServer(handler)
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()
	if onListening != nil {
		onListening(listener.Addr().String())
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		shutdownErr := srv.Shutdown(shutdown)
		if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
			return errors.Join(shutdownErr, serveErr)
		}
		return shutdownErr
	}
}
