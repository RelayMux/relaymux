package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestNormalizeAllowedIPs(t *testing.T) {
	got, err := NormalizeAllowedIPs([]string{" 192.0.2.1 ", "::ffff:192.0.2.1/128", "2001:0DB8::1", "::ffff:198.51.100.123/120", "198.51.100.0/24", "2001:db8:1::dead/48"})
	want := []string{"192.0.2.1", "2001:db8::1", "198.51.100.0/24", "2001:db8:1::/48"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("normalize = %v, %v; want %v", got, err, want)
	}
	for _, raw := range []string{"", " ", "host.test", "192.0.2.1:443", "[::1]:443", "fe80::1%eth0", "fe80::1%eth0/64", "::ffff:192.0.2.1/95", "192.0.2.1/33"} {
		if _, err := NormalizeAllowedIPs([]string{raw}); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("normalize %q: %v", raw, err)
		}
	}
	if _, err := NormalizeAllowedIPs(make([]string, 129)); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("oversized allowlist: %v", err)
	}
	if got, err := NormalizeAllowedIPs(nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty allowlist: %v, %v", got, err)
	}
}

func TestMatchAllowedIP(t *testing.T) {
	list := []string{"192.0.2.1", "198.51.100.0/24", "2001:db8::1", "2001:db8:1::/48"}
	for ip, want := range map[string]bool{
		"::ffff:192.0.2.1": true, "198.51.100.42": true, "2001:db8::1": true, "2001:db8:1::2": true,
		"192.0.2.2": false, "2001:db8::2": false, "not-an-ip": false, "192.0.2.1:80": false, "2001:db8::1%eth0": false,
	} {
		if got := MatchAllowedIP(list, ip); got != want {
			t.Errorf("match %q = %v, want %v", ip, got, want)
		}
	}
	if !MatchAllowedIP(nil, "not-an-ip") {
		t.Fatal("empty allowlist must pass")
	}
}
