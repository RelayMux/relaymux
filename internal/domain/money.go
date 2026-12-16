package domain

import (
	"fmt"
	"math"
)

// MicroScale defines exact fixed-point monetary precision: 1 credit = 1,000,000 micro-credits.
const (
	MicroScale   int64 = 1_000_000
	TokensPer1M  int64 = 1_000_000
	MaxSafeInt64 int64 = math.MaxInt64
)

// MicroCredits stores exact fixed-point gateway currency amounts without binary floats.
type MicroCredits int64

// CeilDivInt64 computes ceil(num / den) for non-negative num and positive den without float drift.
func CeilDivInt64(num, den int64) int64 {
	if num <= 0 || den <= 0 {
		return 0
	}
	return 1 + (num-1)/den
}

// FormatMicroCredits formats fixed-point micro-credits with 6 decimal digits.
func FormatMicroCredits(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	whole := v / MicroScale
	frac := v % MicroScale
	if neg {
		return fmt.Sprintf("-%d.%06d", whole, frac)
	}
	return fmt.Sprintf("%d.%06d", whole, frac)
}
