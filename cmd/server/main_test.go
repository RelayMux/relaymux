package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestServerLifecycleAndBrandSeed(t *testing.T) {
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
