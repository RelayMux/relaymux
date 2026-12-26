package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPublicAvailabilityClassificationMatrix(t *testing.T) {
	excludedErrors := []string{
		"client_aborted",
		"client_canceled",
		"client_cancelled",
		"content_blocked",
		"upstream_client_error",
		"task_cancelled",
		"cancelled",
		"guardrail_blocked",
	}
	serverFailureErrors := []string{
		"stream_error",
		"stream_interrupted",
		"upstream_stream_error",
		"upstream_error",
		"task_timeout",
	}

	for _, errCode := range excludedErrors {
		for _, status := range []int{0, 200, 201, 302, 400, 401, 403, 404, 422, 429, 499, 500, 502, 503, 504} {
			inc, failed := classifyPublicAvailabilitySample(status, errCode)
			if inc || failed {
				t.Errorf("classify(%d, %q) = (%v, %v), want (false, false)", status, errCode, inc, failed)
			}
		}
	}

	for _, errCode := range serverFailureErrors {
		for _, status := range []int{0, 200, 204, 302, 400, 429, 499, 500, 502, 503, 504} {
			inc, failed := classifyPublicAvailabilitySample(status, errCode)
			if !inc || !failed {
				t.Errorf("classify(%d, %q) = (%v, %v), want (true, true)", status, errCode, inc, failed)
			}
		}
	}

	for _, status := range []int{200, 201, 204, 299} {
		if inc, failed := classifyPublicAvailabilitySample(status, ""); !inc || failed {
			t.Errorf("classify(%d, \"\") = (%v, %v), want (true, false)", status, inc, failed)
		}
		if inc, failed := classifyPublicAvailabilitySample(status, "unexpected_error"); !inc || !failed {
			t.Errorf("classify(%d, %q) = (%v, %v), want (true, true)", status, "unexpected_error", inc, failed)
		}
	}

	for _, status := range []int{500, 502, 503, 504, 599} {
		for _, errCode := range []string{"", "route_unavailable", "internal_error"} {
			if inc, failed := classifyPublicAvailabilitySample(status, errCode); !inc || !failed {
				t.Errorf("classify(%d, %q) = (%v, %v), want (true, true)", status, errCode, inc, failed)
			}
		}
	}

	for _, status := range []int{0, 100, 101, 301, 302, 304, 307, 400, 401, 403, 404, 422, 429, 499} {
		for _, errCode := range []string{"", "invalid_request_error", "rate_limit_exceeded"} {
			if inc, failed := classifyPublicAvailabilitySample(status, errCode); inc || failed {
				t.Errorf("classify(%d, %q) = (%v, %v), want (false, false)", status, errCode, inc, failed)
			}
		}
	}
}

func TestPublicAvailabilitySQLFilterWithoutAlias(t *testing.T) {
	clause, args := publicAvailabilitySQLFilter("")
	if strings.Contains(clause, ".status_code") || strings.Contains(clause, ".error_code") {
		t.Fatalf("empty alias produced qualified columns: %s", clause)
	}
	wantArgs := len(publicAvailabilityExcludedErrorCodes) + len(publicAvailabilityServerFailureErrorCodes)
	if len(args) != wantArgs {
		t.Fatalf("args len = %d, want %d", len(args), wantArgs)
	}
	if strings.Count(clause, "?") != wantArgs {
		t.Fatalf("placeholder count = %d, want %d in %s", strings.Count(clause, "?"), wantArgs, clause)
	}
	success := publicAvailabilitySuccessSQL("")
	if success != "(status_code >= 200 AND status_code < 300 AND error_code = '')" {
		t.Fatalf("unexpected success SQL: %s", success)
	}
}

func TestPublicAvailabilityParityAcrossGoStatusAndMetrics(t *testing.T) {
	ctx := t.Context()
	st := openM5Store(t)
	site := "parity.example.test"
	siteCtx := WithStatusSite(ctx, site)

	statuses := []int{0, 100, 200, 201, 204, 299, 302, 400, 401, 403, 404, 422, 429, 499, 500, 502, 503, 504}
	errCodes := []string{
		"",
		"client_aborted",
		"client_canceled",
		"client_cancelled",
		"content_blocked",
		"upstream_client_error",
		"task_cancelled",
		"cancelled",
		"guardrail_blocked",
		"stream_error",
		"stream_interrupted",
		"upstream_stream_error",
		"upstream_error",
		"task_timeout",
		"route_unavailable",
		"invalid_request_error",
		"custom_server_fault",
	}

	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	sampleAt := now.Add(-2 * time.Minute)

	type pair struct {
		status    int
		errorCode string
		inc       bool
		failed    bool
	}
	var pairs []pair
	for _, status := range statuses {
		for _, errCode := range errCodes {
			inc, failed := classifyPublicAvailabilitySample(status, errCode)
			pairs = append(pairs, pair{status: status, errorCode: errCode, inc: inc, failed: failed})
		}
	}

	for i, p := range pairs {
		modelID := fmt.Sprintf("m_parity_%03d", i)
		if _, err := st.UpsertModel(ctx, domain.Model{
			ID: modelID, DisplayName: modelID, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
			BillingMode: domain.BillingPerCall, FixedMicro: 1000, Enabled: true,
			VisibleInStorefront: true, SortOrder: i,
		}); err != nil {
			t.Fatalf("upsert %s: %v", modelID, err)
		}
		reqID := fmt.Sprintf("req_%03d", i)
		if err := st.writeStatusRequest(siteCtx, st.db, reqID, modelID, sampleAt, false); err != nil {
			t.Fatalf("writeStatusRequest %s: %v", reqID, err)
		}
		m6SeedPublicUsage(t, st, reqID, modelID, sampleAt, p.status, p.errorCode, 100, 10)
	}

	samples, err := st.StatusSamples(ctx, site, now)
	if err != nil {
		t.Fatalf("StatusSamples: %v", err)
	}
	byModel := make(map[string]StatusSample, len(samples))
	for _, s := range samples {
		byModel[s.ModelID] = s
	}

	metrics, err := st.ListPublicModelMetrics(ctx, now)
	if err != nil {
		t.Fatalf("ListPublicModelMetrics: %v", err)
	}
	metricsByModel := make(map[string]domain.PublicModelMetrics, len(metrics))
	for _, m := range metrics {
		metricsByModel[m.ID] = m
	}

	for i, p := range pairs {
		modelID := fmt.Sprintf("m_parity_%03d", i)
		s, gotStatusInc := byModel[modelID]
		if gotStatusInc != p.inc || (gotStatusInc && s.Failed != p.failed) {
			t.Errorf("StatusSamples mismatch for (%d, %q): got (inc=%v, failed=%v), want (inc=%v, failed=%v)",
				p.status, p.errorCode, gotStatusInc, s.Failed, p.inc, p.failed)
		}

		m, ok := metricsByModel[modelID]
		if !ok {
			t.Fatalf("missing metric row for %s", modelID)
		}
		gotMetricInc := m.SuccessRateBPS != nil
		if gotMetricInc != p.inc {
			t.Errorf("ListPublicModelMetrics include mismatch for (%d, %q): got %v, want %v",
				p.status, p.errorCode, gotMetricInc, p.inc)
			continue
		}
		if p.inc {
			wantBPS := int64(10_000)
			if p.failed {
				wantBPS = 0
			}
			if *m.SuccessRateBPS != wantBPS {
				t.Errorf("ListPublicModelMetrics rate mismatch for (%d, %q): got %d, want %d",
					p.status, p.errorCode, *m.SuccessRateBPS, wantBPS)
			}
		}
	}
}
