package ratelimit

import (
	"container/list"
	"crypto/sha256"
	"strings"
	"sync"
	"time"
)

const (
	loginGuardCapacity   = 10000
	loginGuardIdleTTL    = 30 * time.Minute
	loginAccountFailures = 5
	loginIPFailures      = 15
	loginIPWindow        = 5 * time.Minute
)

var loginLockDurations = [...]time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute}

// LoginGuard limits failed attempts independently by canonical email and client IP.
type LoginGuard struct {
	mu       sync.Mutex
	now      func() time.Time
	capacity int
	entries  map[loginBucketKey]*list.Element
	recent   list.List
}

type loginBucketKey struct {
	digest  [sha256.Size]byte
	account bool
}

type loginBucket struct {
	key        loginBucketKey
	touched    time.Time
	pending    int
	failures   int
	lockedTill time.Time
	ipFailures []time.Time
}

// LoginAttempt reserves space in both failure budgets while authentication is in flight.
// Callers must finish it with Fail, Success, or Cancel. Cancel is safe to defer.
type LoginAttempt struct {
	guard       *LoginGuard
	account, ip *list.Element
	finished    bool
}

func NewLoginGuard(now func() time.Time) *LoginGuard {
	if now == nil {
		now = time.Now
	}
	return &LoginGuard{now: now, capacity: loginGuardCapacity, entries: make(map[loginBucketKey]*list.Element)}
}

// Begin returns a reservation, or nil with a Retry-After value in seconds.
func (g *LoginGuard) Begin(email, clientIP string) (*LoginAttempt, int) {
	accountKey := loginBucketKey{digest: sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email)))), account: true}
	ipKey := loginBucketKey{digest: sha256.Sum256([]byte(extractRemoteIP(clientIP)))}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	g.removeExpired(now)
	account, ip := g.entries[accountKey], g.entries[ipKey]
	if retry := g.retryAfter(account, ip, now, true); retry > 0 {
		return nil, retry
	}
	needed := 0
	if account == nil {
		needed++
	}
	if ip == nil {
		needed++
	}
	for len(g.entries)+needed > g.capacity {
		if !g.evict(account, ip) {
			return nil, 1
		}
	}
	return &LoginAttempt{guard: g, account: g.reserve(account, accountKey, now), ip: g.reserve(ip, ipKey, now)}, 0
}

func (g *LoginGuard) retryAfter(account, ip *list.Element, now time.Time, includePending bool) int {
	retry := 0
	if account != nil {
		b := account.Value.(*loginBucket)
		if wait := b.lockedTill.Sub(now); wait > 0 {
			retry = retrySeconds(wait)
		} else if includePending && b.pending >= max(1, loginAccountFailures-b.failures) {
			retry = 1
		}
	}
	if ip != nil {
		b := ip.Value.(*loginBucket)
		b.ipFailures = recentAttempts(b.ipFailures, now.Add(-loginIPWindow))
		if len(b.ipFailures) >= loginIPFailures {
			retry = max(retry, retrySeconds(b.ipFailures[0].Add(loginIPWindow).Sub(now)))
		} else if includePending && len(b.ipFailures)+b.pending >= loginIPFailures {
			retry = max(retry, 1)
		}
	}
	return retry
}

func (g *LoginGuard) reserve(e *list.Element, key loginBucketKey, now time.Time) *list.Element {
	if e == nil {
		e = g.recent.PushFront(&loginBucket{key: key})
		g.entries[key] = e
	}
	e.Value.(*loginBucket).pending++
	g.touch(e, now)
	return e
}

func (g *LoginGuard) touch(e *list.Element, now time.Time) {
	e.Value.(*loginBucket).touched = now
	g.recent.MoveToFront(e)
}

func (g *LoginGuard) remove(e *list.Element) {
	delete(g.entries, e.Value.(*loginBucket).key)
	g.recent.Remove(e)
}

func (g *LoginGuard) removeExpired(now time.Time) {
	cutoff := now.Add(-loginGuardIdleTTL)
	for e := g.recent.Back(); e != nil; {
		b := e.Value.(*loginBucket)
		if b.touched.After(cutoff) {
			break
		}
		prev := e.Prev()
		if b.pending == 0 {
			g.remove(e)
		}
		e = prev
	}
}

func (g *LoginGuard) evict(account, ip *list.Element) bool {
	for e := g.recent.Back(); e != nil; e = e.Prev() {
		if e != account && e != ip && e.Value.(*loginBucket).pending == 0 {
			g.remove(e)
			return true
		}
	}
	return false
}

// Fail records a rejected credential and reports whether either failure budget is exhausted.
func (a *LoginAttempt) Fail() (allowed bool, retryAfterSec int) {
	g := a.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if a.finished {
		return true, 0
	}
	now := g.now()
	a.release(now)
	account, ip := a.account.Value.(*loginBucket), a.ip.Value.(*loginBucket)
	account.failures = min(account.failures+1, loginAccountFailures+len(loginLockDurations)-1)
	if account.failures >= loginAccountFailures {
		account.lockedTill = now.Add(loginLockDurations[account.failures-loginAccountFailures])
	}
	ip.ipFailures = append(recentAttempts(ip.ipFailures, now.Add(-loginIPWindow)), now)
	retry := g.retryAfter(a.account, a.ip, now, false)
	return retry == 0, retry
}

// Success clears the account backoff and preserves the IP's failure history.
func (a *LoginAttempt) Success() { a.finish(true) }

// Cancel releases the reservation without recording an outcome.
func (a *LoginAttempt) Cancel() { a.finish(false) }

func (a *LoginAttempt) finish(success bool) {
	g := a.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if a.finished {
		return
	}
	a.release(g.now())
	if success {
		account := a.account.Value.(*loginBucket)
		account.failures = 0
		account.lockedTill = time.Time{}
	}
}

func (a *LoginAttempt) release(now time.Time) {
	a.finished = true
	for _, e := range []*list.Element{a.account, a.ip} {
		e.Value.(*loginBucket).pending--
		a.guard.touch(e, now)
	}
}
