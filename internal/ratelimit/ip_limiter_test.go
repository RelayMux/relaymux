package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestIPLimiterBoundsLiveBuckets(t *testing.T) {
	lim := NewIPLimiter(1, time.Hour)
	for i := 0; i < 16400; i++ {
		if ok, _ := lim.Allow(fmt.Sprintf("192.0.%d.%d", i/256, i%256)); !ok {
			t.Fatal("new IP unexpectedly denied")
		}
	}
	if len(lim.hits) > 16384 {
		t.Fatalf("retained %d live buckets, want at most 16384", len(lim.hits))
	}
}

func TestIPLimiterPerIPIsolationAndWindowExpiry(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	lim := NewIPLimiter(2, time.Minute)
	lim.nowFn = func() time.Time { return now }

	if ok, retry := lim.Allow("203.0.113.5:40001"); !ok || retry != 0 {
		t.Fatalf("first attempt = (%v, %d), want (true, 0)", ok, retry)
	}
	if ok, retry := lim.Allow("203.0.113.5:40002"); !ok || retry != 0 {
		t.Fatalf("second attempt = (%v, %d), want (true, 0)", ok, retry)
	}
	ok, retry := lim.Allow("203.0.113.5:40003")
	if ok || retry < 1 || retry > 60 {
		t.Fatalf("third attempt = (%v, %d), want denied with retry in 1..60s", ok, retry)
	}

	// A different peer address has an independent bucket.
	if ok, retry := lim.Allow("203.0.113.6:40001"); !ok || retry != 0 {
		t.Fatalf("other IP = (%v, %d), want allowed", ok, retry)
	}

	now = now.Add(61 * time.Second)
	if ok, retry := lim.Allow("203.0.113.5:40004"); !ok || retry != 0 {
		t.Fatalf("after window expiry = (%v, %d), want allowed", ok, retry)
	}
}

func TestIPLimiterRemoteAddrParsing(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	lim := NewIPLimiter(1, time.Minute)
	lim.nowFn = func() time.Time { return now }

	if ok, _ := lim.Allow("198.51.100.7:1111"); !ok {
		t.Fatal("first host:port attempt should be allowed")
	}
	if ok, retry := lim.Allow("198.51.100.7:9999"); ok || retry < 1 {
		t.Fatalf("same host with different port should share bucket: ok=%v retry=%d", ok, retry)
	}

	// Raw IP (no port) resolves to the same bucket as host:port.
	if ok, _ := lim.Allow("198.51.100.8"); !ok {
		t.Fatal("raw IPv4 attempt should be allowed")
	}
	if ok, _ := lim.Allow("198.51.100.8:2222"); ok {
		t.Fatal("raw IPv4 and host:port must share bucket")
	}

	// Bracketed IPv6 host:port and raw IPv6 share a separate bucket.
	if ok, _ := lim.Allow("[2001:db8::1]:443"); !ok {
		t.Fatal("IPv6 host:port attempt should be allowed")
	}
	if ok, _ := lim.Allow("2001:db8::1"); ok {
		t.Fatal("raw IPv6 and bracketed IPv6 must share bucket")
	}
	if ok, _ := lim.Allow(" 2001:db8::2:443 "); !ok {
		t.Fatal("trimmed address should be parsed and allowed")
	}
}

func TestIPLimiterSweepsStaleIPs(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	lim := NewIPLimiter(1, time.Second)
	lim.nowFn = func() time.Time { return now }

	for i := 0; i < 100; i++ {
		if ok, _ := lim.Allow(fmt.Sprintf("10.0.%d.%d:1000", i/250, i%250)); !ok {
			t.Fatalf("unique IP %d unexpectedly denied", i)
		}
	}
	if len(lim.hits) != 100 {
		t.Fatalf("test setup expected 100 buckets, got %d", len(lim.hits))
	}

	now = now.Add(2 * time.Second)
	_, _ = lim.Allow("10.9.0.1:1000")
	if len(lim.hits) != 1 {
		t.Fatalf("stale IP buckets were not swept: len=%d", len(lim.hits))
	}
}
