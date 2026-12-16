package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func openTestServer(t *testing.T, webFS fstest.MapFS) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Config{
		Driver: store.DriverSQLite,
		DSN:    ":memory:",
	})
	if err != nil {
		t.Fatalf("open sqlite memory store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, webFS, "0.1.0-test", nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func TestHealthProbeHealthyAndDegraded(t *testing.T) {
	srv, st := openTestServer(t, fstest.MapFS{})

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", rec.Code)
	}
	var got domain.HealthStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode /health: %v", err)
	}
	if got.Status != "ok" || got.Database != "sqlite" || got.Version != "0.1.0-test" {
		t.Fatalf("unexpected health payload: %+v", got)
	}

	// Closing the DB should make /health fail closed with 503.
	_ = st.Close()
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /health after DB close status = %d, want 503", rec2.Code)
	}
}

func TestHostBasedWhiteLabelInjectionAndXSSProtection(t *testing.T) {
	webFS := fstest.MapFS{
		"index.html": {
			Data: []byte(`<!doctype html><html><head><title>Placeholder</title><meta name="description" content="old" /></head><body><div id="root"></div></body></html>`),
		},
		"assets/app-123.js": {
			Data: []byte(`console.log("ok");`),
		},
		".gitkeep": {
			Data: []byte(``),
		},
	}
	srv, st := openTestServer(t, webFS)

	_, err := st.UpsertBrand(context.Background(), domain.BrandConfig{
		Host:              "northstar.example.test",
		BrandName:         `Northstar </script><img src=x onerror=alert(1)>`,
		Subtitle:          "Inference Hub",
		Description:       "Dedicated multi-model gateway",
		AccentDark:        "#3B82A6",
		AccentLight:       "#1F5A7A",
		DefaultTheme:      domain.ThemeLight,
		APIBaseURL:        "https://api.northstar.example.test/v1",
		CommercialLicense: true,
	})
	if err != nil {
		t.Fatalf("UpsertBrand: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/portal", nil)
	req.Host = "northstar.example.test:443"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /portal status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `--brand-accent:#3B82A6;`) || !strings.Contains(body, `--brand-accent:#1F5A7A;`) {
		t.Fatalf("missing injected brand CSS tokens in HTML: %s", body)
	}
	if !strings.Contains(body, `"hideAttribution":true`) {
		t.Fatalf("expected commercial hideAttribution=true in window.__BRAND__")
	}
	if strings.Contains(body, `</script><img`) {
		t.Fatalf("unescaped script breakout sequence found in HTML: %s", body)
	}
	if rec.Header().Get("X-RelayMux-Brand-Host") != "northstar.example.test" {
		t.Fatalf("X-RelayMux-Brand-Host = %q", rec.Header().Get("X-RelayMux-Brand-Host"))
	}

	// Verify static asset caching and dotfile blocking.
	assetRec := httptest.NewRecorder()
	srv.ServeHTTP(assetRec, httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil))
	if assetRec.Code != http.StatusOK || !strings.Contains(assetRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("static asset response invalid: code=%d cache=%q", assetRec.Code, assetRec.Header().Get("Cache-Control"))
	}

	dotRec := httptest.NewRecorder()
	srv.ServeHTTP(dotRec, httptest.NewRequest(http.MethodGet, "/.gitkeep", nil))
	if dotRec.Code != http.StatusNotFound {
		t.Fatalf("GET /.gitkeep status = %d, want 404", dotRec.Code)
	}

	// Verify missing API route returns JSON 404, never SPA HTML.
	api404 := httptest.NewRecorder()
	srv.ServeHTTP(api404, httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil))
	if api404.Code != http.StatusNotFound || !strings.Contains(api404.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /api/v1/does-not-exist invalid: code=%d ct=%q", api404.Code, api404.Header().Get("Content-Type"))
	}
}

func TestBrandCSSInjectionSanitization(t *testing.T) {
	malicious := domain.BrandConfig{
		Host:        "evil.example.test",
		BrandName:   "Safe Brand",
		AccentDark:  "#000000; } body { display:none }",
		AccentLight: "javascript:alert(1)",
		FaviconURL:  "javascript:alert(1)",
	}
	out, err := RenderBrandedHTML(nil, malicious)
	if err != nil {
		t.Fatalf("RenderBrandedHTML failed: %v", err)
	}
	htmlStr := string(out)
	if strings.Contains(htmlStr, "display:none") || strings.Contains(htmlStr, "javascript:") {
		t.Fatalf("unsafe CSS/URL leaked into HTML: %s", htmlStr)
	}
	if !strings.Contains(htmlStr, "--brand-accent:"+domain.DefaultAccentDark) {
		t.Fatalf("expected fallback accent %s, got %s", domain.DefaultAccentDark, htmlStr)
	}
}

func TestDiscoveryEndpointsReflectHostBrand(t *testing.T) {
	srv, _ := openTestServer(t, fstest.MapFS{})

	llmsRec := httptest.NewRecorder()
	llmsReq := httptest.NewRequest(http.MethodGet, "/llms.txt", nil)
	llmsReq.Host = "gateway.example.test"
	srv.ServeHTTP(llmsRec, llmsReq)
	if llmsRec.Code != http.StatusOK || !strings.Contains(llmsRec.Body.String(), "http://gateway.example.test/v1") {
		t.Fatalf("unexpected /llms.txt response: code=%d body=%s", llmsRec.Code, llmsRec.Body.String())
	}

	oaRec := httptest.NewRecorder()
	srv.ServeHTTP(oaRec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if oaRec.Code != http.StatusOK || !strings.Contains(oaRec.Body.String(), `"openapi":"3.1.0"`) {
		t.Fatalf("unexpected /openapi.json response: code=%d body=%s", oaRec.Code, oaRec.Body.String())
	}
}
