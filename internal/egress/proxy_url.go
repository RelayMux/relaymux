package egress

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// BlockedError represents a fail-closed egress rejection (missing/broken proxy, SSRF, cross-origin redirect).
type BlockedError struct {
	Code      string
	Status    int
	Retryable bool
	Message   string
	Cause     error
}

func (e *BlockedError) Error() string {
	return e.Message
}

func (e *BlockedError) Unwrap() error {
	return domain.ErrEgressBlocked
}

func newBlockedError(code, msg string, status int, retryable bool, cause error, secrets ...string) *BlockedError {
	if status <= 0 {
		status = 503
	}
	return &BlockedError{
		Code:      code,
		Status:    status,
		Retryable: retryable,
		Message:   ScrubCredentials(msg, secrets...),
		Cause:     cause,
	}
}

// IsBlocked reports whether err wraps domain.ErrEgressBlocked.
func IsBlocked(err error) bool {
	return errors.Is(err, domain.ErrEgressBlocked)
}

var (
	urlCredsRe   = regexp.MustCompile(`(?i)\b((?:https?|socks5h?)://)([^/\s:@"'<>]+(?::[^/\s@"'<>]*)?)@`)
	authHeaderRe = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\s*[:=]\s*)(?:basic|bearer|digest)\s+[^\s,;'"<>]+`)
	queryKeyRe   = regexp.MustCompile(`(?i)([?&]key=)[^&\s"'<>]+`)
)

// ScrubCredentials redacts proxy URLs, Authorization headers, Gemini query keys, and explicit secrets.
func ScrubCredentials(input string, extraSecrets ...string) string {
	if input == "" {
		return ""
	}
	out := urlCredsRe.ReplaceAllString(input, "${1}[redacted]@")
	out = authHeaderRe.ReplaceAllString(out, "${1}[redacted]")
	out = queryKeyRe.ReplaceAllString(out, "${1}[redacted]")
	for _, sec := range extraSecrets {
		if len(sec) < 3 {
			continue
		}
		out = strings.ReplaceAll(out, sec, "[redacted]")
		if enc := url.QueryEscape(sec); enc != sec && len(enc) >= 3 {
			out = strings.ReplaceAll(out, enc, "[redacted]")
		}
	}
	return out
}

// ProxyInfo holds a validated, normalized proxy endpoint (with socks5 upgraded to socks5h).
type ProxyInfo struct {
	Scheme        string
	Host          string
	Port          int
	Username      string
	Password      string
	HasAuth       bool
	NormalizedURL string
	MaskedURL     string
	ParsedURL     *url.URL
	Secrets       []string
}

// ParseProxyURL validates a proxy URL, enforces protocol allowlist, and upgrades socks5:// -> socks5h://.
func ParseProxyURL(raw string) (ProxyInfo, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ProxyInfo{}, newBlockedError("proxy_not_configured", "egress proxy URL is empty", 503, true, nil)
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return ProxyInfo{}, newBlockedError("proxy_invalid_url", "egress proxy URL contains control characters", 400, false, nil)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ProxyInfo{}, newBlockedError("proxy_invalid_url", fmt.Sprintf("invalid proxy URL: %s", ScrubCredentials(trimmed)), 400, false, err)
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "socks5h":
	case "socks5":
		// Force remote DNS resolution through the proxy node.
		scheme = "socks5h"
	default:
		return ProxyInfo{}, newBlockedError("proxy_unsupported_protocol", fmt.Sprintf("unsupported proxy protocol %q", scheme), 400, false, nil)
	}

	host := strings.Trim(u.Hostname(), "[]")
	if host == "" {
		return ProxyInfo{}, newBlockedError("proxy_invalid_url", "proxy URL missing host", 400, false, nil)
	}
	port := defaultPortForScheme(scheme)
	if ps := u.Port(); ps != "" {
		p, err := strconv.Atoi(ps)
		if err != nil || p < 1 || p > 65535 {
			return ProxyInfo{}, newBlockedError("proxy_invalid_url", fmt.Sprintf("invalid proxy port %q", ps), 400, false, err)
		}
		port = p
	}

	var user, pass string
	hasAuth := false
	if u.User != nil {
		user = u.User.Username()
		p, ok := u.User.Password()
		if ok {
			pass = p
		}
		hasAuth = user != "" || pass != ""
	}

	hostPort := net.JoinHostPort(host, strconv.Itoa(port))
	norm := &url.URL{Scheme: scheme, Host: hostPort}
	if hasAuth {
		norm.User = url.UserPassword(user, pass)
	}
	masked := fmt.Sprintf("%s://%s%s", scheme, ternary(hasAuth, "[redacted]@", ""), hostPort)

	secrets := make([]string, 0, 3)
	for _, s := range []string{trimmed, norm.String(), pass} {
		if len(s) >= 3 {
			secrets = append(secrets, s)
		}
	}

	return ProxyInfo{
		Scheme:        scheme,
		Host:          host,
		Port:          port,
		Username:      user,
		Password:      pass,
		HasAuth:       hasAuth,
		NormalizedURL: norm.String(),
		MaskedURL:     masked,
		ParsedURL:     norm,
		Secrets:       secrets,
	}, nil
}

// BuildProxyURL converts a persisted EgressProxy record into a validated ProxyInfo.
func BuildProxyURL(p domain.EgressProxy) (ProxyInfo, error) {
	if !p.Enabled {
		return ProxyInfo{}, newBlockedError("proxy_disabled", fmt.Sprintf("egress proxy %q is disabled", p.Name), 503, true, nil)
	}
	scheme := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(p.Protocol)), ":")
	u := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(strings.Trim(strings.TrimSpace(p.Host), "[]"), strconv.Itoa(p.Port)),
	}
	if p.Username != "" || p.Password != "" {
		u.User = url.UserPassword(p.Username, p.Password)
	}
	return ParseProxyURL(u.String())
}

func defaultPortForScheme(scheme string) int {
	switch scheme {
	case "https":
		return 443
	case "http":
		return 80
	default:
		return 1080
	}
}

func ternary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
