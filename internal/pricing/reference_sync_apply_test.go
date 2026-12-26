package pricing

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestReferenceComputeFollowedRetailPricesUSDAndCNY(t *testing.T) {
	now := time.Now().UTC()
	ref := domain.UnifiedReferenceModel{
		ReferenceModel:       "claude-sonnet-4-6",
		Vendor:               "anthropic",
		SourceID:             domain.PriceSourceLiteLLM,
		SourceLabel:          "litellm",
		InputMicroPer1M:      3_000_000,
		OutputMicroPer1M:     15_000_000,
		CacheReadMicroPer1M:  300_000,
		CacheWriteMicroPer1M: 3_750_000,
		Currency:             domain.USD,
	}

	// USD 1.0x exact
	usd1, err := ComputeFollowedRetailPrices(ref, 1_000_000, domain.USD, domain.FXQuote{}, now)
	if err != nil {
		t.Fatalf("USD 1.0x failed: %v", err)
	}
	if usd1.InputMicroPer1M != 3_000_000 || usd1.OutputMicroPer1M != 15_000_000 ||
		usd1.CacheReadMicroPer1M != 300_000 || usd1.CacheWriteMicroPer1M != 3_750_000 {
		t.Fatalf("unexpected USD 1.0x prices: %+v", usd1)
	}

	// USD 0.5x exact
	usdHalf, err := ComputeFollowedRetailPrices(ref, 500_000, domain.USD, domain.FXQuote{}, now)
	if err != nil {
		t.Fatalf("USD 0.5x failed: %v", err)
	}
	if usdHalf.InputMicroPer1M != 1_500_000 || usdHalf.OutputMicroPer1M != 7_500_000 ||
		usdHalf.CacheReadMicroPer1M != 150_000 || usdHalf.CacheWriteMicroPer1M != 1_875_000 {
		t.Fatalf("unexpected USD 0.5x prices: %+v", usdHalf)
	}

	// Exact ceiling rounding without float drift: 1 * 1 / 1_000_000 -> rounds up to 1.
	tiny := ref
	tiny.InputMicroPer1M = 1
	tiny.OutputMicroPer1M = 3
	tiny.CacheReadMicroPer1M = 0
	tiny.CacheWriteMicroPer1M = 0
	rounded, err := ComputeFollowedRetailPrices(tiny, 1, domain.USD, domain.FXQuote{}, now)
	if err != nil {
		t.Fatalf("tiny rounding failed: %v", err)
	}
	if rounded.InputMicroPer1M != 1 || rounded.OutputMicroPer1M != 1 || rounded.CacheReadMicroPer1M != 0 {
		t.Fatalf("expected exact ceiling rounding, got %+v", rounded)
	}

	// CNY ledger with valid FX quote: 3_000_000 * 1.2 * 7.25 = 26_100_000.
	fx := domain.FXQuote{
		ID:        "fx_1",
		RatePPM:   7_250_000,
		Source:    "test",
		QuotedAt:  now.Add(-time.Hour),
		FetchedAt: now,
	}
	cny, err := ComputeFollowedRetailPrices(ref, 1_200_000, domain.CNY, fx, now)
	if err != nil {
		t.Fatalf("CNY 1.2x failed: %v", err)
	}
	if cny.InputMicroPer1M != 26_100_000 || cny.OutputMicroPer1M != 130_500_000 ||
		cny.CacheReadMicroPer1M != 2_610_000 || cny.CacheWriteMicroPer1M != 32_625_000 {
		t.Fatalf("unexpected CNY 1.2x prices: %+v", cny)
	}

	// CNY missing FX must error cleanly.
	if _, err := ComputeFollowedRetailPrices(ref, 1_000_000, domain.CNY, domain.FXQuote{}, now); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for missing CNY FX, got %v", err)
	}

	// CNY stale FX must error cleanly.
	staleFX := fx
	staleFX.QuotedAt = now.Add(-72 * time.Hour)
	if _, err := ComputeFollowedRetailPrices(ref, 1_000_000, domain.CNY, staleFX, now); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for stale CNY FX, got %v", err)
	}

	// Negative / zero multiplier guards.
	if _, err := ComputeFollowedRetailPrices(ref, 0, domain.USD, domain.FXQuote{}, now); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero multiplier, got %v", err)
	}
	negRef := ref
	negRef.InputMicroPer1M = -1
	if _, err := ComputeFollowedRetailPrices(negRef, 1_000_000, domain.USD, domain.FXQuote{}, now); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative price, got %v", err)
	}
}

func seedActiveRefVersion(t *testing.T, ctx context.Context, st *store.Store, sourceID, digest string, prices []domain.ReferencePrice) string {
	t.Helper()
	now := time.Now().UTC()
	_, lease, err := st.ClaimReferenceSource(ctx, sourceID, now, time.Minute, true)
	if err != nil {
		t.Fatalf("claim %s: %v", sourceID, err)
	}
	err = st.CompleteReferenceSource(ctx, sourceID, lease, now, now.Add(time.Hour), store.ReferenceCheck{
		Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
		Prices:  prices,
	})
	if err != nil {
		t.Fatalf("complete %s: %v", sourceID, err)
	}
	state, err := st.ReferenceSource(ctx, sourceID)
	if err != nil {
		t.Fatalf("read state %s: %v", sourceID, err)
	}
	return state.ActiveVersionID
}

func TestReferenceReconcileFollowedModelsPriorityAndImmutability(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD, MarginFloorBPS: 1000}); err != nil {
		t.Fatal(err)
	}

	// 1. Cold start offline: follow_reference resolves builtin-fallback snapshot.
	_, _, err = st.UpsertModelWithReferencePricing(ctx, domain.Model{
		ID: "site-gpt-4o", DisplayName: "Site GPT-4o", BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 2_000_000, Enabled: true,
	}, &domain.ModelReferencePricing{
		PricingMode: domain.ReferencePricingModeFollow, ReferenceModel: "gpt-4o", MultiplierPPM: 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.UpsertModelWithReferencePricing(ctx, domain.Model{
		ID: "site-claude", DisplayName: "Site Claude", BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 2_000_000, Enabled: true,
	}, &domain.ModelReferencePricing{
		PricingMode: domain.ReferencePricingModeFollow, ReferenceModel: "claude-sonnet-4-6", MultiplierPPM: 1_500_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = st.UpsertModelWithReferencePricing(ctx, domain.Model{
		ID: "site-fixed", DisplayName: "Site Fixed", BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 9_999_999, OutputMicroPer1M: 19_999_999, Enabled: true,
	}, &domain.ModelReferencePricing{
		PricingMode: domain.ReferencePricingModeFixed, ReferenceModel: "gpt-4o", MultiplierPPM: 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}

	rec, err := ReconcileFollowedModels(ctx, st, actor, "", "", slog.Default())
	if err != nil {
		t.Fatalf("cold-start reconcile failed: %v", err)
	}
	if rec.UpdatedModels != 2 || rec.SkippedFixed != 1 {
		t.Fatalf("unexpected cold-start reconcile result: %+v", rec)
	}
	gpt, _ := st.GetModel(ctx, "site-gpt-4o")
	if gpt.InputMicroPer1M != 2_500_000 || gpt.OutputMicroPer1M != 10_000_000 {
		t.Fatalf("expected builtin fallback gpt-4o prices, got %+v", gpt)
	}
	gptRef, _ := st.GetModelReferencePricing(ctx, "site-gpt-4o")
	if gptRef.ResolvedSource != domain.PriceSourceBuiltinFallback {
		t.Fatalf("expected builtin-fallback source, got %+v", gptRef)
	}
	fixed, _ := st.GetModel(ctx, "site-fixed")
	if fixed.InputMicroPer1M != 9_999_999 || fixed.OutputMicroPer1M != 19_999_999 {
		t.Fatalf("fixed model was mutated: %+v", fixed)
	}

	// 2. LiteLLM active version updates claude; Official active version overrides gpt-4o.
	liteVer := seedActiveRefVersion(t, ctx, st, domain.PriceSourceLiteLLM, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 2, Basis: 1},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 8, Basis: 1},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 4, Basis: 1},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 20, Basis: 1},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "cache_read_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 1, Basis: 2},
		{ReferenceKey: domain.ReferenceKey{Vendor: "anthropic", Model: "claude-sonnet-4-6", Modality: "chat", Meter: "cache_write_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 5, Basis: 1},
	})
	offVer := seedActiveRefVersion(t, ctx, st, domain.PriceSourceOpenAIStandard, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Context: "short", Meter: "input_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 3_000_000, Basis: 1_000_000},
		{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Context: "short", Meter: "output_tokens", Currency: domain.USD}, State: "priced", PriceMicro: 12_000_000, Basis: 1_000_000},
	})

	rec, err = ReconcileFollowedModels(ctx, st, actor, domain.PriceSourceOpenAIStandard, offVer, slog.Default())
	if err != nil {
		t.Fatalf("reconcile after official+litellm failed: %v", err)
	}
	if rec.UpdatedModels != 2 || rec.SkippedFixed != 1 {
		t.Fatalf("unexpected reconcile result: %+v", rec)
	}
	gpt, _ = st.GetModel(ctx, "site-gpt-4o")
	if gpt.InputMicroPer1M != 3_000_000 || gpt.OutputMicroPer1M != 12_000_000 {
		t.Fatalf("expected official override for gpt-4o, got %+v", gpt)
	}
	gptRef, _ = st.GetModelReferencePricing(ctx, "site-gpt-4o")
	if gptRef.ResolvedSource != domain.PriceSourceOpenAIStandard || gptRef.ResolvedVersionID != offVer {
		t.Fatalf("unexpected gpt-4o binding metadata: %+v", gptRef)
	}
	claude, _ := st.GetModel(ctx, "site-claude")
	if claude.InputMicroPer1M != 6_000_000 || claude.OutputMicroPer1M != 30_000_000 ||
		claude.CacheReadMicroPer1M != 750_000 || claude.CacheWriteMicroPer1M != 7_500_000 {
		t.Fatalf("expected litellm 1.5x prices for claude, got %+v", claude)
	}
	claudeRef, _ := st.GetModelReferencePricing(ctx, "site-claude")
	if claudeRef.ResolvedSource != domain.PriceSourceLiteLLM || claudeRef.ResolvedVersionID != liteVer {
		t.Fatalf("unexpected claude binding metadata: %+v", claudeRef)
	}
	fixed, _ = st.GetModel(ctx, "site-fixed")
	if fixed.InputMicroPer1M != 9_999_999 || fixed.OutputMicroPer1M != 19_999_999 {
		t.Fatalf("fixed model was overwritten: %+v", fixed)
	}

	// 3. Re-running with no price changes skips updates and does not bump retail_revision.
	revBefore := gpt.RetailRevision
	rec, err = ReconcileFollowedModels(ctx, st, actor, domain.PriceSourceLiteLLM, liteVer, slog.Default())
	if err != nil {
		t.Fatalf("noop reconcile failed: %v", err)
	}
	if rec.UpdatedModels != 0 || rec.Unchanged != 2 || rec.SkippedFixed != 1 {
		t.Fatalf("expected noop reconcile, got %+v", rec)
	}
	gptAfter, _ := st.GetModel(ctx, "site-gpt-4o")
	if gptAfter.RetailRevision != revBefore {
		t.Fatalf("unchanged model retail_revision bumped: %d -> %d", revBefore, gptAfter.RetailRevision)
	}
}
