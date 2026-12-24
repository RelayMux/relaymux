package pricingsync

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

// Cell values from the OpenAI Standard pricing document observed 2026-12-24.
// The reduced fixture adds a synthetic zero-rate row to distinguish free from N/A.
const standardFixture = `# Pricing
Use **Long** thresholds and **Short** rates up to 272,000 input tokens, including cached input. Above 272,000 input tokens, long-context prices apply to all input and output tokens for the request.
Prices per 1M tokens.
Standard

### Standard pricing data
` + openAIHeaderTiered + `
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gpt-6.3-astra | $8.00 | $40.00 | $0.40 | $10.00 | $20.00 | $16.00 | $60.00 | $0.80 | $20.00 | $40.00 |

` + openAIHeaderFlat + `
| --- | --- | --- | --- |
| sample-free | $0 | $0 | - |

<a id="next"></a>
`

func TestOpenAIStandardReferenceDimensions(t *testing.T) {
	rows, err := parseOpenAIStandard([]byte(standardFixture))
	if err != nil || len(rows) != 13 {
		t.Fatalf("expected 13 prices, got %d, %v", len(rows), err)
	}
	for _, tc := range []struct {
		index            int
		micro, retention int64
		context          string
	}{
		{0, 8_000_000, 0, "short"}, {1, 40_000_000, 0, "short"}, {2, 400_000, 0, "short"},
		{3, 10_000_000, 30, "short"}, {4, 20_000_000, 720, "short"}, {5, 16_000_000, 0, "long"},
		{6, 60_000_000, 0, "long"}, {7, 800_000, 0, "long"}, {8, 20_000_000, 30, "long"}, {9, 40_000_000, 720, "long"},
	} {
		p := rows[tc.index]
		if p.Model != "gpt-6.3-astra" || p.PriceMicro != tc.micro || p.Retention != tc.retention || p.Basis != 1_000_000 ||
			p.Context != tc.context || p.ContextLimit != 272_000 || p.State != "priced" {
			t.Errorf("price %d: %+v", tc.index, p)
		}
	}
	if rows[10].State != "priced" || rows[10].PriceMicro != 0 || rows[12].State != "not_applicable" {
		t.Fatal("explicit zero and inapplicable price must be distinguishable")
	}
	for _, edit := range [][2]string{{"per 1M tokens", "per token"}, {"Short context input", "Short context output"},
		{"$8.00", "¥8.00"}, {"$8.00", "-"}, {"$8.00", "$9000000000000000000000"}, {"<a id=", "incomplete id="},
		{"gpt-6.3-astra", "gpt-6.3-astra (<100K context length)"}} {
		if _, err := parseOpenAIStandard([]byte(strings.Replace(standardFixture, edit[0], edit[1], 1))); err == nil {
			t.Errorf("accepted changed source: %v", edit)
		}
	}
}

func TestLiteLLMDiscoveryReferenceExactAndMissing(t *testing.T) {
	rows, err := parseLiteLLMDiscovery([]byte(`{"openai/exact-2026-01":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":4e-7,"output_cost_per_token":0,"cache_read_input_token_cost":-1},"image":{"litellm_provider":"example","mode":"image_generation"}}`))
	if err != nil || len(rows) != 4 {
		t.Fatalf("expected 4 entries, got %d, %v", len(rows), err)
	}
	if rows[0].Model != "openai/exact-2026-01" || rows[0].PriceMicro != 2 || rows[0].Basis != 5 || rows[0].State != "priced" ||
		rows[1].PriceMicro != 0 || rows[1].State != "priced" || rows[2].State != "unsupported" || rows[3].State != "missing" {
		t.Fatalf("unexpected discovery entries: %+v", rows)
	}
	if _, _, ok := referenceAmount("1e-99", 1); ok {
		t.Fatal("accepted oversized basis")
	}
	if _, err := parseLiteLLMDiscovery([]byte(`{"a":{"litellm_provider":"b","mode":"chat"},"a":{"litellm_provider":"b","mode":"chat"}}`)); err == nil {
		t.Fatal("duplicate exact ID accepted")
	}
}

func TestReferenceDiffPreservesExactIdentityAndRateDirection(t *testing.T) {
	prior := []domain.ReferencePrice{
		{ReferenceKey: domain.ReferenceKey{Model: "exact-v1", Meter: "input_tokens"}, State: "priced", PriceMicro: 1, Basis: 3},
		{ReferenceKey: domain.ReferenceKey{Model: "exact-v1", Meter: "output_tokens"}, State: "priced", PriceMicro: 2, Basis: 3},
	}
	next := []domain.ReferencePrice{
		{ReferenceKey: prior[0].ReferenceKey, State: "priced", PriceMicro: 1, Basis: 2, SourceLabel: "annotated billing label"},
		{ReferenceKey: domain.ReferenceKey{Model: "exact-v2", Meter: "output_tokens"}, State: "priced", PriceMicro: 2, Basis: 3},
	}
	_, summary := CompareReferences(prior, next)
	if summary.Raised != 1 || summary.Removed != 1 || summary.Added != 1 || summary.Changed != 0 {
		t.Fatalf("expected exact rate comparison and independent version keys: %+v", summary)
	}
}

type referenceClientFunc func(*http.Request, egress.RequestOptions) (*http.Response, error)

func (f referenceClientFunc) Do(r *http.Request, opts egress.RequestOptions) (*http.Response, error) {
	return f(r, opts)
}

func TestReferenceRefreshKeepsCandidateAndCustomerPrices(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	actor := domain.Actor{UserID: "reviewer"}
	commerce, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	src, err := FindReferenceSource(domain.PriceSourceOpenAIStandard)
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(st, nil)
	logger := slog.New(slog.DiscardHandler)
	status, body, etag, wantCondition := http.StatusOK, standardFixture, `"one"`, ""
	offline := false
	raises := 0
	observe := func(_ context.Context, source string) {
		if source != src.ID {
			t.Fatalf("unexpected increase source %s", source)
		}
		raises++
	}
	client := referenceClientFunc(func(r *http.Request, opts egress.RequestOptions) (*http.Response, error) {
		if r.URL.String() != src.URL || r.Header.Get("If-None-Match") != wantCondition || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Cookie") != "" || !opts.NoRedirect || opts.Mode != domain.EgressDirect {
			t.Fatal("unexpected public reference request")
		}
		if offline {
			return nil, errors.New("fixture network is disconnected")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Etag": []string{etag}}}, nil
	})
	refresh := func(want error) domain.ReferenceSourceState {
		t.Helper()
		if err := svc.refreshReference(ctx, client, src, true, logger, observe); !errors.Is(err, want) {
			t.Fatalf("refresh error: got %v, want %v", err, want)
		}
		state, err := st.ReferenceSource(ctx, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	first := refresh(nil)
	if first.Enabled || first.LatestID == "" || first.ETag != etag || first.LastSuccess == 0 {
		t.Fatal(first)
	}
	status, wantCondition = http.StatusNotModified, etag
	if repeated := refresh(nil); repeated.LatestID != first.LatestID || repeated.PreviousID != "" {
		t.Fatal(repeated)
	}
	offline = true
	if failed := refresh(domain.ErrUpstreamUnavailable); failed.LatestID != first.LatestID || failed.LastSuccess != first.LastSuccess || failed.LastError == "" {
		t.Fatal(failed)
	}
	offline = false
	status, body = http.StatusOK, "redesigned page"
	if failed := refresh(domain.ErrUpstreamUnavailable); failed.LatestID != first.LatestID || failed.LastError == "" {
		t.Fatal(failed)
	}
	body, etag = strings.Replace(standardFixture, "$8.00", "$9.00", 1), `"two"`
	updated := refresh(nil)
	if updated.LatestID == first.LatestID || updated.PreviousID != first.LatestID || updated.LastError != "" {
		t.Fatal(updated)
	}
	v, rows, err := st.ReferenceVersion(ctx, updated.LatestID)
	if err != nil {
		t.Fatal(err)
	}
	_, old, err := st.ReferenceVersion(ctx, first.LatestID)
	if err != nil {
		t.Fatal(err)
	}
	_, summary := CompareReferences(old, rows)
	if summary.Raised != 1 || summary.Removed != 0 {
		t.Fatal(summary)
	}
	wantCondition = etag
	if state := refresh(nil); state.LatestID != updated.LatestID || state.PreviousID != first.LatestID {
		t.Fatalf("duplicate version: %+v", state)
	}
	if raises != 1 {
		t.Fatalf("wanted one immediate risk assessment after deduplication, got %d", raises)
	}
	if err := st.VerifyReferenceVersion(ctx, actor, v.ID, v.Digest, "Compared with source", time.Now().Add(-ReferenceMaxAge)); err != nil {
		t.Fatal(err)
	}
	if latest, err := st.CommerceSettings(ctx); err != nil || latest != commerce {
		t.Fatalf("reference refresh changed CNY commerce: %+v, %v", latest, err)
	}
}

func TestLivePriceReferenceSources(t *testing.T) {
	if os.Getenv("RELAYMUX_TEST_LIVE_PRICE_REFERENCES") != "1" {
		t.Skip("external pricing feeds are opt-in")
	}
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := NewService(st, egress.NewPool(egress.Options{}))
	logger := slog.New(slog.DiscardHandler)
	for _, src := range ReferenceSources() {
		t.Run(src.ID, func(t *testing.T) {
			ctx := t.Context()
			if err := svc.RefreshReference(ctx, src.ID, logger, nil); err != nil {
				t.Fatalf("public feed check: %v", err)
			}
			state, err := st.ReferenceSource(ctx, src.ID)
			if err != nil || state.LastSuccess == 0 || state.LatestID == "" {
				t.Fatalf("public feed result: %+v %v", state, err)
			}
			version, prices, err := st.ReferenceVersion(ctx, state.LatestID)
			if err != nil || len(prices) == 0 || len(prices) != version.EntryCount {
				t.Fatalf("persisted reference version: %+v %v", version, err)
			}
			t.Logf("%d normalized entries, source digest %s", len(prices), version.SourceDigest)
		})
	}
}
