package ratelimit

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginGuardAccountBackoffAndSuccess(t *testing.T) {
	now := time.Unix(1000, 0)
	g := NewLoginGuard(func() time.Time { return now })
	fail := func() (bool, int) {
		t.Helper()
		a, retry := g.Begin(" Alice@Example.Test ", "192.0.2.1")
		if a == nil {
			t.Fatalf("begin denied for %ds", retry)
		}
		return a.Fail()
	}
	for range 4 {
		if ok, retry := fail(); !ok || retry != 0 {
			t.Fatal("locked before five failures")
		}
	}
	for _, wait := range []int{30, 60, 120, 300, 900, 900} {
		if ok, retry := fail(); ok || retry != wait {
			t.Fatalf("failure outcome = %v, %d; want denied for %ds", ok, retry, wait)
		}
		if a, retry := g.Begin("alice@example.test", "192.0.2.2"); a != nil || retry != wait {
			t.Fatal("account lock must apply across IPs and email spelling")
		}
		now = now.Add(time.Duration(wait) * time.Second)
	}
	a, _ := g.Begin("alice@example.test", "192.0.2.1")
	if a == nil {
		t.Fatal("account lock did not expire")
	}
	a.Success()
	if ok, retry := fail(); !ok || retry != 0 {
		t.Fatal("success did not clear the account counter")
	}
}

func TestLoginGuardIPLimitAndInflightReservations(t *testing.T) {
	now := time.Unix(1000, 0)
	g := NewLoginGuard(func() time.Time { return now })
	for i := 0; i < 15; i++ {
		a, retry := g.Begin(fmt.Sprintf("user-%d@example.test", i), "::ffff:192.0.2.1")
		if a == nil {
			t.Fatalf("IP locked before 15 failures: %d", retry)
		}
		a.Fail()
	}
	if a, retry := g.Begin("other@example.test", "192.0.2.1"); a != nil || retry != 300 {
		t.Fatalf("IP outcome = %v, %d; want denied for 300s", a, retry)
	}
	now = now.Add(5 * time.Minute)
	for i := 1; i <= 5; i++ {
		a, retry := g.Begin("other@example.test", fmt.Sprintf("192.0.2.%d", i))
		if a == nil {
			t.Fatalf("reservation %d denied: %d", i, retry)
		}
		defer a.Cancel()
	}
	if a, retry := g.Begin("other@example.test", "192.0.2.9"); a != nil || retry < 1 {
		t.Fatal("concurrent checks bypassed account admission limit")
	}
}

func TestLoginGuardTTLAndLRUBounds(t *testing.T) {
	now := time.Unix(1000, 0)
	g := NewLoginGuard(func() time.Time { return now })
	g.capacity = 6
	fail := func(email string, ip string) {
		t.Helper()
		a, _ := g.Begin(email, ip)
		if a == nil {
			t.Fatal("unexpected denial")
		}
		a.Fail()
	}
	for range 4 {
		fail("keep@example.test", "192.0.2.1")
	}
	for i := 2; i < 10; i++ {
		fail(fmt.Sprintf("user-%d@example.test", i), fmt.Sprintf("192.0.2.%d", i))
		if len(g.entries) > g.capacity {
			t.Fatal("login guard exceeded capacity")
		}
		a, _ := g.Begin("keep@example.test", "192.0.2.1")
		if a == nil {
			t.Fatal("hot entry denied")
		}
		a.Cancel()
	}
	a, _ := g.Begin("keep@example.test", "192.0.2.1")
	if ok, retry := a.Fail(); ok || retry != 30 {
		t.Fatal("LRU evicted a recently used account")
	}
	now = now.Add(30 * time.Minute)
	fail("keep@example.test", "192.0.2.1")
	if len(g.entries) != 2 {
		t.Fatalf("idle entries were retained: %d", len(g.entries))
	}
}
