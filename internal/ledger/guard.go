package ledger

import (
	"fmt"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
)

// MicroUnit represents 1e-6 of the gateway base currency so accounting never relies on binary floats.
type MicroUnit int64

// EntryAction enumerates the three CAS ledger transitions implemented in M1.
type EntryAction string

const (
	ActionHold    EntryAction = "hold"
	ActionSettle  EntryAction = "settle"
	ActionRelease EntryAction = "release"
)

// MarginVerdict captures exact gross margin evaluation for a (model, provider) route.
type MarginVerdict struct {
	RetailMicro MicroUnit
	CostMicro   MicroUnit
	ProfitMicro MicroUnit
	MarginBps   int64
	MinFloorBps int64
	Allowed     bool
}

// EvaluateMargin checks whether retail pricing clears the configured gross-margin floor
// using integer basis points (100 bps = 1.00%). Zero or negative retail prices are rejected.
func EvaluateMargin(retailMicro, costMicro MicroUnit, minFloorBps int64) (MarginVerdict, error) {
	if retailMicro <= 0 {
		return MarginVerdict{}, fmt.Errorf("%w: retail price must be positive", domain.ErrInvalidConfig)
	}
	if costMicro < 0 {
		return MarginVerdict{}, fmt.Errorf("%w: upstream cost cannot be negative", domain.ErrInvalidConfig)
	}

	profit := retailMicro - costMicro
	// Floor division toward negative infinity ensures fractional deficits never round up past a floor.
	ratio := new(big.Int).Mul(big.NewInt(int64(profit)), big.NewInt(10_000))
	ratio.Div(ratio, big.NewInt(int64(retailMicro)))
	if !ratio.IsInt64() {
		return MarginVerdict{}, fmt.Errorf("%w: margin out of range", domain.ErrInvalidConfig)
	}
	marginBps := ratio.Int64()
	allowed := marginBps >= minFloorBps

	verdict := MarginVerdict{
		RetailMicro: retailMicro,
		CostMicro:   costMicro,
		ProfitMicro: profit,
		MarginBps:   marginBps,
		MinFloorBps: minFloorBps,
		Allowed:     allowed,
	}
	if !allowed {
		return verdict, fmt.Errorf("%w: margin %d bps below floor %d bps", domain.ErrMarginInversion, marginBps, minFloorBps)
	}
	return verdict, nil
}
