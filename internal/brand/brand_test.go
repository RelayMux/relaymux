package brand

import (
	"context"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

type stubStore struct {
	byHost map[string]domain.BrandConfig
}

func (s stubStore) ResolveBrandByHost(_ context.Context, host string) (domain.BrandConfig, error) {
	if b, ok := s.byHost[domain.NormalizeHost(host)]; ok {
		return b, nil
	}
	return domain.DefaultBrand(), nil
}

type legacyDefaultStore struct {
	cfg domain.BrandConfig
}

func (s legacyDefaultStore) ResolveBrandByHost(_ context.Context, _ string) (domain.BrandConfig, error) {
	return s.cfg, nil
}

func TestResolverAndZeroFOUCSSR(t *testing.T) {
	res := NewResolver(stubStore{
		byHost: map[string]domain.BrandConfig{
			"ai.acme.test": {
				Host:              "ai.acme.test",
				BrandName:         `Acme</script><img src=x>`,
				Subtitle:          "Private AI",
				Description:       "White-label inference",
				AccentDark:        "#10B981",
				AccentLight:       "#059669",
				DefaultTheme:      domain.ThemeLight,
				APIBaseURL:        "https://ai.acme.test/v1",
				CommercialLicense: true,
			},
		},
	}, nil)

	cfg := res.ResolveHost(context.Background(), "localhost:8080", "ai.acme.test:443, proxy.internal")
	if cfg.Host != "ai.acme.test" {
		t.Fatalf("expected ai.acme.test, got %q", cfg.Host)
	}
	if origin := EffectiveOrigin(cfg, "https", "localhost:8080"); origin != "https://ai.acme.test" {
		t.Fatalf("EffectiveOrigin = %q", origin)
	}
	if apiBase := EffectiveAPIBaseURL(cfg, "https", "localhost:8080"); apiBase != "https://ai.acme.test/v1" {
		t.Fatalf("EffectiveAPIBaseURL = %q", apiBase)
	}

	rendered, err := RenderHTML(nil, cfg)
	if err != nil {
		t.Fatalf("RenderHTML: %v", err)
	}
	htmlStr := string(rendered)
	if strings.Contains(htmlStr, `</script><img`) {
		t.Fatal("XSS escape failed in window.__BRAND__ inline JSON")
	}
	if strings.Contains(htmlStr, "--brand-accent") {
		t.Fatal("legacy --brand-accent style emitted")
	}
	const wantStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#10B981;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#059669;--primary-fg:#03080A;}</style>`
	if !strings.Contains(htmlStr, wantStyle) || strings.Contains(htmlStr, "--arcoblue-6") {
		t.Fatalf("missing named-host semantic primary style: %s", htmlStr)
	}
	if !strings.Contains(htmlStr, `"accentDark":"#10B981"`) ||
		!strings.Contains(htmlStr, `"accentLight":"#059669"`) ||
		!strings.Contains(htmlStr, `"hideAttribution":true`) {
		t.Fatalf("expected preserved JSON brand contract and licensed attribution")
	}
	if !strings.Contains(htmlStr, `<script id="relaymux-brand-bootstrap">`) ||
		!strings.Contains(htmlStr, `relaymux-theme`) ||
		!strings.Contains(htmlStr, `document.documentElement.setAttribute("data-theme",t)`) {
		t.Fatalf("missing pre-paint theme bootstrap")
	}
	styleIdx := strings.Index(htmlStr, wantStyle)
	headEnd := strings.Index(htmlStr, "</head>")
	if styleIdx < 0 || headEnd < 0 || styleIdx > headEnd {
		t.Fatalf("named-host style must be injected in head before paint")
	}
}

func TestResolverNormalizesPersistedLegacyDefaultHost(t *testing.T) {
	legacy := domain.BrandConfig{
		Host:              domain.DefaultBrandHost,
		BrandName:         "RelayMux",
		Subtitle:          "Legacy Persisted Default",
		Description:       "Persisted default row description",
		AccentDark:        "#4C86C6",
		AccentLight:       "#2E64A4",
		DefaultTheme:      domain.ThemeLight,
		APIBaseURL:        "https://api.legacy.example.test/v1",
		CommercialLicense: true,
	}
	res := NewResolver(legacyDefaultStore{cfg: legacy}, nil)
	cfg := res.ResolveHost(context.Background(), "unconfigured.example.test:8080", "")
	if cfg.Host != domain.DefaultBrandHost {
		t.Fatalf("fallback host = %q, want %q", cfg.Host, domain.DefaultBrandHost)
	}
	if cfg.AccentDark != domain.DefaultAccentDark || cfg.AccentLight != domain.DefaultAccentLight {
		t.Fatalf("fallback accents = %q/%q, want built-in defaults", cfg.AccentDark, cfg.AccentLight)
	}
	if cfg.BrandName != legacy.BrandName || cfg.Subtitle != legacy.Subtitle || cfg.Description != legacy.Description ||
		cfg.DefaultTheme != domain.ThemeLight || cfg.APIBaseURL != legacy.APIBaseURL ||
		!cfg.CommercialLicense || !cfg.HideAttribution {
		t.Fatalf("default metadata/licensing/theme changed: %+v", cfg)
	}

	for name, raw := range map[string]domain.BrandConfig{"resolved": cfg, "direct": legacy} {
		rendered, err := RenderHTML(nil, raw)
		if err != nil {
			t.Fatalf("%s RenderHTML: %v", name, err)
		}
		htmlStr := string(rendered)
		if strings.Contains(htmlStr, `<style id="brand-tokens">`) ||
			strings.Contains(htmlStr, "--arcoblue-6") ||
			strings.Contains(htmlStr, "--brand-accent") {
			t.Fatalf("%s: fallback host must not emit custom primary style: %s", name, htmlStr)
		}
		upper := strings.ToUpper(htmlStr)
		if strings.Contains(upper, "#4C86C6") || strings.Contains(upper, "#2E64A4") {
			t.Fatalf("%s: legacy seeded accents leaked into SSR: %s", name, htmlStr)
		}
		for _, want := range []string{
			`"accentDark":"#C8FF00"`,
			`"accentLight":"#7624F4"`,
			`"subtitle":"Legacy Persisted Default"`,
			`"defaultTheme":"light"`,
			`"hideAttribution":true`,
			`<title>RelayMux — Legacy Persisted Default</title>`,
			`<meta name="description" content="Persisted default row description" />`,
			`<script id="relaymux-brand-bootstrap">`,
		} {
			if !strings.Contains(htmlStr, want) {
				t.Fatalf("%s: missing %q in SSR", name, want)
			}
		}
	}
}

func TestRenderHTMLNamedHostCustomAccentsAndSanitization(t *testing.T) {
	literal := domain.BrandConfig{
		Host:        "literal.example.test",
		BrandName:   "Literal Blue",
		AccentDark:  "#4C86C6",
		AccentLight: "#2E64A4",
	}
	out, err := RenderHTML(nil, literal)
	if err != nil {
		t.Fatalf("RenderHTML literal: %v", err)
	}
	htmlStr := string(out)
	const wantStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#4C86C6;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#2E64A4;--primary-fg:#FCFCFE;}</style>`
	if !strings.Contains(htmlStr, wantStyle) {
		t.Fatalf("named-host literal accents were not preserved as semantic tokens: %s", htmlStr)
	}
	if strings.Contains(htmlStr, "--brand-accent") {
		t.Fatal("legacy --brand-accent style emitted for named host")
	}
	if !strings.Contains(htmlStr, `"accentDark":"#4C86C6"`) || !strings.Contains(htmlStr, `"accentLight":"#2E64A4"`) {
		t.Fatalf("named-host JSON accent contract changed")
	}
	if !strings.Contains(htmlStr, `"hideAttribution":false`) {
		t.Fatalf("unlicensed named host must not hide attribution")
	}

	malicious := domain.BrandConfig{
		Host:        "evil.example.test",
		BrandName:   `Evil</script><img src=x onerror=alert(1)>`,
		AccentDark:  `#000000; } body { display:none }`,
		AccentLight: "javascript:alert(1)",
		FaviconURL:  "javascript:alert(1)",
	}
	out, err = RenderHTML(nil, malicious)
	if err != nil {
		t.Fatalf("RenderHTML malicious: %v", err)
	}
	htmlStr = string(out)
	for _, unsafe := range []string{"display:none", "javascript:", "</script><img"} {
		if strings.Contains(htmlStr, unsafe) {
			t.Fatalf("unsafe %q leaked into SSR: %s", unsafe, htmlStr)
		}
	}
	if strings.Contains(htmlStr, "--brand-accent") {
		t.Fatal("legacy --brand-accent style emitted")
	}
	for _, want := range []string{
		`html[data-theme="dark"]{--primary:#C8FF00;--primary-fg:#03080A;}`,
		`html[data-theme="light"]{--primary:#7624F4;--primary-fg:#FCFCFE;}`,
		`"accentDark":"#C8FF00"`,
		`"accentLight":"#7624F4"`,
	} {
		if !strings.Contains(htmlStr, want) {
			t.Fatalf("missing validated native fallback %q in SSR", want)
		}
	}
}

func TestRenderHTMLDefaultHostCustomAccents(t *testing.T) {
	custom := domain.BrandConfig{
		Host:        domain.DefaultBrandHost,
		BrandName:   "RelayMux Custom",
		AccentDark:  "#10B981",
		AccentLight: "#E11D48",
	}
	out, err := RenderHTML(nil, custom)
	if err != nil {
		t.Fatalf("RenderHTML default custom: %v", err)
	}
	htmlStr := string(out)
	const wantStyle = `<style id="brand-tokens">html[data-theme="dark"]{--primary:#10B981;--primary-fg:#03080A;}html[data-theme="light"]{--primary:#E11D48;--primary-fg:#FCFCFE;}</style>`
	if !strings.Contains(htmlStr, wantStyle) {
		t.Fatalf("default-host custom accents missing SSR brand-tokens: %s", htmlStr)
	}
	if !strings.Contains(htmlStr, `"accentDark":"#10B981"`) || !strings.Contains(htmlStr, `"accentLight":"#E11D48"`) {
		t.Fatalf("default-host custom accents missing in window.__BRAND__: %s", htmlStr)
	}
}
