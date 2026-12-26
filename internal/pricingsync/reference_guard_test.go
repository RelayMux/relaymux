package pricingsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestLiteLLMCacheWriteAndBindableSources(t *testing.T) {
	sources := ReferenceSources()
	if len(sources) != 2 {
		t.Fatalf("expected 2 reference sources, got %d", len(sources))
	}
	for _, s := range sources {
		if !s.Bindable {
			t.Errorf("expected source %s to be bindable", s.ID)
		}
		if s.ID == domain.PriceSourceOpenAIStandard && !s.Official {
			t.Errorf("expected %s to remain official", s.ID)
		}
		if s.ID == domain.PriceSourceLiteLLM && s.Official {
			t.Errorf("expected %s to remain non-official", s.ID)
		}
	}

	raw := []byte(`{
		"anthropic/claude-sonnet-4-6": {
			"litellm_provider": "anthropic",
			"mode": "chat",
			"input_cost_per_token": 0.000003,
			"output_cost_per_token": 0.000015,
			"cache_read_input_token_cost": 0.0000003,
			"cache_creation_input_token_cost": 0.00000375
		},
		"bad-neg": {
			"litellm_provider": "openai",
			"mode": "chat",
			"input_cost_per_token": -0.000002,
			"output_cost_per_token": 0.000004
		}
	}`)
	rows, err := parseLiteLLMDiscovery(raw)
	if err != nil {
		t.Fatalf("parseLiteLLMDiscovery: %v", err)
	}
	var gotCacheWrite, gotNeg bool
	for _, r := range rows {
		if r.Region != "global" || r.ServiceTier != "standard" {
			t.Errorf("expected Region=global ServiceTier=standard on %+v", r)
		}
		if r.Model == "anthropic/claude-sonnet-4-6" && r.Meter == "cache_write_tokens" {
			gotCacheWrite = true
			if r.State != "priced" {
				t.Fatalf("expected priced cache_write_tokens, got %+v", r)
			}
			micro, ok := priceToMicroPer1M(r)
			if !ok || micro != 3_750_000 {
				t.Fatalf("expected 3750000 micro/1M cache write, got %d (ok=%v)", micro, ok)
			}
		}
		if r.Model == "bad-neg" && r.Meter == "input_tokens" {
			gotNeg = true
			if r.State != "unsupported" || r.Raw != "-0.000002" {
				t.Fatalf("expected unsupported with raw negative preserved, got %+v", r)
			}
		}
	}
	if !gotCacheWrite || !gotNeg {
		t.Fatalf("missing expected rows: cacheWrite=%v neg=%v", gotCacheWrite, gotNeg)
	}
}

func TestUnifiedCatalogMergePriorityAndResellerDedup(t *testing.T) {
	official := []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Region: "global", ServiceTier: "standard", Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 2_600_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Region: "global", ServiceTier: "standard", Modality: "text", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 10_400_000, Basis: 1_000_000},
	}
	litellm := []domain.ReferencePrice{
		// Should be shadowed by official
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "openai/gpt-4o", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 2_500_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "openai/gpt-4o", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 10_000_000, Basis: 1_000_000},
		// Direct anthropic vs openrouter reseller — direct MUST win
		{ReferenceKey: domain.ReferenceKey{Vendor: "openrouter", Model: "openrouter/anthropic/claude-sonnet-4-6", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 3_900_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openrouter", Model: "openrouter/anthropic/claude-sonnet-4-6", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 19_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "anthropic/claude-sonnet-4-6", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 3_100_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "anthropic/claude-sonnet-4-6", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 15_500_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "anthropic/claude-sonnet-4-6", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "cache_write_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 3_875_000, Basis: 1_000_000},
		// Bedrock-only model remains discoverable
		{ReferenceKey: domain.ReferenceKey{Vendor: "bedrock", Model: "bedrock/nova-pro", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 800_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "bedrock", Model: "bedrock/nova-pro", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 3_200_000, Basis: 1_000_000},
		// Gemini vendor normalizes to google
		{ReferenceKey: domain.ReferenceKey{Vendor: "gemini", Model: "gemini/gemini-2.5-pro", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 1_300_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "gemini", Model: "gemini/gemini-2.5-pro", Region: "global", ServiceTier: "standard", Modality: "chat", Meter: "output_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 10_500_000, Basis: 1_000_000},
	}

	catalog := MergeUnifiedCatalog("prv_off", official, "prv_llm", litellm, BuiltinFallbackSnapshot())
	byName := make(map[string]domain.UnifiedReferenceModel, len(catalog))
	for _, m := range catalog {
		byName[m.ReferenceModel] = m
	}

	if got := byName["gpt-4o"]; got.SourceLabel != "official" || got.InputMicroPer1M != 2_600_000 || got.VersionID != "prv_off" {
		t.Fatalf("official must override litellm/fallback for gpt-4o: %+v", got)
	}
	if got := byName["claude-sonnet-4-6"]; got.SourceLabel != "litellm" || got.Vendor != "anthropic" || got.InputMicroPer1M != 3_100_000 || got.CacheWriteMicroPer1M != 3_875_000 {
		t.Fatalf("direct anthropic must override openrouter and fallback: %+v", got)
	}
	if got := byName["gemini-2.5-pro"]; got.SourceLabel != "litellm" || got.Vendor != "google" || got.InputMicroPer1M != 1_300_000 {
		t.Fatalf("gemini litellm must normalize to google and override fallback: %+v", got)
	}
	if got := byName["deepseek-chat"]; got.SourceLabel != "fallback" || got.InputMicroPer1M != 270_000 {
		t.Fatalf("deepseek-chat must fall back to builtin snapshot: %+v", got)
	}
	if got := byName["nova-pro"]; got.SourceLabel != "litellm" || got.Vendor != "bedrock" {
		t.Fatalf("reseller-only model should remain visible: %+v", got)
	}
}

func TestMatchAndSearchReferenceCatalog(t *testing.T) {
	catalog := BuiltinFallbackSnapshot()
	cases := []struct {
		query string
		want  string
	}{
		{"gpt-5.2", "gpt-5.2"},
		{"claude-sonnet-4.6", "claude-sonnet-4-6"},
		{"gemini-2.5-pro", "gemini-2.5-pro"},
		{"deepseek-chat", "deepseek-chat"},
		{"openai/gpt-4o-2024-11-20", "gpt-4o"},
		{"gpt-4o-mini", "gpt-4o-mini"},
		{"anthropic/claude-3-7-sonnet-latest", "claude-3-7-sonnet-20250219"},
	}
	for _, tc := range cases {
		got, ok := MatchReferenceModel(tc.query, catalog)
		if !ok || got.ReferenceModel != tc.want {
			t.Errorf("MatchReferenceModel(%q) = (%q, %v), want %q", tc.query, got.ReferenceModel, ok, tc.want)
		}
	}
	if _, ok := MatchReferenceModel("nonexistent-model-xyz", catalog); ok {
		t.Fatal("expected unmatched model to return false")
	}

	googlePage, total := SearchReferenceCatalog(catalog, "", "gemini", 0, 2)
	if total != 3 || len(googlePage) != 2 {
		t.Fatalf("SearchReferenceCatalog(vendor=gemini): total=%d len=%d", total, len(googlePage))
	}
	page2, total2 := SearchReferenceCatalog(catalog, "claude", "anthropic", 2, 3)
	if total2 != 7 || len(page2) != 3 {
		t.Fatalf("SearchReferenceCatalog(claude): total=%d len=%d", total2, len(page2))
	}
}

func TestEvaluateReferenceGuardrails(t *testing.T) {
	mk := func(model, meter string, priceMicro, basis int64) domain.ReferencePrice {
		return domain.ReferencePrice{
			ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: model, Region: "global", ServiceTier: "standard", Modality: "text", Meter: meter, Unit: "token", Currency: domain.USD},
			State:        "priced",
			PriceMicro:   priceMicro,
			Basis:        basis,
		}
	}

	base := []domain.ReferencePrice{
		mk("gpt-4o", "input_tokens", 2_000_000, 1_000_000),
		mk("gpt-4o", "output_tokens", 8_000_000, 1_000_000),
		mk("gpt-4.1", "input_tokens", 2_000_000, 1_000_000),
		mk("gpt-4.1", "output_tokens", 8_000_000, 1_000_000),
		mk("sample-free", "input_tokens", 0, 1_000_000),
		mk("model:free", "output_tokens", 0, 1_000_000),
	}

	t.Run("exact_50pct_boundary_passes", func(t *testing.T) {
		cand := []domain.ReferencePrice{
			mk("gpt-4o", "input_tokens", 3_000_000, 1_000_000),  // +50% exact
			mk("gpt-4o", "output_tokens", 4_000_000, 1_000_000), // -50% exact
			mk("gpt-4.1", "input_tokens", 2_000_000, 1_000_000),
			mk("gpt-4.1", "output_tokens", 8_000_000, 1_000_000),
			mk("sample-free", "input_tokens", 0, 1_000_000),
			mk("model:free", "output_tokens", 0, 1_000_000),
		}
		if res := EvaluateReferenceGuardrails(base, cand, map[string]bool{"gpt-4o": true}); res.Tripped {
			t.Fatalf("expected exact ±50%% and unbound free models to pass, got %+v", res)
		}
	})

	t.Run("spike_up_and_down_60pct_trip", func(t *testing.T) {
		cand := []domain.ReferencePrice{
			mk("gpt-4o", "input_tokens", 3_200_000, 1_000_000),  // +60%
			mk("gpt-4o", "output_tokens", 3_200_000, 1_000_000), // -60%
			mk("gpt-4.1", "input_tokens", 2_000_000, 1_000_000),
			mk("gpt-4.1", "output_tokens", 8_000_000, 1_000_000),
			mk("sample-free", "input_tokens", 0, 1_000_000),
			mk("model:free", "output_tokens", 0, 1_000_000),
		}
		res := EvaluateReferenceGuardrails(base, cand, nil)
		if !res.Tripped || len(res.Alerts) != 2 {
			t.Fatalf("expected 2 spike alerts, got %+v", res)
		}
		for _, a := range res.Alerts {
			if a.Kind != BreakerKindPriceSpike {
				t.Errorf("expected %s, got %+v", BreakerKindPriceSpike, a)
			}
		}
	})

	t.Run("non_positive_zero_negative_and_bound_trip", func(t *testing.T) {
		negRaw := mk("gpt-4.1", "input_tokens", 0, 1_000_000)
		negRaw.State = "unsupported"
		negRaw.Raw = "-0.00001"
		cand := []domain.ReferencePrice{
			mk("gpt-4o", "input_tokens", 0, 1_000_000), // positive dropped to 0
			mk("gpt-4o", "output_tokens", 8_000_000, 1_000_000),
			negRaw, // negative raw
			mk("gpt-4.1", "output_tokens", 8_000_000, 1_000_000),
			mk("sample-free", "input_tokens", 0, 1_000_000), // now bound!
			mk("model:free", "output_tokens", 0, 1_000_000), // unbound stays allowed
		}
		res := EvaluateReferenceGuardrails(base, cand, map[string]bool{"sample-free": true})
		if !res.Tripped || len(res.Alerts) != 3 {
			t.Fatalf("expected 3 non-positive alerts, got %+v", res)
		}
		for _, a := range res.Alerts {
			if a.Kind != BreakerKindNonPositive {
				t.Errorf("expected %s, got %+v", BreakerKindNonPositive, a)
			}
		}
	})

	t.Run("coverage_drop_30pct_trips_25pct_passes", func(t *testing.T) {
		prev := make([]domain.ReferencePrice, 0, 20)
		for i := range 20 {
			prev = append(prev, mk(fmt.Sprintf("m-%02d", i), "input_tokens", 1_000_000, 1_000_000))
		}
		if res := EvaluateReferenceGuardrails(prev, prev[:15], nil); res.Tripped {
			t.Fatalf("exact 25%% drop should pass, got %+v", res)
		}
		res := EvaluateReferenceGuardrails(prev, prev[:14], nil)
		if !res.Tripped || len(res.Alerts) != 1 || res.Alerts[0].Kind != BreakerKindCoverageDrop {
			t.Fatalf("30%% drop should trip coverage_drop, got %+v", res)
		}
	})

	t.Run("alert_list_capped_at_50", func(t *testing.T) {
		prev := make([]domain.ReferencePrice, 0, 60)
		cand := make([]domain.ReferencePrice, 0, 60)
		for i := range 60 {
			name := fmt.Sprintf("m-%02d", i)
			prev = append(prev, mk(name, "input_tokens", 1_000_000, 1_000_000))
			cand = append(cand, mk(name, "input_tokens", 2_000_000, 1_000_000))
		}
		res := EvaluateReferenceGuardrails(prev, cand, nil)
		if !res.Tripped || len(res.Alerts) != MaxBreakerAlerts || !strings.Contains(res.Reason, "60 alerts") {
			t.Fatalf("expected alerts capped at 50 with total summary, got len=%d reason=%q", len(res.Alerts), res.Reason)
		}
	})
}

func TestReferenceRefreshGuardrailsAutoSyncAndFallback(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-guard"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Cold-start offline catalog returns builtin fallback snapshot.
	cold, err := ResolveUnifiedCatalog(ctx, st)
	if err != nil || len(cold) != len(BuiltinFallbackModels) {
		t.Fatalf("expected builtin fallback on cold start, got len=%d err=%v", len(cold), err)
	}
	for _, m := range cold {
		if m.SourceLabel != "fallback" {
			t.Fatalf("expected fallback source label on cold start, got %+v", m)
		}
	}

	svc := NewService(st, nil)
	logger := slog.New(slog.DiscardHandler)
	src, err := FindReferenceSource(domain.PriceSourceLiteLLM)
	if err != nil {
		t.Fatal(err)
	}

	buildFeed := func(gpt4oInput float64, claudeInput float64, dropThird bool, negative bool) string {
		third := `,"deepseek-chat":{"litellm_provider":"deepseek","mode":"chat","input_cost_per_token":0.00000027,"output_cost_per_token":0.0000011}`
		if dropThird {
			third = ""
		}
		if negative {
			claudeInput = -0.000003
		}
		return fmt.Sprintf(`{
			"gpt-4o":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":%.9f,"output_cost_per_token":0.00001},
			"anthropic/claude-sonnet-4-6":{"litellm_provider":"anthropic","mode":"chat","input_cost_per_token":%.9f,"output_cost_per_token":0.000015,"cache_creation_input_token_cost":0.00000375}%s
		}`, gpt4oInput, claudeInput, third)
	}

	status := http.StatusOK
	body := buildFeed(0.0000025, 0.000003, false, false)
	etag := `"v1"`
	offline := false
	activeCalls := 0
	var lastActiveVer string
	onActive := func(_ context.Context, sourceID, versionID string) {
		if sourceID != src.ID {
			t.Errorf("unexpected onActive source %s", sourceID)
		}
		activeCalls++
		lastActiveVer = versionID
	}

	client := referenceClientFunc(func(r *http.Request, opts egress.RequestOptions) (*http.Response, error) {
		if offline {
			return nil, errors.New("network unreachable")
		}
		return &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Etag": []string{etag}},
		}, nil
	})

	// 1. Initial sync activates v1 and triggers onActive.
	r1, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || r1.Status != "applied" || r1.ActiveID == "" || activeCalls != 1 {
		t.Fatalf("initial sync failed: res=%+v err=%v calls=%d", r1, err, activeCalls)
	}
	v1 := r1.ActiveID

	// 2. HTTP 304 skips recalculation and does NOT trigger onActive.
	status = http.StatusNotModified
	r304, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || r304.Status != "unchanged" || r304.ActiveID != v1 || activeCalls != 1 {
		t.Fatalf("304 check failed: res=%+v err=%v calls=%d", r304, err, activeCalls)
	}

	// 3. HTTP 200 with identical content hash (new ETag) skips recalculation.
	status, etag = http.StatusOK, `"v1-new-etag"`
	rHash, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || rHash.Status != "unchanged" || rHash.ActiveID != v1 || activeCalls != 1 {
		t.Fatalf("hash skip failed: res=%+v err=%v calls=%d", rHash, err, activeCalls)
	}

	// 4. Normal +15% update auto-applies and triggers onActive.
	body, etag = buildFeed(0.000002875, 0.000003, false, false), `"v2"`
	r2, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || r2.Status != "applied" || r2.ActiveID == v1 || activeCalls != 2 || lastActiveVer != r2.ActiveID {
		t.Fatalf("normal +15%% update failed: res=%+v err=%v calls=%d", r2, err, activeCalls)
	}
	v2 := r2.ActiveID

	// 5. Spike (+60%) trips breaker, parks pending version, preserves active v2, skips onActive.
	body, etag = buildFeed(0.0000046, 0.000003, false, false), `"v3-spike"`
	rSpike, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || rSpike.Status != "tripped" || !rSpike.BreakerTripped || rSpike.ActiveID != v2 || rSpike.PendingID == "" || activeCalls != 2 {
		t.Fatalf("spike breaker failed: res=%+v err=%v calls=%d", rSpike, err, activeCalls)
	}

	// ResolveUnifiedCatalog must still serve active v2 (NOT tripped pending version!).
	cat, err := ResolveUnifiedCatalog(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cat {
		if m.ReferenceModel == "gpt-4o" && (m.SourceLabel != "litellm" || m.InputMicroPer1M != 2_875_000 || m.VersionID != v2) {
			t.Fatalf("catalog leaked tripped version or dropped active v2: %+v", m)
		}
	}

	// 6. Negative price trips breaker and preserves active v2.
	body, etag = buildFeed(0.000002875, 0.000003, false, true), `"v4-neg"`
	rNeg, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || rNeg.Status != "tripped" || rNeg.ActiveID != v2 || activeCalls != 2 {
		t.Fatalf("negative breaker failed: res=%+v err=%v calls=%d", rNeg, err, activeCalls)
	}

	// 7. Coverage drop (>25%) trips breaker and preserves active v2.
	body, etag = buildFeed(0.000002875, 0.000003, true, false), `"v5-drop"`
	rDrop, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || rDrop.Status != "tripped" || rDrop.ActiveID != v2 || activeCalls != 2 {
		t.Fatalf("coverage drop breaker failed: res=%+v err=%v calls=%d", rDrop, err, activeCalls)
	}

	// 8. Upstream reverts to active v2 -> auto-clears tripped breaker.
	body, etag = buildFeed(0.000002875, 0.000003, false, false), `"v2-reverted"`
	rRevert, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if err != nil || rRevert.ActiveID != v2 || rRevert.PendingID != "" || rRevert.BreakerTripped || activeCalls != 2 {
		t.Fatalf("revert should clear tripped breaker: res=%+v err=%v calls=%d", rRevert, err, activeCalls)
	}
	revertedState, err := st.ReferenceSource(ctx, src.ID)
	if err != nil || revertedState.BreakerStatus != domain.BreakerStatusNormal || revertedState.ActiveVersionID != v2 {
		t.Fatalf("persisted state after revert invalid: %+v err=%v", revertedState, err)
	}

	// 9. Network failure preserves active v2.
	offline = true
	rOffline, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if !errors.Is(err, domain.ErrUpstreamUnavailable) || rOffline.Status != "failed" || rOffline.ActiveID != v2 || activeCalls != 2 {
		t.Fatalf("offline failure did not preserve active v2: res=%+v err=%v calls=%d", rOffline, err, activeCalls)
	}
	afterOffline, err := st.ReferenceSource(ctx, src.ID)
	if err != nil || afterOffline.ActiveVersionID != v2 || afterOffline.LastError == "" {
		t.Fatalf("persisted state after offline failure invalid: %+v err=%v", afterOffline, err)
	}

	// 10. HTTP 500 preserves active v2.
	offline, status = false, http.StatusInternalServerError
	r500, err := svc.refreshReferenceDetailed(ctx, client, src, true, logger, nil, onActive)
	if !errors.Is(err, domain.ErrUpstreamUnavailable) || r500.Status != "failed" || r500.ActiveID != v2 || activeCalls != 2 {
		t.Fatalf("HTTP 500 did not preserve active v2: res=%+v err=%v calls=%d", r500, err, activeCalls)
	}
}

func TestRefreshAllReferencesRunsBothSources(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-all"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := NewService(st, egress.NewPool(egress.Options{}))
	// Override nil client path only indirectly? Verify RefreshAllReferences handles unknown/unreachable gracefully via short canceled ctx.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	results, err := svc.RefreshAllReferences(cancelCtx, slog.New(slog.DiscardHandler), nil, nil)
	if err == nil {
		t.Fatal("expected canceled context error")
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
}

func TestScheduledRefreshObserverAndPrefixedBoundModel(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-sched"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	actor := domain.Actor{UserID: "admin"}
	src, err := FindReferenceSource(domain.PriceSourceLiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetReferenceSourceEnabled(ctx, actor, src.ID, true); err != nil {
		t.Fatal(err)
	}

	// Bind a model with a vendor-prefixed reference_model.
	if _, _, err := st.UpsertModelWithReferencePricing(ctx,
		domain.Model{
			ID: "site-sonnet", BillingMode: domain.BillingPerToken,
			InputMicroPer1M: 3_000_000, OutputMicroPer1M: 15_000_000,
			Enabled: true, VisibleInStorefront: true,
		},
		&domain.ModelReferencePricing{
			PricingMode:    domain.ReferencePricingModeFollow,
			ReferenceModel: "anthropic/claude-sonnet-4-6",
			MultiplierPPM:  domain.DefaultMultiplierPPM,
		},
	); err != nil {
		t.Fatal(err)
	}

	svc := NewService(st, nil)
	logger := slog.New(slog.DiscardHandler)

	// Compile-time + smoke check: RunReferences accepts 4th ReferenceActiveObserver argument.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	var unusedObs ReferenceActiveObserver = func(context.Context, string, string) {}
	svc.RunReferences(canceledCtx, logger, nil, unusedObs)

	var (
		activeCalls int
		gotSource   string
		gotVer      string
	)
	onActive := func(_ context.Context, sourceID, versionID string) {
		activeCalls++
		gotSource = sourceID
		gotVer = versionID
	}

	body := `{"claude-sonnet-4-6":{"litellm_provider":"anthropic","mode":"chat","input_cost_per_token":0.000003,"output_cost_per_token":0.000015}}`
	client := referenceClientFunc(func(r *http.Request, _ egress.RequestOptions) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Etag": []string{`"sched-1"`}},
		}, nil
	})

	// 1. Scheduled (manual=false) refresh invokes onActive when a valid version activates.
	res, err := svc.refreshReferenceDetailed(ctx, client, src, false, logger, nil, onActive)
	if err != nil || res.Status != "applied" || activeCalls != 1 || gotSource != src.ID || gotVer != res.ActiveID {
		t.Fatalf("scheduled refresh did not invoke onActive: res=%+v err=%v calls=%d source=%q ver=%q", res, err, activeCalls, gotSource, gotVer)
	}

	// 2. Vendor-prefixed binding ("anthropic/claude-sonnet-4-6") catches bare feed model ("claude-sonnet-4-6") dropping to 0.
	// Also verify zero input on a fresh baseline trips via boundModels lookup (not only positive->0).
	st2, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-bound"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	if _, _, err := st2.UpsertModelWithReferencePricing(ctx,
		domain.Model{
			ID: "site-sonnet-zero", BillingMode: domain.BillingPerToken,
			InputMicroPer1M: 3_000_000, OutputMicroPer1M: 15_000_000,
			Enabled: true, VisibleInStorefront: true,
		},
		&domain.ModelReferencePricing{
			PricingMode:    domain.ReferencePricingModeFollow,
			ReferenceModel: "anthropic/claude-sonnet-4-6",
			MultiplierPPM:  domain.DefaultMultiplierPPM,
		},
	); err != nil {
		t.Fatal(err)
	}
	svc2 := NewService(st2, nil)
	zeroBody := `{"claude-sonnet-4-6":{"litellm_provider":"anthropic","mode":"chat","input_cost_per_token":0,"output_cost_per_token":0.000015}}`
	zeroClient := referenceClientFunc(func(r *http.Request, _ egress.RequestOptions) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(zeroBody)),
			Header:     http.Header{"Etag": []string{`"zero-1"`}},
		}, nil
	})
	zeroCalls := 0
	resZero, err := svc2.refreshReferenceDetailed(ctx, zeroClient, src, true, logger, nil, func(context.Context, string, string) {
		zeroCalls++
	})
	if err != nil || resZero.Status != "tripped" || !resZero.BreakerTripped || zeroCalls != 0 {
		t.Fatalf("prefixed binding must trip on bare zero-price feed model: res=%+v err=%v calls=%d", resZero, err, zeroCalls)
	}
	if len(resZero.BreakerAlerts) != 1 || resZero.BreakerAlerts[0].Kind != BreakerKindNonPositive || resZero.BreakerAlerts[0].Model != "claude-sonnet-4-6" {
		t.Fatalf("unexpected breaker alert for prefixed binding: %+v", resZero.BreakerAlerts)
	}

	// 3. ResolveUnifiedCatalog propagates non-ErrNotFound context/DB errors.
	if _, err := ResolveUnifiedCatalog(canceledCtx, st); err == nil || errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ResolveUnifiedCatalog to propagate canceled context error, got %v", err)
	}
}
