package domain

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

const (
	DefaultBrandHost = "default"
	// Stock Arco Design primary accents (--arcoblue-6) for dark and light themes.
	DefaultAccentDark  = "#3C7EFF"
	DefaultAccentLight = "#165DFF"
)

// ThemeMode defines the supported UI color schemes.
type ThemeMode string

const (
	ThemeDark  ThemeMode = "dark"
	ThemeLight ThemeMode = "light"
)

var hexColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// BrandConfig represents per-host runtime white-label configuration injected
// into the initial HTML response before first paint.
type BrandConfig struct {
	Host              string    `json:"host"`
	BrandName         string    `json:"brandName"`
	Subtitle          string    `json:"subtitle"`
	Description       string    `json:"description"`
	AccentDark        string    `json:"accentDark"`
	AccentLight       string    `json:"accentLight"`
	FaviconURL        string    `json:"faviconUrl"`
	DefaultTheme      ThemeMode `json:"defaultTheme"`
	APIBaseURL        string    `json:"apiBaseUrl"`
	CommercialLicense bool      `json:"commercialLicense"`
	HideAttribution   bool      `json:"hideAttribution"`
}

// DefaultBrand returns the calibrated RelayMux Community Edition brand defaults.
func DefaultBrand() BrandConfig {
	return BrandConfig{
		Host:              DefaultBrandHost,
		BrandName:         "RelayMux",
		Subtitle:          "Model-First AI Gateway",
		Description:       "Unified OpenAI, Anthropic, Gemini, and asynchronous multimodal endpoints under one API key.",
		AccentDark:        DefaultAccentDark,
		AccentLight:       DefaultAccentLight,
		FaviconURL:        "",
		DefaultTheme:      ThemeDark,
		APIBaseURL:        "",
		CommercialLicense: false,
		HideAttribution:   false,
	}
}

// NormalizeHost canonicalizes an HTTP Host header to lowercase without port or trailing dot.
func NormalizeHost(raw string) string {
	host := strings.TrimSpace(raw)
	if host == "" {
		return DefaultBrandHost
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return DefaultBrandHost
	}
	return host
}

// SanitizeHexColor enforces strict 6-digit hex color syntax to prevent CSS injection.
func SanitizeHexColor(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if hexColorPattern.MatchString(trimmed) {
		return strings.ToUpper(trimmed)
	}
	return fallback
}

// SanitizeFaviconURL allows only root-relative paths or http(s) URLs.
func SanitizeFaviconURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(trimmed, "/") {
		if strings.HasPrefix(trimmed, "//") {
			return ""
		}
		return trimmed
	}
	return ""
}

// Normalized returns a sanitized copy suitable for storage and SSR injection.
func (b BrandConfig) Normalized() BrandConfig {
	out := b
	out.Host = NormalizeHost(out.Host)
	out.BrandName = strings.TrimSpace(out.BrandName)
	if out.BrandName == "" {
		out.BrandName = DefaultBrand().BrandName
	}
	out.Subtitle = strings.TrimSpace(out.Subtitle)
	out.Description = strings.TrimSpace(out.Description)
	if out.Description == "" {
		out.Description = DefaultBrand().Description
	}
	// The fallback host always uses Arco's stock primary palette so historical
	// seeded default-row accents cannot leak into unconfigured hosts or SSR.
	// Explicitly configured named hosts keep their sanitized custom accents.
	if out.Host == DefaultBrandHost {
		out.AccentDark = DefaultAccentDark
		out.AccentLight = DefaultAccentLight
	} else {
		out.AccentDark = SanitizeHexColor(out.AccentDark, DefaultAccentDark)
		out.AccentLight = SanitizeHexColor(out.AccentLight, DefaultAccentLight)
	}
	out.FaviconURL = SanitizeFaviconURL(out.FaviconURL)
	if out.DefaultTheme != ThemeLight && out.DefaultTheme != ThemeDark {
		out.DefaultTheme = ThemeDark
	}
	out.APIBaseURL = strings.TrimRight(strings.TrimSpace(out.APIBaseURL), "/")
	// Attribution removal is gated strictly by an active commercial white-label license.
	out.HideAttribution = out.CommercialLicense
	return out
}

// Validate checks hard invariants before persistence.
func (b BrandConfig) Validate() error {
	if strings.TrimSpace(b.Host) == "" {
		return fmt.Errorf("%w: brand host is required", ErrInvalidConfig)
	}
	if strings.TrimSpace(b.BrandName) == "" {
		return fmt.Errorf("%w: brand name is required", ErrInvalidConfig)
	}
	if b.AccentDark != "" && !hexColorPattern.MatchString(strings.TrimSpace(b.AccentDark)) {
		return fmt.Errorf("%w: accentDark must be a 6-digit hex color", ErrInvalidConfig)
	}
	if b.AccentLight != "" && !hexColorPattern.MatchString(strings.TrimSpace(b.AccentLight)) {
		return fmt.Errorf("%w: accentLight must be a 6-digit hex color", ErrInvalidConfig)
	}
	return nil
}
