package auth

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ParseTrustedProxyCIDRs parses the explicitly trusted transport peers.
func ParseTrustedProxyCIDRs(raw string) ([]netip.Prefix, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	entries := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(entries))
	for i, entry := range entries {
		prefix, err := domain.ParseIPPrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy entry %d: %w", i+1, err)
		}
		prefixes = append(prefixes, prefix)
	}
	return prefixes, nil
}

// ClientIP only consults forwarding headers when the transport peer is trusted.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	if r == nil {
		return ""
	}
	peer := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}
	ip, err := netip.ParseAddr(peer)
	if err != nil {
		return peer
	}
	ip = ip.WithZone("").Unmap()
	if !trustedProxy(ip, trusted) {
		return ip.String()
	}
	if forwarded := forwardedClientIP(r.Header.Values("X-Forwarded-For"), trusted); forwarded.IsValid() {
		return forwarded.String()
	}
	if real := r.Header.Values("X-Real-IP"); len(real) == 1 {
		if addr := parseForwardedIP(real[0]); addr.IsValid() {
			return addr.String()
		}
	}
	return ip.String()
}

func forwardedClientIP(headers []string, trusted []netip.Prefix) netip.Addr {
	for i := len(headers) - 1; i >= 0; i-- {
		line := headers[i]
		for {
			comma := strings.LastIndexByte(line, ',')
			addr := parseForwardedIP(line[comma+1:])
			// A malformed hop breaks the trust chain for everything to its left.
			if !addr.IsValid() || !trustedProxy(addr, trusted) {
				return addr
			}
			if comma < 0 {
				break
			}
			line = line[:comma]
		}
	}
	return netip.Addr{}
}

func parseForwardedIP(raw string) netip.Addr {
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}
	}
	return ip.Unmap()
}

func trustedProxy(ip netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}
