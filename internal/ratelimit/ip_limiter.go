package ratelimit

import (
	"container/list"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const ipLimiterMaxBuckets = 16384

// IPLimiter is a thread-safe sliding-window limiter. Callers supply a transport
// peer address or an IP already resolved through their trusted proxy policy.
type IPLimiter struct {
	mu     sync.Mutex
	maxReq int
	window time.Duration
	nowFn  func() time.Time
	hits   map[string]*list.Element
	recent list.List
}

type ipBucket struct {
	ip   string
	hits []time.Time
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
		hits:   make(map[string]*list.Element),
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
	for oldest := l.recent.Back(); oldest != nil; oldest = l.recent.Back() {
		bucket := oldest.Value.(*ipBucket)
		if bucket.hits[len(bucket.hits)-1].After(cutoff) {
			break
		}
		l.removeBucket(oldest)
	}
	e := l.hits[ip]
	if e == nil {
		if len(l.hits) == ipLimiterMaxBuckets {
			l.removeBucket(l.recent.Back())
		}
		l.hits[ip] = l.recent.PushFront(&ipBucket{ip: ip, hits: []time.Time{now}})
		return true, 0
	}
	bucket := e.Value.(*ipBucket)
	bucket.hits = recentAttempts(bucket.hits, cutoff)
	if len(bucket.hits) >= l.maxReq {
		return false, retrySeconds(bucket.hits[0].Add(l.window).Sub(now))
	}
	bucket.hits = append(bucket.hits, now)
	l.recent.MoveToFront(e)
	return true, 0
}

func (l *IPLimiter) removeBucket(e *list.Element) {
	delete(l.hits, e.Value.(*ipBucket).ip)
	l.recent.Remove(e)
}

func recentAttempts(entries []time.Time, cutoff time.Time) []time.Time {
	for len(entries) > 0 && !entries[0].After(cutoff) {
		entries = entries[1:]
	}
	return entries
}

func retrySeconds(wait time.Duration) int {
	return max(1, int(math.Ceil(wait.Seconds())))
}

func extractRemoteIP(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	if ip, err := netip.ParseAddr(trimmed); err == nil {
		return ip.WithZone("").Unmap().String()
	}
	return ""
}
