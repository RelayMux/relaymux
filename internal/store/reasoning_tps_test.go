package store

import (
	"math"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestReasoningTokensIncludedInAllStoreTPSMetrics(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	site := "tps.example.test"

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "reason-model", DisplayName: "Reason Model", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		Enabled: true, VisibleInStorefront: true,
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 27, 10, 30, 0, 0, time.UTC)
	base := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	seed := func(reqID string, at time.Time, outputTok, reasoningTok, ttftMs, genMs, durMs int64, estJSON string) {
		t.Helper()
		if _, err := st.db.ExecContext(ctx, st.rebind(`
			INSERT INTO public_status_requests (request_id, site, model_id, admitted_at, unavailable, generation_ms)
			VALUES (?, ?, ?, ?, FALSE, ?)
		`), reqID, site, "reason-model", at.Unix(), genMs); err != nil {
			t.Fatalf("seed status req %s: %v", reqID, err)
		}
		if _, err := st.db.ExecContext(ctx, st.rebind(`
			INSERT INTO usage_records (
				request_id, user_id, api_key_id, model_id, protocol, endpoint, is_stream,
				input_tokens, output_tokens, reasoning_tokens, ttft_ms, duration_ms,
				status_code, error_code, estimated_fields_json, created_at
			) VALUES (?, ?, ?, ?, ?, ?, TRUE, 100, ?, ?, ?, ?, 200, '', ?, ?)
		`), reqID, "u1", "k1", "reason-model", string(domain.ProtocolAnthropic), "/v1/messages",
			outputTok, reasoningTok, ttftMs, durMs, estJSON, st.nowParam(at)); err != nil {
			t.Fatalf("seed usage %s: %v", reqID, err)
		}
	}

	// Case 1: Pure thinking (output=0, reasoning=32000), TTFT=1000ms, gen=320000ms, dur=321000ms -> 100 Tok/s.
	seed("pure-thinking", now.Add(-3*time.Minute), 0, 32000, 1000, 320000, 321000, `[]`)
	// Case 2: Long thinking + short text (output=233, reasoning=48676 -> 48909), TTFT=1000ms, gen=489090ms, dur=490090ms -> 100 Tok/s.
	seed("long-thinking-short-text", now.Add(-2*time.Minute), 233, 48676, 1000, 489090, 490090, `[]`)
	// Case 3: Estimated reasoning_tokens must be excluded (0) in StatusSamples.
	seed("est-reasoning", now.Add(-1*time.Minute), 100, 5000, 500, 10000, 10500, `["reasoning_tokens"]`)

	// 1. UsageTrend (covers Case 1 + Case 2 + Case 3: all 3 are stream 2xx with (output+reasoning)>0).
	trend, err := st.UsageTrend(ctx, domain.UsageTrendQuery{
		From: base, Until: base.Add(time.Hour), Bucket: domain.UsageTrendBucketHour, ModelID: "reason-model",
	})
	if err != nil {
		t.Fatalf("UsageTrend: %v", err)
	}
	wantTrendTokens := float64(32000 + 48909 + 5100)
	wantTrendElapsed := float64(320000 + 489090 + 10000)
	wantTrendTPS := wantTrendTokens * 1000.0 / wantTrendElapsed
	if trend.Summary.OutputTPSSamples != 3 || trend.Summary.OutputTPS == nil || math.Abs(*trend.Summary.OutputTPS-wantTrendTPS) > 1e-6 {
		t.Fatalf("UsageTrend OutputTPS = (%d, %v), want (3, %v)", trend.Summary.OutputTPSSamples, trend.Summary.OutputTPS, wantTrendTPS)
	}

	// Verify pure-thinking alone via a narrowed query window yields exactly 100 Tok/s and 1 sample.
	pureTrend, err := st.UsageTrend(ctx, domain.UsageTrendQuery{
		From: now.Add(-4 * time.Minute), Until: now.Add(-2*time.Minute - 30*time.Second), Bucket: domain.UsageTrendBucketHour, ModelID: "reason-model",
	})
	if err != nil {
		t.Fatalf("UsageTrend(pure): %v", err)
	}
	if pureTrend.Summary.OutputTPSSamples != 1 || pureTrend.Summary.OutputTPS == nil || math.Abs(*pureTrend.Summary.OutputTPS-100.0) > 1e-6 {
		t.Fatalf("pure-thinking UsageTrend = (%d, %v), want (1, 100)", pureTrend.Summary.OutputTPSSamples, pureTrend.Summary.OutputTPS)
	}

	// 2. StatusSamples: pure-thinking=32000, long-thinking=48909, estimated reasoning_tokens excluded -> 0.
	samples, err := st.StatusSamples(ctx, site, now)
	if err != nil {
		t.Fatalf("StatusSamples: %v", err)
	}
	if len(samples) != 3 {
		t.Fatalf("expected 3 StatusSamples, got %d", len(samples))
	}
	gotByGen := map[int64]int64{}
	for _, s := range samples {
		gotByGen[s.GenerationMS] = s.Output
	}
	if gotByGen[320000] != 32000 || gotByGen[489090] != 48909 || gotByGen[10000] != 0 {
		t.Fatalf("StatusSamples outputs mismatch: %+v", gotByGen)
	}

	// 3. ListPublicModelMetrics: numerator includes output_tokens + reasoning_tokens.
	metrics, err := st.ListPublicModelMetrics(ctx, now)
	if err != nil {
		t.Fatalf("ListPublicModelMetrics: %v", err)
	}
	if len(metrics) != 1 || metrics[0].AvgTPS == nil {
		t.Fatalf("expected 1 public metric with AvgTPS: %+v", metrics)
	}
	wantPublicTPS := math.Round((float64(32000+48909+5100)*1000.0/float64(321000+490090+10500))*100) / 100
	if math.Abs(*metrics[0].AvgTPS-wantPublicTPS) > 1e-6 {
		t.Fatalf("ListPublicModelMetrics AvgTPS = %v, want %v", *metrics[0].AvgTPS, wantPublicTPS)
	}
}
