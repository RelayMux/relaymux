package store

import (
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestP1TierTrafficCeilingAndProviderShapingStore(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "p1-store-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed two models with different policies and tier overrides.
	if _, err := s.UpsertModel(ctx, domain.Model{
		ID:                "qwen-flash",
		DisplayName:       "Qwen Flash",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"user_max_concurrency":10,"user_rpm_limit":180,"tier_overrides":{"free":{"user_max_concurrency":5,"user_rpm_limit":60},"pro":{"user_max_concurrency":25,"user_rpm_limit":400}}}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertModel(ctx, domain.Model{
		ID:                "claude-opus",
		DisplayName:       "Claude Opus",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"user_max_concurrency":2,"user_rpm_limit":20}`,
		Enabled:           true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertModel(ctx, domain.Model{
		ID:                "disabled-huge",
		DisplayName:       "Disabled Huge",
		Modality:          domain.ModalityLLM,
		TrafficPolicyJSON: `{"user_max_concurrency":999,"user_rpm_limit":9999}`,
		Enabled:           false,
	}); err != nil {
		t.Fatal(err)
	}

	selects, _, _, _ := attachSQLCounter(t, s)

	// Verify exact per-tier ceilings (disabled model excluded, free isolated from pro!).
	freeC, err := s.TierTrafficCeiling(ctx, "free")
	if err != nil || freeC.MaxConcurrency != 5 || freeC.RPMLimit != 60 {
		t.Fatalf("free ceiling = %+v (%v), want conc=5 rpm=60", freeC, err)
	}
	before := selects.Load()
	proC, err := s.TierTrafficCeiling(ctx, "PRO")
	if err != nil || proC.MaxConcurrency != 25 || proC.RPMLimit != 400 {
		t.Fatalf("pro ceiling = %+v (%v), want conc=25 rpm=400", proC, err)
	}
	stdC, err := s.TierTrafficCeiling(ctx, "standard")
	if err != nil || stdC.MaxConcurrency != 10 || stdC.RPMLimit != 180 {
		t.Fatalf("standard ceiling = %+v (%v), want conc=10 rpm=180", stdC, err)
	}
	if got := selects.Load() - before; got != 0 {
		t.Fatalf("cached TierTrafficCeiling lookups used %d SELECTs, want 0", got)
	}

	// Updating model immediately invalidates hotTierTrafficCeilings.
	m, err := s.GetModel(ctx, "qwen-flash")
	if err != nil {
		t.Fatal(err)
	}
	m.TrafficPolicyJSON = `{"user_max_concurrency":12,"user_rpm_limit":200}`
	if _, err := s.UpsertModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	updatedStd, err := s.TierTrafficCeiling(ctx, "standard")
	if err != nil || updatedStd.MaxConcurrency != 12 || updatedStd.RPMLimit != 200 {
		t.Fatalf("ceiling stale after UpsertModel: %+v %v", updatedStd, err)
	}

	// Provider shaping persistence round-trip including ListRoutesForModel join.
	prov, err := s.CreateProvider(ctx, domain.Provider{
		Name:           "p1-shaped-prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        "https://shaped.example.test",
		MaxConcurrency: 8,
		RPMLimit:       120,
		TPMLimit:       500000,
		MaxQueueWaitMs: 2500,
		MaxQueueDepth:  16,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if prov.RPMLimit != 120 || prov.TPMLimit != 500000 || prov.MaxQueueWaitMs != 2500 || prov.MaxQueueDepth != 16 {
		t.Fatalf("CreateProvider lost shaping fields: %+v", prov)
	}
	if _, err := s.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "qwen-flash", ProviderID: prov.ID, UpstreamModel: "qwen", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	routes, err := s.ListRoutesForModel(ctx, "qwen-flash", false)
	if err != nil || len(routes) != 1 || routes[0].Provider.RPMLimit != 120 || routes[0].Provider.TPMLimit != 500000 ||
		routes[0].Provider.MaxQueueWaitMs != 2500 || routes[0].Provider.MaxQueueDepth != 16 {
		t.Fatalf("ListRoutesForModel lost provider shaping fields: %+v %v", routes, err)
	}
}
