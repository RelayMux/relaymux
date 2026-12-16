package pricing

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestConvertLine(t *testing.T) {
	for _, tc := range []struct {
		quantity, price, basis int64
		src, dst               domain.Currency
		rate, want             int64
	}{
		{1, 500000, 1, domain.USD, domain.CNY, 7200000, 3600000},
		{1, 3600000, 1, domain.CNY, domain.USD, 7200000, 500000},
		{1, 100000, 1000000, domain.USD, domain.CNY, 7200000, 1},
		{75000, 600000, 60000, domain.CNY, domain.CNY, 0, 750000},
		{math.MaxInt64, math.MaxInt64, math.MaxInt64, domain.USD, domain.USD, 0, math.MaxInt64},
	} {
		got, err := ConvertLine(tc.quantity, tc.price, tc.basis, tc.src, tc.dst, tc.rate)
		if err != nil || got != tc.want {
			t.Fatalf("%+v got %d, %v", tc, got, err)
		}
	}
	for _, rate := range []int64{0, 3999999, 10000001, 7200000} {
		if _, err := ConvertLine(math.MaxInt64, 100, 1, domain.USD, domain.CNY, rate); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Fatal(err)
		}
	}
	for _, s := range []string{"-1", "0", "10.000001", "10000", "1e99999", "3.99999999"} {
		if _, err := parseRate(json.Number(s)); err == nil {
			t.Fatal(s)
		}
	}
	if got, err := parseRate("7.1234565"); err != nil || got != 7123457 {
		t.Fatal(got, err)
	}
}

type fxReplies map[string]string

func (r fxReplies) Do(req *http.Request, opts egress.RequestOptions) (*http.Response, error) {
	data, ok := r[req.URL.String()]
	if !ok || opts.Mode != domain.EgressDirect {
		return nil, errors.New("unexpected request")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
}

func TestFXRefresh(t *testing.T) {
	st, err := store.Open(t.Context(), store.Config{DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC)
	replies := fxReplies{primaryFX: `{"date":"2026-12-15","base":"USD","quote":"CNY","rate":7.24}`}
	a := domain.Actor{UserID: "admin"}
	svc := NewFXService(st, replies, slog.Default())
	svc.now = func() time.Time { return now }
	q, err := svc.Sync(t.Context(), a)
	if err != nil || q.RatePPM != 7240000 || q.Source != "frankfurter:ECB" {
		t.Fatal(q, err)
	}
	replies[primaryFX] = `{"date":"2026-12-15","base":"CNY","quote":"USD","rate":7.24}`
	replies[secondaryFX] = `{"result":"success","base_code":"USD","time_last_update_unix":1797379351,"rates":{"CNY":7.123456}}`
	fallback, err := svc.Sync(t.Context(), a)
	if err != nil || fallback.Source != "open.er-api.com" || fallback.RatePPM != 7123456 {
		t.Fatal(fallback, err)
	}
	now = now.Add(72 * time.Hour)
	replies[primaryFX] = `{"date":"2026-12-15","base":"USD","quote":"CNY","rate":7.11}`
	if _, err := svc.Sync(t.Context(), a); err == nil {
		t.Fatal("stale feeds accepted")
	}
	actual, err := st.LatestFX(t.Context())
	if err != nil || actual.ID != fallback.ID || !actual.Stale(now) {
		t.Fatal(actual, err)
	}
}
