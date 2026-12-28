package domain

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"
)

const (
	MaxConsoleCORSOrigins  = 32
	maxExtensionHostLength = 128
)

func isValidExtensionHost(host string) bool {
	if len(host) == 0 || len(host) > maxExtensionHostLength || host == "." || host == ".." {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// NormalizeCORSOrigin validates and canonicalizes a single browser Origin
// ("*", "http(s)://host[:port]", or a supported browser extension origin
// with no path, query, fragment, or credentials).
func NormalizeCORSOrigin(raw string) (string, error) {
	for _, r := range raw {
		if unicode.IsControl(r) && r != '\t' {
			return "", fmt.Errorf("%w: CORS origin contains invalid control character", ErrInvalidConfig)
		}
	}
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
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("%w: CORS origin must not contain a path", ErrInvalidConfig)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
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
	case "chrome-extension", "moz-extension", "safari-web-extension", "extension":
		if strings.Contains(s, "%") {
			return "", fmt.Errorf("%w: invalid extension CORS origin %q", ErrInvalidConfig, s)
		}
		if u.Port() != "" || strings.Contains(u.Host, ":") {
			return "", fmt.Errorf("%w: browser extension CORS origin must not contain a port", ErrInvalidConfig)
		}
		host := strings.ToLower(u.Host)
		if !isValidExtensionHost(host) {
			return "", fmt.Errorf("%w: invalid browser extension CORS origin host %q", ErrInvalidConfig, u.Host)
		}
		if scheme == "extension" {
			scheme = "chrome-extension"
		}
		return scheme + "://" + host, nil
	default:
		return "", fmt.Errorf("%w: unsupported CORS origin scheme %q", ErrInvalidConfig, scheme)
	}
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
