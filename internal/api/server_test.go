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
	const namedHostStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#3B82A6;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#1F5A7A;--primary-fg:#FCFCFE;}</style>`
	if !strings.Contains(body, namedHostStyle) {
		t.Fatalf("missing injected semantic primary style in HTML: %s", body)
	}
	headEnd := strings.Index(body, "</head>")
	if headEnd < 0 || strings.Index(body, namedHostStyle) > headEnd {
		t.Fatalf("brand style must be injected in head before first paint")
	}
	if strings.Contains(body, "--brand-accent") {
		t.Fatalf("legacy --brand-accent style leaked into HTML: %s", body)
	}
	if !strings.Contains(body, `"accentDark":"#3B82A6"`) || !strings.Contains(body, `"accentLight":"#1F5A7A"`) {
		t.Fatalf("expected custom accents preserved in window.__BRAND__")
	}
	if !strings.Contains(body, `<script id="relaymux-brand-bootstrap">`) {
		t.Fatalf("missing pre-paint brand theme bootstrap")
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
	if strings.Contains(htmlStr, "--brand-accent") {
		t.Fatalf("legacy --brand-accent style leaked into HTML: %s", htmlStr)
	}
	for _, want := range []string{
		`<style id="brand-tokens">`,
		`html[data-theme="dark"]{--primary:#C8FF00;--primary-fg:#03080A;}`,
		`html[data-theme="light"]{--primary:#7624F4;--primary-fg:#FCFCFE;}`,
		`"accentDark":"#C8FF00"`,
		`"accentLight":"#7624F4"`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Fatalf("expected sanitized fallback %q in HTML: %s", want, htmlStr)
		}
	}
}

func TestFallbackBrandNormalizationForPersistedLegacyDefault(t *testing.T) {
	srv, st := openTestServer(t, fstest.MapFS{})
	ctx := context.Background()

	// Simulate an existing database whose untouched 0001_init migration seeded
	// the default row with the former RelayMux blues.
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE brand_configs SET accent_dark = '#4C86C6', accent_light = '#2E64A4' WHERE host = 'default'`); err != nil {
		t.Fatalf("seed legacy default accents: %v", err)
	}

	brandReq := httptest.NewRequest(http.MethodGet, "/api/v1/brand", nil)
	brandReq.Host = "unconfigured.example.test:8080"
	brandRec := httptest.NewRecorder()
	srv.ServeHTTP(brandRec, brandReq)
	if brandRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/brand status = %d, want 200", brandRec.Code)
	}
	var got domain.BrandConfig
	if err := json.Unmarshal(brandRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode /api/v1/brand: %v", err)
	}
	if got.Host != domain.DefaultBrandHost || got.AccentDark != domain.DefaultAccentDark || got.AccentLight != domain.DefaultAccentLight {
		t.Fatalf("fallback /api/v1/brand accents/host = %+v", got)
	}
	if got.BrandName != "RelayMux" || got.Subtitle != "Model-First AI Gateway" || got.DefaultTheme != domain.ThemeDark ||
		got.CommercialLicense || got.HideAttribution {
		t.Fatalf("fallback default metadata/licensing/theme changed: %+v", got)
	}
	if upper := strings.ToUpper(brandRec.Body.String()); strings.Contains(upper, "#4C86C6") || strings.Contains(upper, "#2E64A4") {
		t.Fatalf("legacy seeded defaults exposed by /api/v1/brand: %s", brandRec.Body.String())
	}

	ssrReq := httptest.NewRequest(http.MethodGet, "/docs", nil)
	ssrReq.Host = "unconfigured.example.test"
	ssrRec := httptest.NewRecorder()
	srv.ServeHTTP(ssrRec, ssrReq)
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("GET /docs status = %d, want 200", ssrRec.Code)
	}
	if host := ssrRec.Header().Get("X-RelayMux-Brand-Host"); host != domain.DefaultBrandHost {
		t.Fatalf("X-RelayMux-Brand-Host = %q, want %q", host, domain.DefaultBrandHost)
	}
	body := ssrRec.Body.String()
	for _, want := range []string{
		`"host":"default"`,
		`"accentDark":"#C8FF00"`,
		`"accentLight":"#7624F4"`,
		`"brandName":"RelayMux"`,
		`"subtitle":"Model-First AI Gateway"`,
		`"defaultTheme":"dark"`,
		`"commercialLicense":false`,
		`"hideAttribution":false`,
		`<script id="relaymux-brand-bootstrap">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("fallback SSR missing %q", want)
		}
	}
	if strings.Contains(body, `<style id="brand-tokens">`) || strings.Contains(body, "--arcoblue-6") || strings.Contains(body, "--brand-accent") {
		t.Fatalf("fallback SSR must not emit custom accent style: %s", body)
	}
	if upper := strings.ToUpper(body); strings.Contains(upper, "#4C86C6") || strings.Contains(upper, "#2E64A4") {
		t.Fatalf("legacy seeded defaults exposed by fallback SSR: %s", body)
	}

	var dark, light string
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT accent_dark, accent_light FROM brand_configs WHERE host = 'default'`).Scan(&dark, &light); err != nil {
		t.Fatalf("read persisted default row: %v", err)
	}
	if dark != "#4C86C6" || light != "#2E64A4" {
		t.Fatalf("brand resolution mutated persisted default row: %q/%q", dark, light)
	}
}

func TestNamedHostLiteralCustomAccentPreservedInAPIAndSSR(t *testing.T) {
	srv, st := openTestServer(t, fstest.MapFS{})
	if _, err := st.UpsertBrand(context.Background(), domain.BrandConfig{
		Host:        "literal.example.test",
		BrandName:   "Literal Blue",
		AccentDark:  "#4C86C6",
		AccentLight: "#2E64A4",
	}); err != nil {
		t.Fatalf("UpsertBrand: %v", err)
	}

	brandReq := httptest.NewRequest(http.MethodGet, "/api/v1/brand", nil)
	brandReq.Host = "literal.example.test:443"
	brandRec := httptest.NewRecorder()
	srv.ServeHTTP(brandRec, brandReq)
	if brandRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/brand status = %d, want 200", brandRec.Code)
	}
	var got domain.BrandConfig
	if err := json.Unmarshal(brandRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode /api/v1/brand: %v", err)
	}
	if got.Host != "literal.example.test" || got.AccentDark != "#4C86C6" || got.AccentLight != "#2E64A4" {
		t.Fatalf("named-host literal accents changed: %+v", got)
	}

	ssrReq := httptest.NewRequest(http.MethodGet, "/docs", nil)
	ssrReq.Host = "literal.example.test"
	ssrRec := httptest.NewRecorder()
	srv.ServeHTTP(ssrRec, ssrReq)
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("GET /docs status = %d, want 200", ssrRec.Code)
	}
	body := ssrRec.Body.String()
	const wantStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#4C86C6;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#2E64A4;--primary-fg:#FCFCFE;}</style>`
	if !strings.Contains(body, wantStyle) {
		t.Fatalf("named-host literal accents not emitted as semantic tokens: %s", body)
	}
	if strings.Contains(body, "--brand-accent") {
		t.Fatalf("legacy --brand-accent style leaked into HTML: %s", body)
	}
	if !strings.Contains(body, `"accentDark":"#4C86C6"`) || !strings.Contains(body, `"accentLight":"#2E64A4"`) {
		t.Fatalf("named-host JSON accent contract changed")
	}
}

func TestDefaultHostCustomAccentPersistedInAPIAndSSR(t *testing.T) {
	srv, st := openTestServer(t, fstest.MapFS{})
	if _, err := st.UpsertBrand(context.Background(), domain.BrandConfig{
		Host:        domain.DefaultBrandHost,
		BrandName:   "RelayMux",
		AccentDark:  "#10B981",
		AccentLight: "#E11D48",
	}); err != nil {
		t.Fatalf("UpsertBrand default: %v", err)
	}

	brandReq := httptest.NewRequest(http.MethodGet, "/api/v1/brand", nil)
	brandReq.Host = "127.0.0.1:8080"
	brandRec := httptest.NewRecorder()
	srv.ServeHTTP(brandRec, brandReq)
	if brandRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/brand status = %d, want 200", brandRec.Code)
	}
	var got domain.BrandConfig
	if err := json.Unmarshal(brandRec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode /api/v1/brand: %v", err)
	}
	if got.Host != domain.DefaultBrandHost || got.AccentDark != "#10B981" || got.AccentLight != "#E11D48" {
		t.Fatalf("default-host custom accents = %+v", got)
	}

	ssrReq := httptest.NewRequest(http.MethodGet, "/docs", nil)
	ssrReq.Host = "127.0.0.1:8080"
	ssrRec := httptest.NewRecorder()
	srv.ServeHTTP(ssrRec, ssrReq)
	if ssrRec.Code != http.StatusOK {
		t.Fatalf("GET /docs status = %d, want 200", ssrRec.Code)
	}
	const wantStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#10B981;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#E11D48;--primary-fg:#FCFCFE;}</style>`
	if !strings.Contains(ssrRec.Body.String(), wantStyle) {
		t.Fatalf("default-host custom accents missing in SSR HTML: %s", ssrRec.Body.String())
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
