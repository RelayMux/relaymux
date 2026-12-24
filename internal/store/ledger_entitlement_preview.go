package store

import (
	"context"
	"database/sql"
	"math"

	"github.com/RelayMux/relaymux/internal/domain"
)

type allowancePreview struct {
	Limit     *int64
	Used      int64
	LostMicro bool
}

// convertLedgerAllowance keeps the remaining entitlement separate from
// historical usage. Hard key budgets round down, plan entitlements round up.
func convertLedgerAllowance(limit *int64, used, rate int64, protectEntitlement bool) (allowancePreview, error) {
	out := allowancePreview{}
	if used < 0 {
		return out, domain.ErrInvalidConfig
	}
	if limit == nil {
		var err error
		out.Used, _, err = convertLedgerMicro(used, rate, true)
		return out, err
	}
	total, _, err := convertLedgerMicro(*limit, rate, protectEntitlement)
	if err != nil {
		return out, err
	}
	out.Limit = &total
	if used > *limit {
		excess, _, err := convertLedgerMicro(used-*limit, rate, true)
		if err != nil || excess > math.MaxInt64-total {
			return out, domain.ErrInvalidConfig
		}
		out.Used = total + excess
		return out, nil
	}
	sourceRemaining := *limit - used
	remaining, _, err := convertLedgerMicro(sourceRemaining, rate, protectEntitlement)
	if err != nil {
		return out, err
	}
	out.Used = total - remaining
	out.LostMicro = sourceRemaining > 0 && remaining == 0
	return out, nil
}

func previewKeyAllowances(ctx context.Context, db sqlQueryer, rate int64, report *LedgerPreflight) error {
	rows, err := db.QueryContext(ctx, `SELECT budget_micro, spent_micro FROM api_keys ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	report.Checks["key_budget_positive_remainder_below_one_micro"] = 0
	for rows.Next() {
		var limit sql.NullInt64
		var used int64
		if err := rows.Scan(&limit, &used); err != nil {
			return err
		}
		var fixed *int64
		if limit.Valid {
			fixed = &limit.Int64
		}
		target, err := convertLedgerAllowance(fixed, used, rate, false)
		if err != nil {
			return err
		}
		if target.LostMicro {
			report.Checks["key_budget_positive_remainder_below_one_micro"]++
		}
	}
	return rows.Err()
}
