package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18StatusFallbackWithStoppedOrigin(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "snapshots")
	t.Setenv("RELAYMUX_ENV", "development")
	t.Setenv("RELAYMUX_STATUS_CACHE_DIR", cache)
	t.Setenv("RELAYMUX_PAYMENT_INBOX_FILE", "")
	t.Setenv("RELAYMUX_COMPUTE_ENABLED", "")
	t.Setenv("RELAYMUX_BRAND_SEED_JSON", "")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	addr, done := startTestServer(t, ctx, []string{"serve", "--addr", "127.0.0.1:0", "--db-driver", "sqlite",
		"--db-dsn", filepath.Join(dir, "fixture.sqlite")}, discardLogger())
	before := domain.StatusSnapshot{}
	until := time.Now().Add(8 * time.Second)
	for time.Now().Before(until) {
		before = readStatusOnTestServer(t, addr)
		if before.CheckedAt != 0 {
			if files, _ := os.ReadDir(cache); len(files) != 0 && strings.HasSuffix(files[0].Name(), ".json") {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if before.CheckedAt == 0 || len(before.Components) == 0 || len(before.Components[0].Buckets) != 56 {
		t.Fatalf("origin did not generate a full status snapshot: %+v", before)
	}
	stop()
	waitForServerExit(t, done)
	ctx, stopFallback := context.WithCancel(t.Context())
	defer stopFallback()
	fallback, done := startTestServer(t, ctx, []string{"status-fallback", "--addr", "127.0.0.1:0"}, discardLogger())
	after := readStatusOnTestServer(t, fallback)
	if !after.Stale || after.Summary != domain.StatusUnknown || after.CheckedAt != before.CheckedAt {
		t.Fatalf("fallback did not retain the last trusted snapshot: %+v", after)
	}
	stopFallback()
	waitForServerExit(t, done)
}

func readStatusOnTestServer(t *testing.T, address string) domain.StatusSnapshot {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + address + "/api/v1/public/status/v1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var snap domain.StatusSnapshot
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&snap) != nil {
		t.Fatalf("unexpected status HTTP response: %d", resp.StatusCode)
	}
	return snap
}

func TestM18PaymentInboxHTTPWithoutLedger(t *testing.T) {
	dir := t.TempDir()
	secret := rand.Text()
	t.Setenv("RELAYMUX_PAYMENT_INBOX_FILE", filepath.Join(dir, "inbox.sqlite"))
	t.Setenv("RELAYMUX_PAYMENT_INBOX_WEBHOOK_SECRET", secret)
	t.Setenv("RELAYMUX_PAYMENT_INBOX_RECEIPT_SECRET", rand.Text()+rand.Text())
	for tries := range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		addr, done := startTestServer(t, ctx, []string{"payment-inbox", "--addr", "127.0.0.1:0"}, discardLogger())
		const raw = `{"event_id":"m18-fixture","order_id":"legacy-fixture","status":"paid","amount_micro":72000000,"currency":"CNY"}`
		now := strconv.FormatInt(time.Now().Unix(), 10)
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/api/v1/payments/paymux/webhook", strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set(payment.HeaderEventID, "m18-fixture")
		request.Header.Set(payment.HeaderTimestamp, now)
		request.Header.Set(payment.HeaderSignature, payment.SignPayload(secret, now, []byte(raw)))
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		var result store.WebhookResult
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || result.Status != "received" || result.Duplicate != (tries > 0) {
			t.Fatalf("payment inbox HTTP result %+v, status %d, %v", result, resp.StatusCode, err)
		}
		cancel()
		waitForServerExit(t, done)
	}
}
