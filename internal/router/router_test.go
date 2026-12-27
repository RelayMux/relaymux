package router

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func openRouterFixture(t *testing.T) (*store.Store, *Router, domain.Model, []domain.RouteWithProvider) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	p1, err := st.CreateProvider(ctx, domain.Provider{Name: "p1", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://p1.example.test", MaxConcurrency: 2, Enabled: true})
	if err != nil {
		t.Fatalf("CreateProvider p1: %v", err)
	}
	p2, err := st.CreateProvider(ctx, domain.Provider{Name: "p2", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://p2.example.test", MaxConcurrency: 2, Enabled: true})
	if err != nil {
		t.Fatalf("CreateProvider p2: %v", err)
	}
	m, err := st.UpsertModel(ctx, domain.Model{
		ID:              "claude-sonnet-4-6",
		Modality:        domain.ModalityLLM,
		RoutingStrategy: domain.RoutingFailover,
		StickyEnabled:   true,
		StickyTTLSec:    600,
		Enabled:         true,
	})
	if err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: p1.ID, UpstreamModel: "up-1", Priority: 10, Weight: 70, Zone: "cn", Enabled: true}); err != nil {
		t.Fatalf("CreateRoute 1: %v", err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: p2.ID, UpstreamModel: "up-2", Priority: 20, Weight: 30, Zone: "us", Enabled: true}); err != nil {
		t.Fatalf("CreateRoute 2: %v", err)
	}
	routes, err := st.ListRoutesForModel(ctx, m.ID, false)
	if err != nil {
		t.Fatalf("ListRoutesForModel: %v", err)
	}
	return st, New(st), m, routes
}

func TestFailoverZoneStickyRecoveryAndCircuitBreaker(t *testing.T) {
	ctx := context.Background()
	_, rt, m, _ := openRouterFixture(t)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	rt.nowFn = func() time.Time { return now }

	sess := ExtractSessionHash(http.Header{"X-Session-Id": []string{"conv-1"}}, "", "", "key_1")

	// Default failover selects P10 (p1) first.
	cands, err := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess})
	if err != nil || len(cands) != 2 || cands[0].Provider.Name != "p1" {
		t.Fatalf("initial failover order unexpected: %+v err=%v", cands, err)
	}

	// X-RelayMux-Zone: us elevates p2 ahead of p1.
	candsUS, err := rt.SelectCandidates(ctx, SelectRequest{Model: m, Zone: "us"})
	if err != nil || candsUS[0].Provider.Name != "p2" {
		t.Fatalf("zone=us expected p2 first, got %+v err=%v", candsUS, err)
	}

	// Trip p1 with 429 Retry-After: 45 -> p2 becomes primary and gets sticky-bound temporarily.
	rt.RecordFailure(ctx, cands[0].Provider, 429, "45", nil)
	candsAfter429, err := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess})
	if err != nil || candsAfter429[0].Provider.Name != "p2" || !candsAfter429[1].IsCooling {
		t.Fatalf("expected p2 healthy first and p1 cooling second, got %+v", candsAfter429)
	}
	rt.RecordSuccess(ctx, candsAfter429[0], m, sess)

	// Still cooling at +30s (Retry-After was 45s).
	now = now.Add(30 * time.Second)
	cands30, _ := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess})
	if cands30[0].Provider.Name != "p2" {
		t.Fatalf("expected p1 still in 45s Retry-After cooldown at +30s")
	}

	// At +46s p1 recovers -> failover MUST drop stale backup sticky lock and return to P10 p1!
	now = now.Add(16 * time.Second)
	candsRecovered, _ := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess})
	if candsRecovered[0].Provider.Name != "p1" {
		t.Fatalf("failover failed to evict stale backup sticky lock on primary recovery: got %s", candsRecovered[0].Provider.Name)
	}

	// Provider concurrency saturation skips saturated provider cleanly.
	s1 := rt.AcquireProviderSlot(candsRecovered[0].Provider.ID, 1)
	if s1 == nil {
		t.Fatal("expected first slot to succeed")
	}
	if s2 := rt.AcquireProviderSlot(candsRecovered[0].Provider.ID, 1); s2 != nil {
		t.Fatal("expected second slot to be rejected at cap=1")
	}
	s1()
	if s3 := rt.AcquireProviderSlot(candsRecovered[0].Provider.ID, 1); s3 == nil {
		t.Fatal("expected slot to re-acquire after release")
	} else {
		s3()
	}
}

func TestWeightedDistributionRespectsWeights(t *testing.T) {
	ctx := context.Background()
	st, rt, m, _ := openRouterFixture(t)
	m.RoutingStrategy = domain.RoutingWeighted
	m.StickyEnabled = false
	_, _ = st.UpsertModel(ctx, m)

	// Deterministic sweep across [0, 1) to prove 70/30 weight split without RNG flakiness.
	p1Count := 0
	p2Count := 0
	for i := 0; i < 100; i++ {
		f := float64(i) / 100.0
		rt.randFloat = func() float64 { return f }
		cands, err := rt.SelectCandidates(ctx, SelectRequest{Model: m})
		if err != nil {
			t.Fatalf("SelectCandidates: %v", err)
		}
		if cands[0].Provider.Name == "p1" {
			p1Count++
		} else {
			p2Count++
		}
	}
	if p1Count != 70 || p2Count != 30 {
		t.Fatalf("weighted distribution = (%d, %d), want (70, 30)", p1Count, p2Count)
	}
}

func TestRecordFailureEvictsProviderStickyEntries(t *testing.T) {
	ctx := context.Background()
	st, rt, m, _ := openRouterFixture(t)
	m.RoutingStrategy = domain.RoutingWeighted
	if _, err := st.UpsertModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rt.nowFn = func() time.Time { return now }
	rt.randFloat = func() float64 { return 0.9 } // normally picks p2 when no sticky lock exists

	sess1 := ExtractSessionHash(http.Header{"X-Session-Id": []string{"s-p1"}}, "", "", "key_1")
	sess2 := ExtractSessionHash(http.Header{"X-Session-Id": []string{"s-p2"}}, "", "", "key_1")

	cands, err := rt.SelectCandidates(ctx, SelectRequest{Model: m})
	if err != nil || len(cands) != 2 {
		t.Fatalf("SelectCandidates: %+v %v", cands, err)
	}
	var p1Cand, p2Cand Candidate
	for _, c := range cands {
		if c.Provider.Name == "p1" {
			p1Cand = c
		} else {
			p2Cand = c
		}
	}

	rt.RecordSuccess(ctx, p1Cand, m, sess1)
	rt.RecordSuccess(ctx, p2Cand, m, sess2)

	// Confirm sess1 is sticky-pinned to p1 despite randFloat favoring p2.
	pinned, err := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess1})
	if err != nil || pinned[0].Provider.ID != p1Cand.Provider.ID {
		t.Fatalf("expected sess1 sticky on p1, got %+v %v", pinned, err)
	}

	// Failure on p1 must both cool p1 and evict its sticky entries, leaving p2's sticky intact.
	rt.RecordFailure(ctx, p1Cand.Provider, http.StatusBadGateway, "", nil)
	rt.mu.Lock()
	_, p1StillSticky := rt.sticky[m.ID+":"+sess1]
	_, p2StillSticky := rt.sticky[m.ID+":"+sess2]
	rt.mu.Unlock()
	if p1StillSticky || !p2StillSticky {
		t.Fatalf("sticky eviction mismatch: p1StillSticky=%t p2StillSticky=%t", p1StillSticky, p2StillSticky)
	}

	next, err := rt.SelectCandidates(ctx, SelectRequest{Model: m, SessionHash: sess1})
	if err != nil || next[0].Provider.ID != p2Cand.Provider.ID || !next[1].IsCooling {
		t.Fatalf("expected immediate failover to p2 with p1 cooling, got %+v %v", next, err)
	}
}
