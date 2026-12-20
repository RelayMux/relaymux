package auth

import (
	"net/http/httptest"
	"testing"
)

func TestParseTrustedProxyCIDRs(t *testing.T) {
	prefixes, err := ParseTrustedProxyCIDRs(" 127.0.0.1, 2001:db8::9/64, ::ffff:10.0.1.4/112 ")
	if err != nil || len(prefixes) != 3 || prefixes[0].String() != "127.0.0.1/32" ||
		prefixes[1].String() != "2001:db8::/64" || prefixes[2].String() != "10.0.0.0/16" {
		t.Fatalf("trusted prefixes = %v, %v", prefixes, err)
	}
	for _, raw := range []string{"127.0.0.1,", ",127.0.0.1", "::1,,10.0.0.0/8", "fe80::1%eth0", "127.0.0.1:80", "localhost"} {
		if _, err := ParseTrustedProxyCIDRs(raw); err == nil {
			t.Errorf("accepted invalid proxy list %q", raw)
		}
	}
	if p, err := ParseTrustedProxyCIDRs(""); p != nil || err != nil {
		t.Fatalf("empty trusted prefixes = %v, %v", p, err)
	}
}

func TestClientIPTrustedProxyChain(t *testing.T) {
	for _, tc := range []struct {
		name, trusted, peer, xreal, want string
		xff                              []string
	}{
		{"default", "", "127.0.0.1:123", "203.0.113.8", "127.0.0.1", []string{"203.0.113.7"}},
		{"untrusted", "127.0.0.1", "192.0.2.9:123", "203.0.113.8", "192.0.2.9", []string{"203.0.113.7"}},
		{"multi-hop", "127.0.0.1,10.0.0.0/8,::1", "[::ffff:127.0.0.1]:123", "203.0.113.8", "2001:db8::1", []string{"192.0.2.9, 2001:db8::1", "10.0.0.2, ::1"}},
		{"malformed chain", "127.0.0.1", "127.0.0.1:123", "203.0.113.8", "203.0.113.8", []string{"192.0.2.9, invalid, 127.0.0.1"}},
		{"only trusted hops", "127.0.0.1", "127.0.0.1:123", "::ffff:203.0.113.8", "203.0.113.8", []string{"127.0.0.1"}},
		{"invalid fallback", "127.0.0.1", "127.0.0.1:123", "203.0.113.8:90", "127.0.0.1", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trusted, err := ParseTrustedProxyCIDRs(tc.trusted)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.peer
			for _, xff := range tc.xff {
				r.Header.Add("X-Forwarded-For", xff)
			}
			r.Header.Set("X-Real-IP", tc.xreal)
			if got := ClientIP(r, trusted); got != tc.want {
				t.Fatalf("ClientIP = %q, want %q", got, tc.want)
			}
		})
	}
}
