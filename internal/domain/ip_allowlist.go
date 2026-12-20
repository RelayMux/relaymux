package domain

import (
	"fmt"
	"net/netip"
	"strings"
)

const maxAllowedIPs = 128

// ParseIPPrefix accepts a single IP or CIDR and normalizes IPv4-mapped IPv6.
func ParseIPPrefix(raw string) (netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if addr, err := netip.ParseAddr(raw); err == nil && addr.Zone() == "" {
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(raw)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%w: expected an IP address or CIDR", ErrInvalidConfig)
	}
	addr, bits := prefix.Addr(), prefix.Bits()
	if addr.Is4In6() {
		if bits < 96 {
			return netip.Prefix{}, fmt.Errorf("%w: IPv4-mapped CIDR requires a prefix length of at least 96", ErrInvalidConfig)
		}
		prefix = netip.PrefixFrom(addr.Unmap(), bits-96)
	}
	return prefix.Masked(), nil
}

// NormalizeAllowedIPs validates the whole list and preserves the first occurrence of each network.
func NormalizeAllowedIPs(entries []string) ([]string, error) {
	if len(entries) > maxAllowedIPs {
		return nil, fmt.Errorf("%w: allowed_ips accepts at most %d entries", ErrInvalidConfig, maxAllowedIPs)
	}
	out := make([]string, 0, len(entries))
	seen := make(map[netip.Prefix]struct{}, len(entries))
	for i, entry := range entries {
		prefix, err := ParseIPPrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("allowed_ips[%d]: %w", i, err)
		}
		if _, exists := seen[prefix]; exists {
			continue
		}
		seen[prefix] = struct{}{}
		normalized := prefix.Addr().String()
		if strings.Contains(entry, "/") {
			normalized = prefix.String()
		}
		out = append(out, normalized)
	}
	return out, nil
}

// MatchAllowedIP accepts any source for an empty list, and requires a valid source IP otherwise.
func MatchAllowedIP(entries []string, clientIP string) bool {
	if len(entries) == 0 {
		return true
	}
	ip, err := netip.ParseAddr(clientIP)
	if err != nil || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	for _, entry := range entries {
		if prefix, err := ParseIPPrefix(entry); err == nil && prefix.Contains(ip) {
			return true
		}
	}
	return false
}
