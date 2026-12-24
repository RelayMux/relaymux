package pricing

import (
	"encoding/json"
	"math/big"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ProjectLegacyAmount rounds the CNY display value once, independently of
// accounting. The migration rate is immutable even after the market moves.
func ProjectLegacyAmount(micro, rate int64) (int64, error) {
	if rate < domain.FXMinPPM || rate > domain.FXMaxPPM {
		return 0, invalid("invalid migration exchange rate")
	}
	n := new(big.Int).Mul(big.NewInt(micro), big.NewInt(rate))
	if n.Sign() < 0 {
		n.Sub(n, big.NewInt(domain.FXScale/2))
	} else {
		n.Add(n, big.NewInt(domain.FXScale/2))
	}
	n.Quo(n, big.NewInt(domain.FXScale))
	if !n.IsInt64() {
		return 0, invalid("legacy projection overflow")
	}
	return n.Int64(), nil
}

func ProjectLegacyUsage(row *domain.UsageRecord, rate int64) error {
	for _, field := range []*int64{&row.ChargeMicro, &row.WalletDebitMicro, &row.DebtMicro, &row.AllowanceMicro} {
		value, err := ProjectLegacyAmount(*field, rate)
		if err != nil {
			return err
		}
		*field = value
	}
	if len(row.LineItems) == 0 {
		return nil
	}
	var lines []Line
	if err := decodeSpec(string(row.LineItems), &lines); err != nil {
		return err
	}
	for i := range lines {
		line := &lines[i]
		if line.Basis <= 0 || line.Price < 0 || line.Amount < 0 || !line.Meter.valid() {
			return invalid("invalid legacy line item")
		}
		price := big.NewRat(line.Price, line.Basis)
		price.Mul(price, big.NewRat(rate, domain.FXScale))
		if !price.Num().IsInt64() || !price.Denom().IsInt64() {
			return invalid("legacy unit price exceeds int64")
		}
		line.Price, line.Basis = price.Num().Int64(), price.Denom().Int64()
		var err error
		line.Amount, err = ProjectLegacyAmount(line.Amount, rate)
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(lines)
	row.LineItems = raw
	return err
}
