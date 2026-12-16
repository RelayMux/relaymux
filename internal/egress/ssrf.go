package egress

import (
	"fmt"
	"net"
	"net/netip"
	"syscall"
)

// SSRFPolicy governs direct outbound target IP checks executed post-DNS resolution inside net.Dialer.Control.
type SSRFPolicy struct {
	AllowLoopback bool
	AllowPrivate  bool
	AllowedCIDRs  []netip.Prefix
}

var blockedPrefixes = mustParsePrefixes(
	"0.0.0.0/8",      // unspecified / current network
	"10.0.0.0/8",     // RFC1918 private
	"100.64.0.0/10",  // CGNAT
	"127.0.0.0/8",    // loopback
	"169.254.0.0/16", // link-local & cloud metadata (AWS/GCP/Azure/Alibaba)
	"172.16.0.0/12",  // RFC1918 private
	"192.0.0.0/24",   // IETF protocol assignments
	"192.168.0.0/16", // RFC1918 private
	"198.18.0.0/15",  // benchmark
	"224.0.0.0/4",    // multicast
	"240.0.0.0/4",    // reserved
	"::/128",         // IPv6 unspecified
	"::1/128",        // IPv6 loopback
	"fc00::/7",       // IPv6 ULA
	"fe80::/10",      // IPv6 link-local
	"ff00::/8",       // IPv6 multicast
)

func mustParsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// CheckAddr verifies that a resolved IP is permitted under the policy.
func (p SSRFPolicy) CheckAddr(addr netip.Addr) error {
	if !addr.IsValid() {
		return newBlockedError("ssrf_invalid_ip", "resolved target IP is invalid", 403, false, nil)
	}
	ip := addr.Unmap()
	for _, prefix := range p.AllowedCIDRs {
		if prefix.Contains(ip) {
			return nil
		}
	}
	if p.AllowLoopback && ip.IsLoopback() {
		return nil
	}
	if p.AllowPrivate && ip.IsPrivate() {
		return nil
	}
	for _, blocked := range blockedPrefixes {
		if blocked.Contains(ip) {
			return newBlockedError("ssrf_blocked", fmt.Sprintf("direct egress to non-public address %s is blocked", ip.String()), 403, false, nil)
		}
	}
	return nil
}

// DialControl returns a net.Dialer.Control callback enforcing post-DNS SSRF blocking.
func (p SSRFPolicy) DialControl() func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return newBlockedError("ssrf_invalid_addr", "invalid dial target address", 403, false, err)
		}
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return newBlockedError("ssrf_invalid_ip", "dial target is not a valid IP", 403, false, err)
		}
		return p.CheckAddr(addr)
	}
}
