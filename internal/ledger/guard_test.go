package ledger

import (
	"errors"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestEvaluateMargin(t *testing.T) {
	tests := []struct {
		name        string
		retail      MicroUnit
		cost        MicroUnit
		floorBps    int64
		wantAllowed bool
		wantBps     int64
		wantErr     error
	}{
		{
			name:        "healthy positive margin",
			retail:      12_000_000,
			cost:        4_200_000,
			floorBps:    1_000, // 10%
			wantAllowed: true,
			wantBps:     6_500, // 65.00%
		},
		{
			name:        "exact floor boundary allowed",
			retail:      10_000_000,
			cost:        9_000_000,
			floorBps:    1_000,
			wantAllowed: true,
			wantBps:     1_000,
		},
		{
			name:        "negative margin inversion blocked",
			retail:      12_000_000,
			cost:        21_720_000,
			floorBps:    0,
			wantAllowed: false,
			wantBps:     -8_100, // -81.00%
			wantErr:     domain.ErrMarginInversion,
		},
		{
			name:        "fractional negative deficit floors downward",
			retail:      3,
			cost:        4,
			floorBps:    -3_333,
			wantAllowed: false,
			wantBps:     -3_334,
			wantErr:     domain.ErrMarginInversion,
		},
		{
			name:    "non-positive retail rejected",
			retail:  0,
			cost:    100,
			wantErr: domain.ErrInvalidConfig,
		},
		{
			name:    "negative cost rejected",
			retail:  100,
			cost:    -1,
			wantErr: domain.ErrInvalidConfig,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EvaluateMargin(tc.retail, tc.cost, tc.floorBps)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if errors.Is(tc.wantErr, domain.ErrMarginInversion) && got.MarginBps != tc.wantBps {
					t.Fatalf("marginBps = %d, want %d", got.MarginBps, tc.wantBps)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got.Allowed != tc.wantAllowed || got.MarginBps != tc.wantBps {
				t.Fatalf("got %+v, want allowed=%v bps=%d", got, tc.wantAllowed, tc.wantBps)
			}
		})
	}
}
