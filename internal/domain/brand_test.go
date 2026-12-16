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

func TestSanitizeHexAndFavicon(t *testing.T) {
	if got := SanitizeHexColor("#4c86c6", DefaultAccentDark); got != "#4C86C6" {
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
