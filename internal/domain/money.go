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
	return (num + den - 1) / den
}

// MulDivCeilInt64 computes ceil((a * b) / den) safely using 128-bit style split to avoid int64 overflow.
func MulDivCeilInt64(a, b, den int64) int64 {
	if a <= 0 || b <= 0 || den <= 0 {
		return 0
	}
	hi, lo := mul64(uint64(a), uint64(b))
	q, r := div128(hi, lo, uint64(den))
	if r > 0 {
		q++
	}
	if q > uint64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(q)
}

func mul64(x, y uint64) (hi, lo uint64) {
	const mask32 = 1<<32 - 1
	x0, x1 := x&mask32, x>>32
	y0, y1 := y&mask32, y>>32

	w0 := x0 * y0
	t := x1*y0 + (w0 >> 32)
	w1 := t & mask32
	w2 := t >> 32
	w1 += x0 * y1

	hi = x1*y1 + w2 + (w1 >> 32)
	lo = x * y
	return hi, lo
}

func div128(hi, lo, d uint64) (q, r uint64) {
	if hi == 0 {
		return lo / d, lo % d
	}
	// Long binary division for exactness across all 128-bit products.
	var rem uint64
	for i := 127; i >= 0; i-- {
		rem = (rem << 1) | bitAt128(hi, lo, i)
		if rem >= d {
			rem -= d
			if i < 64 {
				q |= 1 << uint(i)
			} else {
				return math.MaxUint64, 0
			}
		}
	}
	return q, rem
}

func bitAt128(hi, lo uint64, i int) uint64 {
	if i >= 64 {
		return (hi >> uint(i-64)) & 1
	}
	return (lo >> uint(i)) & 1
}

// ComputeTokenChargeMicro calculates exact billable micro-credits for token usage (rounding up per component).
// Callers must pass uncachedInputTokens (excluding cachedInputTokens) to prevent double-billing.
func ComputeTokenChargeMicro(m Model, uncachedInput, output, cachedInput, cacheWrite, reasoning int64) int64 {
	if m.BillingMode == BillingPerCall {
		if m.FixedMicro < 0 {
			return 0
		}
		return m.FixedMicro
	}
	var total int64
	if uncachedInput > 0 && m.InputMicroPer1M > 0 {
		total = satAddInt64(total, MulDivCeilInt64(uncachedInput, m.InputMicroPer1M, TokensPer1M))
	}
	billableOut := output + reasoning
	if billableOut > 0 && m.OutputMicroPer1M > 0 {
		total = satAddInt64(total, MulDivCeilInt64(billableOut, m.OutputMicroPer1M, TokensPer1M))
	}
	if cachedInput > 0 && m.CacheReadMicroPer1M > 0 {
		total = satAddInt64(total, MulDivCeilInt64(cachedInput, m.CacheReadMicroPer1M, TokensPer1M))
	}
	if cacheWrite > 0 && m.CacheWriteMicroPer1M > 0 {
		total = satAddInt64(total, MulDivCeilInt64(cacheWrite, m.CacheWriteMicroPer1M, TokensPer1M))
	}
	return total
}

func satAddInt64(a, b int64) int64 {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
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
