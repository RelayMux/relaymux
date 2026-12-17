package store

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func m6AnalyticsStores(t *testing.T, fn func(t *testing.T, st *Store)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) {
		st, err := Open(context.Background(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "m6-analytics-test"})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		t.Cleanup(func() { _ = st.Close() })
		fn(t, st)
	})
	if dsn := strings.TrimSpace(os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			fn(t, upgradeCommerce(t, DriverPostgres, dsn))
		})
	}
}

func m6TestUser(t *testing.T, st *Store, id, email string) {
	t.Helper()
	q := st.rebind(`INSERT INTO users (id, email, password_hash) VALUES (?, ?, ?)`)
	if _, err := st.SQLDB().ExecContext(t.Context(), q, id, email, "unused"); err != nil {
		t.Fatalf("insert user %s: %v", id, err)
	}
}

func m6TestModel(t *testing.T, st *Store, id string, input, read, write int64) {
	t.Helper()
	if _, err := st.UpsertModel(t.Context(), domain.Model{
		ID: id, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: input, OutputMicroPer1M: input * 2,
		CacheReadMicroPer1M: read, CacheWriteMicroPer1M: write,
		VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("upsert model %s: %v", id, err)
	}
}

func m6TestUsage(t *testing.T, st *Store, rec domain.UsageRecord) {
	t.Helper()
	if rec.APIKeyID == "" {
		rec.APIKeyID = "key_m6"
	}
	q := st.rebind(`INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id,
		input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
		charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if _, err := st.SQLDB().ExecContext(t.Context(), q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID,
		rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens, rec.CacheWriteTokens, rec.ReasoningTokens,
		rec.ChargeMicro, rec.TTFTMs, rec.DurationMs, rec.StatusCode, rec.ErrorCode, st.nowParam(rec.CreatedAt),
	); err != nil {
		t.Fatalf("insert usage %s: %v", rec.RequestID, err)
	}
}

func TestM6StoreModelAnalyticsAggregates(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		m6TestUser(t, st, "m6_u1", "m6_u1@example.test")
		m6TestUser(t, st, "m6_u2", "m6_u2@example.test")
		m6TestModel(t, st, "m6_m1", 10_000_000, 2_000_000, 12_500_000)
		m6TestModel(t, st, "m6_m2", 4_000_000, 1_000_000, 6_000_000)

		today := time.Now().UTC().Truncate(24 * time.Hour)
		mid := today.AddDate(0, 0, -1)
		old := today.AddDate(0, 0, -10)
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_r1", UserID: "m6_u1", ModelID: "m6_m1", CreatedAt: mid.Add(12 * time.Hour),
			InputTokens: 100, CachedInputTokens: 200, CacheWriteTokens: 50, OutputTokens: 30, ReasoningTokens: 20,
			ChargeMicro: 500_000, TTFTMs: 100, DurationMs: 1000, StatusCode: 200,
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_r2", UserID: "m6_u2", ModelID: "m6_m1", CreatedAt: mid.Add(13 * time.Hour),
			InputTokens: 10, OutputTokens: 5, ChargeMicro: 100_000, TTFTMs: 0, DurationMs: 3000,
			StatusCode: 429, ErrorCode: "rate_limited",
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_r3", UserID: "m6_u2", ModelID: "m6_m2", CreatedAt: mid.Add(14 * time.Hour),
			InputTokens: 50, CachedInputTokens: 50, OutputTokens: 25, ReasoningTokens: 25,
			ChargeMicro: 200_000, TTFTMs: 300, DurationMs: 2000, StatusCode: 200,
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_r4", UserID: "m6_u2", ModelID: "m6_m1", CreatedAt: today.Add(time.Hour),
			InputTokens: 200, CachedInputTokens: 100, CacheWriteTokens: 100, OutputTokens: 100,
			ChargeMicro: 400_000, TTFTMs: 200, DurationMs: 1500, StatusCode: 200,
		})
		// Outside the query window; must not influence aggregates or daily buckets.
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_old", UserID: "m6_u1", ModelID: "m6_m2", CreatedAt: old.Add(8 * time.Hour),
			InputTokens: 999, OutputTokens: 999, ChargeMicro: 9_999_999, TTFTMs: 999, DurationMs: 9999, StatusCode: 200,
		})

		q := domain.ModelAnalyticsQuery{
			StartDay:      today.AddDate(0, 0, -2),
			EndDay:        today,
			Since:         today.AddDate(0, 0, -2),
			Until:         today.AddDate(0, 0, 1),
			Days:          3,
			WindowSeconds: 3 * 86400,
			TopLimit:      10,
		}
		got, err := st.ModelTelemetry(t.Context(), q)
		if err != nil {
			t.Fatalf("ModelTelemetry: %v", err)
		}
		wantRPM := float64(4*60) / float64(3*86400)
		wantTPM := float64(1065*60) / float64(3*86400)
		if got.TotalRequests != 4 || got.SuccessRateBPS != 7500 || got.TotalTokens != 1065 ||
			got.CacheReadTokens != 350 || got.CacheWriteTokens != 150 || got.CacheHitBPS != 4069 ||
			math.Abs(got.AvgRPM-wantRPM) > 1e-12 || math.Abs(got.AvgTPM-wantTPM) > 1e-12 ||
			got.AvgLatencyMs != 1875 || got.AvgTTFTMs != 200 || got.AvgTPS != 142 || got.AvgRPM <= 0 {
			t.Fatalf("unexpected telemetry totals: %+v", got)
		}

		// Missing bounds (to-only) must derive the same lower bound for SQL, daily series, and rates.
		toOnlyQ := domain.ModelAnalyticsQuery{EndDay: today, Until: today.AddDate(0, 0, 1), Days: 2}
		toOnly, err := st.ModelTelemetry(t.Context(), toOnlyQ)
		if err != nil {
			t.Fatalf("ModelTelemetry to-only: %v", err)
		}
		toOnlyRPM := float64(4*60) / float64(2*86400)
		toOnlyTPM := float64(1065*60) / float64(2*86400)
		if toOnly.TotalRequests != 4 || toOnly.TotalTokens != 1065 || len(toOnly.Daily) != 2 ||
			toOnly.Daily[0].Day != mid.Format(time.DateOnly) || toOnly.Daily[1].Day != today.Format(time.DateOnly) ||
			math.Abs(toOnly.AvgRPM-toOnlyRPM) > 1e-12 || math.Abs(toOnly.AvgTPM-toOnlyTPM) > 1e-12 {
			t.Fatalf("to-only telemetry effective bounds mismatch: %+v", toOnly)
		}

		if len(got.Daily) != 3 {
			t.Fatalf("daily length = %d, want 3: %+v", len(got.Daily), got.Daily)
		}
		wantDay0 := domain.ModelTelemetryDaily{Day: today.AddDate(0, 0, -2).Format(time.DateOnly)}
		if got.Daily[0] != wantDay0 {
			t.Fatalf("daily[0] = %+v, want empty bucket %+v", got.Daily[0], wantDay0)
		}
		wantDay1 := domain.ModelTelemetryDaily{
			Day: mid.Format(time.DateOnly), Requests: 3, Tokens: 565, ChargeMicro: 800_000,
			SuccessRateBPS: 6666, AvgLatencyMs: 2000, AvgTTFTMs: 200,
		}
		if got.Daily[1] != wantDay1 {
			t.Fatalf("daily[1] = %+v, want %+v", got.Daily[1], wantDay1)
		}
		wantDay2 := domain.ModelTelemetryDaily{
			Day: today.Format(time.DateOnly), Requests: 1, Tokens: 500, ChargeMicro: 400_000,
			SuccessRateBPS: 10000, AvgLatencyMs: 1500, AvgTTFTMs: 200,
		}
		if got.Daily[2] != wantDay2 {
			t.Fatalf("daily[2] = %+v, want %+v", got.Daily[2], wantDay2)
		}

		if len(got.TopModels) != 2 {
			t.Fatalf("top_models length = %d, want 2: %+v", len(got.TopModels), got.TopModels)
		}
		wantModel0 := domain.ModelTelemetryTopModel{
			ModelID: "m6_m1", Requests: 3, Tokens: 915, ChargeMicro: 1_000_000,
			SuccessRateBPS: 6666, AvgLatencyMs: 1833,
		}
		wantModel1 := domain.ModelTelemetryTopModel{
			ModelID: "m6_m2", Requests: 1, Tokens: 150, ChargeMicro: 200_000,
			SuccessRateBPS: 10000, AvgLatencyMs: 2000,
		}
		if got.TopModels[0] != wantModel0 || got.TopModels[1] != wantModel1 {
			t.Fatalf("top_models mismatch: %+v", got.TopModels)
		}

		if len(got.TopUsers) != 2 {
			t.Fatalf("top_users length = %d, want 2: %+v", len(got.TopUsers), got.TopUsers)
		}
		wantUser0 := domain.ModelTelemetryTopUser{
			UserID: "m6_u2", Email: "m6_u2@example.test",
			Requests: 3, Tokens: 665, ChargeMicro: 700_000,
		}
		wantUser1 := domain.ModelTelemetryTopUser{
			UserID: "m6_u1", Email: "m6_u1@example.test",
			Requests: 1, Tokens: 400, ChargeMicro: 500_000,
		}
		if got.TopUsers[0] != wantUser0 || got.TopUsers[1] != wantUser1 {
			t.Fatalf("top_users mismatch: %+v", got.TopUsers)
		}

		// Empty window returns zero metrics, zero-filled daily rows, and non-nil slices.
		emptyQ := domain.ModelAnalyticsQuery{
			StartDay: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
			EndDay:   time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC),
			Since:    time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
			Until:    time.Date(2020, 1, 3, 0, 0, 0, 0, time.UTC),
			Days:     2, WindowSeconds: 172800, TopLimit: 10,
		}
		empty, err := st.ModelTelemetry(t.Context(), emptyQ)
		if err != nil {
			t.Fatalf("ModelTelemetry empty: %v", err)
		}
		if empty.TotalRequests != 0 || empty.SuccessRateBPS != 0 || empty.TotalTokens != 0 || empty.CacheHitBPS != 0 ||
			empty.AvgRPM != 0 || empty.AvgTPM != 0 || empty.AvgLatencyMs != 0 || empty.AvgTTFTMs != 0 || empty.AvgTPS != 0 {
			t.Fatalf("empty telemetry metrics not zero: %+v", empty)
		}
		if len(empty.Daily) != 2 || empty.Daily[0].Day != "2020-01-01" || empty.Daily[1].Day != "2020-01-02" {
			t.Fatalf("empty daily buckets mismatch: %+v", empty.Daily)
		}
		if empty.TopModels == nil || len(empty.TopModels) != 0 || empty.TopUsers == nil || len(empty.TopUsers) != 0 {
			t.Fatalf("empty top lists must be non-nil slices: models=%#v users=%#v", empty.TopModels, empty.TopUsers)
		}
	})
}

func TestM6StorePortalModelShareAndCacheSavings(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		m6TestUser(t, st, "m6_pu1", "m6_pu1@example.test")
		m6TestUser(t, st, "m6_pu2", "m6_pu2@example.test")
		m6TestModel(t, st, "m6_pma", 10_000_000, 2_500_000, 12_500_000)
		m6TestModel(t, st, "m6_pmb", 4_000_000, 1_000_000, 6_000_000)
		m6TestModel(t, st, "m6_pmc", 8_000_000, 2_000_000, 8_000_000)

		today := time.Now().UTC().Truncate(24 * time.Hour)
		old := today.AddDate(0, 0, -10)
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_pa1", UserID: "m6_pu1", ModelID: "m6_pma", CreatedAt: today.Add(time.Hour),
			InputTokens: 1000, CachedInputTokens: 2_000_000, CacheWriteTokens: 1_000_000,
			OutputTokens: 500, ReasoningTokens: 500, ChargeMicro: 8_000_000, StatusCode: 200,
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_pa2", UserID: "m6_pu1", ModelID: "m6_pmb", CreatedAt: today.AddDate(0, 0, -1).Add(time.Hour),
			InputTokens: 200_000, CachedInputTokens: 500_000, CacheWriteTokens: 100_000,
			OutputTokens: 100_000, ChargeMicro: 2_000_000, StatusCode: 200,
		})
		// Another user's traffic (including a distinct model) must never leak or affect shares.
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_pb1", UserID: "m6_pu2", ModelID: "m6_pma", CreatedAt: today.Add(time.Hour),
			InputTokens: 1_000, CachedInputTokens: 9_000_000, ChargeMicro: 777_000_000, StatusCode: 200,
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_pb2", UserID: "m6_pu2", ModelID: "m6_pmc", CreatedAt: today.Add(time.Hour),
			InputTokens: 5_000, OutputTokens: 1_000, ChargeMicro: 123_000_000, StatusCode: 200,
		})
		// Outside the requested window for pu1.
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_pold", UserID: "m6_pu1", ModelID: "m6_pma", CreatedAt: old.Add(8 * time.Hour),
			CachedInputTokens: 5_000_000, ChargeMicro: 99_000_000, StatusCode: 200,
		})

		q := domain.ModelAnalyticsQuery{
			UserID:   "m6_pu1",
			StartDay: today.AddDate(0, 0, -2), EndDay: today,
			Since: today.AddDate(0, 0, -2), Until: today.AddDate(0, 0, 1),
			Days: 3, WindowSeconds: 3 * 86400, TopLimit: 10,
		}
		got, err := st.PortalModelAnalytics(t.Context(), q)
		if err != nil {
			t.Fatalf("PortalModelAnalytics: %v", err)
		}
		if len(got.Items) != 2 {
			t.Fatalf("portal items length = %d, want 2: %+v", len(got.Items), got.Items)
		}
		pma := got.Items[0]
		pmb := got.Items[1]
		if pma.ModelID != "m6_pma" || pmb.ModelID != "m6_pmb" {
			t.Fatalf("portal item ordering mismatch: %+v", got.Items)
		}
		if pma.Requests != 1 || pma.Tokens != 3_002_000 || pma.ChargeMicro != 8_000_000 ||
			pma.RequestShareBPS != 5000 || pma.TokenShareBPS != 7693 || pma.SpendShareBPS != 8000 ||
			pma.CacheReadTokens != 2_000_000 || pma.CacheWriteTokens != 1_000_000 || pma.CacheSavingsMicro != 12_500_000 {
			t.Fatalf("pma share mismatch: %+v", pma)
		}
		if pmb.Requests != 1 || pmb.Tokens != 900_000 || pmb.ChargeMicro != 2_000_000 ||
			pmb.RequestShareBPS != 5000 || pmb.TokenShareBPS != 2306 || pmb.SpendShareBPS != 2000 ||
			pmb.CacheReadTokens != 500_000 || pmb.CacheWriteTokens != 100_000 || pmb.CacheSavingsMicro != 1_300_000 {
			t.Fatalf("pmb share mismatch: %+v", pmb)
		}
		if got.CacheSavingsMicro != 13_800_000 {
			t.Fatalf("total cache savings = %d, want 13800000", got.CacheSavingsMicro)
		}

		// Owner scoping at the store boundary: pu2 sees only its own models and totals.
		pu2, err := st.PortalModelAnalytics(t.Context(), domain.ModelAnalyticsQuery{
			UserID:   "m6_pu2",
			StartDay: today.AddDate(0, 0, -2), EndDay: today,
			Since: today.AddDate(0, 0, -2), Until: today.AddDate(0, 0, 1),
			Days: 3, WindowSeconds: 3 * 86400, TopLimit: 10,
		})
		if err != nil {
			t.Fatalf("PortalModelAnalytics pu2: %v", err)
		}
		if len(pu2.Items) != 2 || pu2.Items[0].ModelID != "m6_pma" || pu2.Items[1].ModelID != "m6_pmc" {
			t.Fatalf("pu2 portal items mismatch: %+v", pu2.Items)
		}
		if pu2.Items[0].ChargeMicro != 777_000_000 || pu2.Items[1].ChargeMicro != 123_000_000 {
			t.Fatalf("pu2 charge leakage or mismatch: %+v", pu2.Items)
		}

		// Empty owner or empty user id yields a non-nil empty array.
		noUser, err := st.PortalModelAnalytics(t.Context(), domain.ModelAnalyticsQuery{
			UserID:   "m6_no_such_user",
			StartDay: today.AddDate(0, 0, -2), EndDay: today,
			Since: today.AddDate(0, 0, -2), Until: today.AddDate(0, 0, 1),
			Days: 3, WindowSeconds: 3 * 86400, TopLimit: 10,
		})
		if err != nil {
			t.Fatalf("PortalModelAnalytics no user: %v", err)
		}
		if noUser.Items == nil || len(noUser.Items) != 0 || noUser.CacheSavingsMicro != 0 {
			t.Fatalf("empty portal analytics mismatch: %+v", noUser)
		}
		blank, err := st.PortalModelAnalytics(t.Context(), domain.ModelAnalyticsQuery{Days: 7})
		if err != nil {
			t.Fatalf("PortalModelAnalytics blank user: %v", err)
		}
		if blank.Items == nil || len(blank.Items) != 0 {
			t.Fatalf("blank user must not query global usage: %+v", blank)
		}
	})
}

func TestM6StoreModelAnalyticsShareOverflowAndSignedSavings(t *testing.T) {
	m6AnalyticsStores(t, func(t *testing.T, st *Store) {
		m6TestModel(t, st, "m6_ovm", 10_000_000, 20_000_000, 2_000_000)
		m6TestModel(t, st, "m6_ovn", 1_000_000, 0, 0)
		today := time.Now().UTC().Truncate(24 * time.Hour)
		// Charge values make part*10000 overflow int64 while the total still fits.
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_ovm1", UserID: "m6_ov_user", ModelID: "m6_ovm", CreatedAt: today.Add(time.Hour),
			CachedInputTokens: 1_000_000, CacheWriteTokens: 1_000_000,
			ChargeMicro: 4_500_000_000_000_000_000, StatusCode: 200,
		})
		m6TestUsage(t, st, domain.UsageRecord{
			RequestID: "m6_ovn1", UserID: "m6_ov_user", ModelID: "m6_ovn", CreatedAt: today.Add(time.Hour),
			CachedInputTokens: 1_000_000_000_000_000,
			ChargeMicro:       4_500_000_000_000_000_000, StatusCode: 200,
		})
		got, err := st.PortalModelAnalytics(t.Context(), domain.ModelAnalyticsQuery{
			UserID:   "m6_ov_user",
			StartDay: today, EndDay: today,
			Since: today, Until: today.AddDate(0, 0, 1),
			Days: 1, WindowSeconds: 86400, TopLimit: 10,
		})
		if err != nil {
			t.Fatalf("PortalModelAnalytics overflow case: %v", err)
		}
		if len(got.Items) != 2 || got.Items[0].ModelID != "m6_ovn" || got.Items[1].ModelID != "m6_ovm" {
			t.Fatalf("overflow case ordering mismatch: %+v", got.Items)
		}
		ovn, ovm := got.Items[0], got.Items[1]
		if ovn.RequestShareBPS != 5000 || ovn.SpendShareBPS != 5000 || ovn.TokenShareBPS != 9999 ||
			ovn.CacheSavingsMicro != 1_000_000_000_000_000 {
			t.Fatalf("ovn overflow shares/savings mismatch: %+v", ovn)
		}
		if ovm.RequestShareBPS != 5000 || ovm.SpendShareBPS != 5000 || ovm.TokenShareBPS != 0 ||
			ovm.CacheSavingsMicro != -2_000_000 {
			t.Fatalf("ovm signed savings mismatch: %+v", ovm)
		}
		if got.CacheSavingsMicro != 999_999_998_000_000 {
			t.Fatalf("overflow total savings = %d, want 999999998000000", got.CacheSavingsMicro)
		}
	})
}
