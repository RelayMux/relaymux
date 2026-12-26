package store

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/migrations"
)

func TestModelReferencePricingParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		st := openM5Store(t)
		exerciseModelReferencePricing(t, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			exerciseModelReferencePricing(t, upgradeCommerce(t, DriverPostgres, dsn))
		})
	}
}

func TestModelReferencePricingMigration0034Backfill(t *testing.T) {
	ctx := t.Context()
	// Simulate a pre-0034 database with latest_id set and verify 0034 backfills active_version_id.
	raw, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-key-0034-raw"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()

	if _, err := raw.db.ExecContext(ctx, `DROP TABLE model_reference_pricing`); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"active_version_id", "pending_version_id", "breaker_status", "breaker_reason", "breaker_alerts_json"} {
		if _, err := raw.db.ExecContext(ctx, `ALTER TABLE price_reference_sources DROP COLUMN `+col); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.db.ExecContext(ctx, `INSERT INTO price_reference_versions (id, source_id, digest, source_digest, parser_version, observed_at, entry_count, rows_json) VALUES ('prv_legacy', 'litellm-discovery', ?, ?, 1, 100, 1, '[]')`, strings.Repeat("a", 64), strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.db.ExecContext(ctx, `UPDATE price_reference_sources SET latest_id = 'prv_legacy' WHERE id = 'litellm-discovery'`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.db.ExecContext(ctx, `DELETE FROM schema_migrations WHERE version = '0034_reference_auto_sync.sql'`); err != nil {
		t.Fatal(err)
	}
	files, err := migrations.ForDialect("sqlite")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		if f.Version == "0034_reference_auto_sync.sql" {
			found = true
			if _, err := raw.db.ExecContext(ctx, f.SQL); err != nil {
				t.Fatalf("apply 0034: %v", err)
			}
		}
	}
	if !found {
		t.Fatal("0034_reference_auto_sync.sql not found")
	}
	state, err := raw.ReferenceSource(ctx, domain.PriceSourceLiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	if state.ActiveVersionID != "prv_legacy" || state.BreakerStatus != domain.BreakerStatusNormal || state.PendingVersionID != "" {
		t.Fatalf("unexpected backfilled state: %+v", state)
	}
}

func exerciseModelReferencePricing(t *testing.T, st *Store) {
	ctx := t.Context()
	actor := domain.Actor{UserID: "admin-1", IP: "127.0.0.1"}
	now := time.Now().UTC().Truncate(time.Second)

	// 1. Auto-sync toggle across all sources.
	if err := st.SetAllReferenceSourcesEnabled(ctx, actor, true); err != nil {
		t.Fatalf("SetAllReferenceSourcesEnabled(true): %v", err)
	}
	for _, src := range []string{domain.PriceSourceOpenAIStandard, domain.PriceSourceLiteLLM} {
		state, err := st.ReferenceSource(ctx, src)
		if err != nil || !state.Enabled || state.BreakerStatus != domain.BreakerStatusNormal {
			t.Fatalf("source %s state after enable-all: %+v err=%v", src, state, err)
		}
	}

	// 2. Normal sync advances active_version_id and audits auto_sync_applied.
	src := domain.PriceSourceLiteLLM
	_, lease, err := st.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	d1 := strings.Repeat("1", 64)
	check1 := ReferenceCheck{
		Version:      domain.ReferenceVersion{Digest: d1, SourceDigest: d1, ParserVersion: 1},
		Prices:       []domain.ReferencePrice{{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 2_500_000, Basis: 1_000_000}},
		ETag:         `"etag-1"`,
		LastModified: "Mon, 01 Jan 2026 00:00:00 GMT",
	}
	if err := st.CompleteReferenceSource(ctx, src, lease, now, now.Add(time.Hour), check1); err != nil {
		t.Fatal(err)
	}
	s1, err := st.ReferenceSource(ctx, src)
	if err != nil || s1.ActiveVersionID == "" || s1.ActiveVersionID != s1.LatestID || s1.BreakerStatus != domain.BreakerStatusNormal {
		t.Fatalf("normal sync state mismatch: %+v err=%v", s1, err)
	}
	if got := m5AuditCount(t, st, "price_reference.auto_sync_applied"); got != 1 {
		t.Fatalf("auto_sync_applied audit count = %d, want 1", got)
	}

	// 3. Failed fetch preserves active_version_id, latest_id, and ETag.
	now = now.Add(time.Minute)
	_, lease, err = st.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteReferenceSource(ctx, src, lease, now, now.Add(time.Hour), ReferenceCheck{Failure: "network timeout"}); err != nil {
		t.Fatal(err)
	}
	sFail, err := st.ReferenceSource(ctx, src)
	if err != nil || sFail.ActiveVersionID != s1.ActiveVersionID || sFail.LatestID != s1.LatestID || sFail.ETag != `"etag-1"` || sFail.LastError != "network timeout" {
		t.Fatalf("failed check did not preserve snapshot: %+v err=%v", sFail, err)
	}

	// 4. Breaker-tripped candidate parks in pending_version_id without altering active_version_id.
	now = now.Add(time.Minute)
	_, lease, err = st.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	d2 := strings.Repeat("2", 64)
	alerts := []domain.ReferenceBreakerAlert{{
		Kind: "price_spike", Model: "gpt-4o", Meter: "input_tokens",
		Previous: "2500000", Candidate: "6000000", Message: "exceeds 50%",
	}}
	checkTrip := ReferenceCheck{
		Version:        domain.ReferenceVersion{Digest: d2, SourceDigest: d2, ParserVersion: 1},
		Prices:         []domain.ReferencePrice{{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 6_000_000, Basis: 1_000_000}},
		ETag:           `"etag-2"`,
		BreakerTripped: true,
		BreakerReason:  "price spike > 50%",
		BreakerAlerts:  alerts,
	}
	if err := st.CompleteReferenceSource(ctx, src, lease, now, now.Add(time.Hour), checkTrip); err != nil {
		t.Fatal(err)
	}
	sTrip, err := st.ReferenceSource(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if sTrip.ActiveVersionID != s1.ActiveVersionID || sTrip.PendingVersionID == "" || sTrip.PendingVersionID == s1.ActiveVersionID {
		t.Fatalf("breaker did not isolate pending version: active=%q pending=%q prev=%q", sTrip.ActiveVersionID, sTrip.PendingVersionID, s1.ActiveVersionID)
	}
	if sTrip.BreakerStatus != domain.BreakerStatusTripped || sTrip.BreakerReason != "price spike > 50%" || len(sTrip.BreakerAlerts) != 1 {
		t.Fatalf("unexpected breaker metadata: %+v", sTrip)
	}
	if got := m5AuditCount(t, st, "price_reference.breaker_tripped"); got != 1 {
		t.Fatalf("breaker_tripped audit count = %d, want 1", got)
	}

	// 5. HTTP 304 must NOT silently clear a tripped breaker.
	now = now.Add(time.Minute)
	_, lease, err = st.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteReferenceSource(ctx, src, lease, now, now.Add(time.Hour), ReferenceCheck{
		Version:      domain.ReferenceVersion{ParserVersion: 1},
		ETag:         `"etag-2"`,
		LastModified: "",
	}); err != nil {
		t.Fatal(err)
	}
	s304, err := st.ReferenceSource(ctx, src)
	if err != nil || s304.BreakerStatus != domain.BreakerStatusTripped || s304.PendingVersionID != sTrip.PendingVersionID || s304.ActiveVersionID != s1.ActiveVersionID {
		t.Fatalf("HTTP 304 cleared tripped breaker: %+v err=%v", s304, err)
	}

	// 6. Dismiss validation and state restoration keeping active_version_id.
	if err := st.DismissReferenceBreaker(ctx, actor, src, "wrong-ver", "nope"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong version dismiss err = %v, want ErrConflict", err)
	}
	if err := st.DismissReferenceBreaker(ctx, actor, src, sTrip.PendingVersionID, "   "); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("empty reason dismiss err = %v, want ErrInvalidConfig", err)
	}
	if err := st.DismissReferenceBreaker(ctx, actor, src, sTrip.PendingVersionID, "false alarm"); err != nil {
		t.Fatal(err)
	}
	sDismissed, err := st.ReferenceSource(ctx, src)
	if err != nil || sDismissed.BreakerStatus != domain.BreakerStatusNormal || sDismissed.PendingVersionID != "" || sDismissed.ActiveVersionID != s1.ActiveVersionID {
		t.Fatalf("dismiss state mismatch: %+v err=%v", sDismissed, err)
	}
	if got := m5AuditCount(t, st, "price_reference.breaker_dismissed"); got != 1 {
		t.Fatalf("breaker_dismissed audit count = %d, want 1", got)
	}

	// 7. Release promotes pending_version_id to active_version_id after human review.
	now = now.Add(time.Minute)
	_, lease, err = st.ClaimReferenceSource(ctx, src, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	d3 := strings.Repeat("3", 64)
	if err := st.CompleteReferenceSource(ctx, src, lease, now, now.Add(time.Hour), ReferenceCheck{
		Version:        domain.ReferenceVersion{Digest: d3, SourceDigest: d3, ParserVersion: 1},
		Prices:         []domain.ReferencePrice{{ReferenceKey: domain.ReferenceKey{Vendor: "openai", Model: "gpt-4o", Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}, State: "priced", PriceMicro: 5_000_000, Basis: 1_000_000}},
		BreakerTripped: true,
		BreakerReason:  "verified jump",
		BreakerAlerts:  alerts,
	}); err != nil {
		t.Fatal(err)
	}
	sTrip2, err := st.ReferenceSource(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReleaseReferenceBreaker(ctx, actor, src, sTrip2.PendingVersionID, "confirmed official update"); err != nil {
		t.Fatal(err)
	}
	sReleased, err := st.ReferenceSource(ctx, src)
	if err != nil || sReleased.ActiveVersionID != sTrip2.PendingVersionID || sReleased.BreakerStatus != domain.BreakerStatusNormal || sReleased.PendingVersionID != "" {
		t.Fatalf("release state mismatch: %+v err=%v", sReleased, err)
	}
	if got := m5AuditCount(t, st, "price_reference.breaker_released"); got != 1 {
		t.Fatalf("breaker_released audit count = %d, want 1", got)
	}

	// 8. Model upsert with reference pricing is atomic and invalidates hotModel cache.
	fixedModel, fixedRef, err := st.UpsertModelWithReferencePricing(ctx,
		domain.Model{ID: "m-fixed", BillingMode: domain.BillingPerToken, InputMicroPer1M: 9_000_000, OutputMicroPer1M: 18_000_000, Enabled: true, VisibleInStorefront: true},
		&domain.ModelReferencePricing{PricingMode: domain.ReferencePricingModeFixed, MultiplierPPM: domain.DefaultMultiplierPPM},
	)
	if err != nil || fixedRef.PricingMode != domain.ReferencePricingModeFixed {
		t.Fatalf("upsert fixed model: ref=%+v err=%v", fixedRef, err)
	}
	followModel, followRef, err := st.UpsertModelWithReferencePricing(ctx,
		domain.Model{ID: "m-follow", BillingMode: domain.BillingPerToken, InputMicroPer1M: 2_500_000, OutputMicroPer1M: 10_000_000, Enabled: true, VisibleInStorefront: true},
		&domain.ModelReferencePricing{
			PricingMode:     domain.ReferencePricingModeFollow,
			ReferenceModel:  "gpt-4o",
			ReferenceSource: domain.PriceSourceLiteLLM,
			MultiplierPPM:   1_200_000,
		},
	)
	if err != nil || followRef.PricingMode != domain.ReferencePricingModeFollow || followRef.MultiplierPPM != 1_200_000 {
		t.Fatalf("upsert follow model: ref=%+v err=%v", followRef, err)
	}
	listed, err := st.ListModelReferencePricing(ctx)
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListModelReferencePricing: len=%d err=%v", len(listed), err)
	}

	// Warm hotModel cache before ApplyFollowedModelPrices.
	if cached, err := st.GetModel(ctx, followModel.ID); err != nil || cached.InputMicroPer1M != 2_500_000 {
		t.Fatalf("warm cache: %+v err=%v", cached, err)
	}

	// 9. Fixed models MUST be rejected by ApplyFollowedModelPrices (atomic rollback).
	_, err = st.ApplyFollowedModelPrices(ctx, actor, []FollowedModelPriceUpdate{
		{ModelID: followModel.ID, RetailRevision: followModel.RetailRevision, InputMicroPer1M: 3_000_000, OutputMicroPer1M: 12_000_000, ResolvedSource: src, ResolvedVersionID: sReleased.ActiveVersionID},
		{ModelID: fixedModel.ID, RetailRevision: fixedModel.RetailRevision, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 2_000_000, ResolvedSource: src, ResolvedVersionID: sReleased.ActiveVersionID},
	})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("ApplyFollowedModelPrices on fixed model err = %v, want ErrConflict", err)
	}
	unchangedFollow, err := st.GetModel(ctx, followModel.ID)
	if err != nil || unchangedFollow.InputMicroPer1M != 2_500_000 || unchangedFollow.RetailRevision != followModel.RetailRevision {
		t.Fatalf("rollback failed for follow model: %+v err=%v", unchangedFollow, err)
	}

	// 10. Valid ApplyFollowedModelPrices updates follow model, audits, and invalidates hotModel cache.
	updated, err := st.ApplyFollowedModelPrices(ctx, actor, []FollowedModelPriceUpdate{
		{
			ModelID: followModel.ID, RetailRevision: followModel.RetailRevision,
			InputMicroPer1M: 3_000_000, OutputMicroPer1M: 12_000_000,
			CacheReadMicroPer1M: 1_500_000, CacheWriteMicroPer1M: 3_750_000,
			ResolvedSource: src, ResolvedVersionID: sReleased.ActiveVersionID,
		},
	})
	if err != nil || updated != 1 {
		t.Fatalf("ApplyFollowedModelPrices: updated=%d err=%v", updated, err)
	}
	afterFollow, err := st.GetModel(ctx, followModel.ID)
	if err != nil || afterFollow.InputMicroPer1M != 3_000_000 || afterFollow.OutputMicroPer1M != 12_000_000 || afterFollow.CacheReadMicroPer1M != 1_500_000 || afterFollow.CacheWriteMicroPer1M != 3_750_000 || afterFollow.RetailRevision != followModel.RetailRevision+1 {
		t.Fatalf("afterFollow mismatch (hotModel cache invalidation?): %+v err=%v", afterFollow, err)
	}
	gotRef, err := st.GetModelReferencePricing(ctx, followModel.ID)
	if err != nil || gotRef.ResolvedSource != src || gotRef.ResolvedVersionID != sReleased.ActiveVersionID || gotRef.LastSyncedAt == 0 {
		t.Fatalf("gotRef metadata mismatch: %+v err=%v", gotRef, err)
	}
	if got := m5AuditCount(t, st, "model.reference_price_recalculated"); got != 1 {
		t.Fatalf("model.reference_price_recalculated audit count = %d, want 1", got)
	}
}
