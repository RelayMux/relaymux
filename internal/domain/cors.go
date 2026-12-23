package domain

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
)

const MaxConsoleCORSOrigins = 32

// NormalizeCORSOrigin validates and canonicalizes a single browser Origin
// ("*" or "http(s)://host[:port]" with no path, query, fragment, or credentials).
func NormalizeCORSOrigin(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: empty CORS origin", ErrInvalidConfig)
	}
	if s == "*" {
		return "*", nil
	}
	if len(s) > 256 {
		return "", fmt.Errorf("%w: CORS origin exceeds length limit", ErrInvalidConfig)
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", fmt.Errorf("%w: CORS origin contains invalid whitespace or control character", ErrInvalidConfig)
		}
	}
	if strings.ContainsAny(s, "\\<>\"") {
		return "", fmt.Errorf("%w: invalid CORS origin", ErrInvalidConfig)
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%w: invalid CORS origin %q", ErrInvalidConfig, s)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: CORS origin must use http or https", ErrInvalidConfig)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("%w: CORS origin must not contain a path", ErrInvalidConfig)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("%w: CORS origin requires a host", ErrInvalidConfig)
	}
	port := u.Port()
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		if strings.Contains(host, ":") {
			return scheme + "://[" + host + "]", nil
		}
		return scheme + "://" + host, nil
	}
	return scheme + "://" + net.JoinHostPort(host, port), nil
}

// NormalizeCORSOrigins validates, canonicalizes, and deduplicates a list of allowed CORS origins.
func NormalizeCORSOrigins(items []string) ([]string, error) {
	if len(items) > MaxConsoleCORSOrigins {
		return nil, fmt.Errorf("%w: cors_allowed_origins allows at most %d entries", ErrInvalidConfig, MaxConsoleCORSOrigins)
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		norm, err := NormalizeCORSOrigin(raw)
		if err != nil {
			return nil, err
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, nil
}

// ParseCORSAllowedOriginsEnv parses a comma-separated environment variable of CORS origins.
func ParseCORSAllowedOriginsEnv(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	parts := strings.Split(trimmed, ",")
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" {
			return nil, fmt.Errorf("%w: empty entry in RELAYMUX_CORS_ALLOWED_ORIGINS", ErrInvalidConfig)
		}
		cleaned = append(cleaned, s)
	}
	return NormalizeCORSOrigins(cleaned)
}

// CORSAllowedOriginsList returns a non-nil copy of configured allowed CORS origins.
func (c ConsoleConfig) CORSAllowedOriginsList() []string {
	out := make([]string, 0)
	if c.CORSAllowedOrigins != nil {
		out = append(out, (*c.CORSAllowedOrigins)...)
	}
	return out
}

func (c ConsoleConfig) validateCORSAllowedOrigins() error {
	if c.CORSAllowedOrigins == nil {
		return nil
	}
	_, err := NormalizeCORSOrigins(*c.CORSAllowedOrigins)
	return err
}
