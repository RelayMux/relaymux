package ratelimit

import (
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	ipLimiterMapSweepThreshold = 4096
	ipLimiterSweepEvery        = 128
)

// IPLimiter is a thread-safe per-IP sliding-window limiter keyed strictly on the
// transport peer address. Callers must pass RemoteAddr; forwarded headers are never trusted.
type IPLimiter struct {
	mu     sync.Mutex
	maxReq int
	window time.Duration
	nowFn  func() time.Time
	hits   map[string][]time.Time
	calls  int
}

// NewIPLimiter creates a per-IP limiter allowing maxReq attempts per window.
func NewIPLimiter(maxReq int, window time.Duration) *IPLimiter {
	if maxReq < 1 {
		maxReq = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	return &IPLimiter{
		maxReq: maxReq,
		window: window,
		nowFn:  func() time.Time { return time.Now().UTC() },
		hits:   make(map[string][]time.Time),
	}
}

// Allow records an attempt for remoteAddr and reports whether it is permitted.
// When denied, retryAfterSec is always >= 1.
func (l *IPLimiter) Allow(remoteAddr string) (allowed bool, retryAfterSec int) {
	ip := extractRemoteIP(remoteAddr)
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	cutoff := now.Add(-l.window)
	l.calls++
	if len(l.hits) > ipLimiterMapSweepThreshold && l.calls%ipLimiterSweepEvery == 0 {
		l.sweepLocked(cutoff)
	}

	entries := l.hits[ip]
	kept := entries[:0]
	for _, ts := range entries {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.maxReq {
		l.hits[ip] = kept
		wait := kept[0].Add(l.window).Sub(now)
		sec := int(math.Ceil(wait.Seconds()))
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}
	l.hits[ip] = append(kept, now)
	return true, 0
}

func (l *IPLimiter) sweepLocked(cutoff time.Time) {
	for ip, entries := range l.hits {
		kept := entries[:0]
		for _, ts := range entries {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(l.hits, ip)
			continue
		}
		l.hits[ip] = kept
	}
}

func extractRemoteIP(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return host
	}
	return trimmed
}
