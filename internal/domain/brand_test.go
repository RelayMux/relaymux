package domain

import "testing"

func TestNormalizeHost(t *testing.T) {
	cases := map[string]string{
		"":                      DefaultBrandHost,
		"   ":                   DefaultBrandHost,
		"Example.COM:8080":      "example.com",
		"api.relaymux.com.":     "api.relaymux.com",
		"[::1]:8080":            "::1",
		"Sub.Tenant.LOCAL.:443": "sub.tenant.local",
	}
	for in, want := range cases {
		if got := NormalizeHost(in); got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDefaultBrandUsesDefaultAccents(t *testing.T) {
	if DefaultAccentDark != "#C8FF00" || DefaultAccentLight != "#7624F4" {
		t.Fatalf("palette defaults = dark %q light %q", DefaultAccentDark, DefaultAccentLight)
	}
	def := DefaultBrand()
	if def.AccentDark != DefaultAccentDark || def.AccentLight != DefaultAccentLight {
		t.Fatalf("DefaultBrand accents = dark %q light %q", def.AccentDark, def.AccentLight)
	}
	if def.Host != DefaultBrandHost || def.BrandName != "RelayMux" || def.Subtitle != "Model-First AI Gateway" ||
		def.DefaultTheme != ThemeDark || def.CommercialLicense || def.HideAttribution {
		t.Fatalf("DefaultBrand metadata changed: %+v", def)
	}
}

func TestBrandNormalizedFallbackIgnoresPersistedLegacyAccents(t *testing.T) {
	legacy := BrandConfig{
		Host:              "DEFAULT:443",
		BrandName:         "RelayMux",
		Subtitle:          "Model-First AI Gateway",
		Description:       "Legacy seeded default row",
		AccentDark:        "#4C86C6",
		AccentLight:       "#2E64A4",
		FaviconURL:        "/favicon.svg",
		DefaultTheme:      ThemeLight,
		APIBaseURL:        "https://api.example.test/v1/",
		CommercialLicense: true,
	}
	got := legacy.Normalized()
	if got.Host != DefaultBrandHost {
		t.Fatalf("Normalized host = %q", got.Host)
	}
	if got.AccentDark != DefaultAccentDark || got.AccentLight != DefaultAccentLight {
		t.Fatalf("fallback accents = %q/%q, want palette defaults", got.AccentDark, got.AccentLight)
	}
	if got.BrandName != legacy.BrandName || got.Subtitle != legacy.Subtitle || got.Description != legacy.Description ||
		got.FaviconURL != legacy.FaviconURL || got.DefaultTheme != ThemeLight || got.APIBaseURL != "https://api.example.test/v1" ||
		!got.CommercialLicense || !got.HideAttribution {
		t.Fatalf("default metadata/licensing/theme changed: %+v", got)
	}
	if got.HasCustomAccents() {
		t.Fatalf("untouched legacy default accents should normalize to built-in palette")
	}
}

func TestBrandNormalizedDefaultHostPreservesCustomAccents(t *testing.T) {
	custom := BrandConfig{
		Host:        "default",
		BrandName:   "RelayMux",
		AccentDark:  "#10b981",
		AccentLight: "#e11d48",
	}
	got := custom.Normalized()
	if got.AccentDark != "#10B981" || got.AccentLight != "#E11D48" {
		t.Fatalf("custom default-host accents = %q/%q, want #10B981/#E11D48", got.AccentDark, got.AccentLight)
	}
	if !got.HasCustomAccents() {
		t.Fatalf("expected HasCustomAccents=true for customized default host")
	}

	cleared := BrandConfig{Host: "default", BrandName: "RelayMux", AccentDark: "", AccentLight: ""}
	reset := cleared.Normalized()
	if reset.AccentDark != DefaultAccentDark || reset.AccentLight != DefaultAccentLight || reset.HasCustomAccents() {
		t.Fatalf("cleared default-host accents = %q/%q, want built-in defaults", reset.AccentDark, reset.AccentLight)
	}
}

func TestBrandNormalizedNamedHostPreservesCustomAccents(t *testing.T) {
	named := BrandConfig{
		Host:              "Tenant.Example.Test:443",
		BrandName:         "Tenant Gateway",
		AccentDark:        "#4c86c6",
		AccentLight:       "#2e64a4",
		DefaultTheme:      ThemeLight,
		CommercialLicense: true,
	}
	got := named.Normalized()
	if got.Host != "tenant.example.test" {
		t.Fatalf("Normalized host = %q", got.Host)
	}
	if got.AccentDark != "#4C86C6" || got.AccentLight != "#2E64A4" {
		t.Fatalf("named host custom accents changed: %q/%q", got.AccentDark, got.AccentLight)
	}
	if !got.CommercialLicense || !got.HideAttribution {
		t.Fatalf("licensed attribution changed: %+v", got)
	}

	invalid := BrandConfig{Host: "tenant.example.test", BrandName: "Tenant Gateway", AccentDark: "red;}", AccentLight: ""}
	fallback := invalid.Normalized()
	if fallback.AccentDark != DefaultAccentDark || fallback.AccentLight != DefaultAccentLight {
		t.Fatalf("invalid named-host accents = %q/%q, want native defaults", fallback.AccentDark, fallback.AccentLight)
	}
}

func TestSanitizeHexAndFavicon(t *testing.T) {
	if got := SanitizeHexColor("#3c7eff", DefaultAccentDark); got != "#3C7EFF" {
		t.Fatalf("SanitizeHexColor valid = %q", got)
	}
	if got := SanitizeHexColor("rgb(0,0,0)", DefaultAccentDark); got != DefaultAccentDark {
		t.Fatalf("SanitizeHexColor invalid = %q", got)
	}
	if got := SanitizeFaviconURL("javascript:alert(1)"); got != "" {
		t.Fatalf("SanitizeFaviconURL javascript scheme must be rejected, got %q", got)
	}
	if got := SanitizeFaviconURL("//evil.example/icon.png"); got != "" {
		t.Fatalf("SanitizeFaviconURL protocol-relative URL must be rejected, got %q", got)
	}
	if got := SanitizeFaviconURL("/favicon.svg"); got != "/favicon.svg" {
		t.Fatalf("SanitizeFaviconURL root-relative = %q", got)
	}
	if got := SanitizeFaviconURL("https://cdn.example.test/icon.png"); got != "https://cdn.example.test/icon.png" {
		t.Fatalf("SanitizeFaviconURL https = %q", got)
	}
}
