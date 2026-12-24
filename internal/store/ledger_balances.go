package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ConversionReceipt struct {
	Account   string `json:"account"`
	CNY       int64  `json:"cny_micro,string"`
	USD       int64  `json:"usd_micro,string"`
	Remainder int64  `json:"remainder_numerator,string"`
}

func (s *Store) convertBalances(ctx context.Context, tx *sql.Tx, epoch LedgerCurrency, now time.Time) error {
	rows, err := tx.QueryContext(ctx, "SELECT u.id,u.balance_micro,COALESCE(d.debt_micro,0) FROM users u LEFT JOIN user_debts d ON d.user_id=u.id ORDER BY u.id")
	if err != nil {
		return err
	}
	type account struct {
		user         string
		wallet, debt int64
	}
	var accounts []account
	for rows.Next() {
		var item account
		if err := rows.Scan(&item.user, &item.wallet, &item.debt); err != nil {
			rows.Close()
			return err
		}
		accounts = append(accounts, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range accounts {
		for _, receipt := range []ConversionReceipt{{Account: "wallet", CNY: item.wallet}, {Account: "debt", CNY: item.debt}} {
			receipt.USD, receipt.Remainder, err = convertLedgerMicro(receipt.CNY, epoch.RatePPM, receipt.Account == "wallet")
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, s.rebind("INSERT INTO ledger_conversion_receipts(batch_id,subject_id,account,cny_micro,usd_micro,remainder) VALUES(?,?,?,?,?,?)"), epoch.BatchID, item.user, receipt.Account, receipt.CNY, receipt.USD, receipt.Remainder); err != nil {
				return err
			}
			if receipt.Account == "wallet" {
				_, err = tx.ExecContext(ctx, s.rebind("UPDATE users SET balance_micro=?,version=version+1,updated_at=? WHERE id=?"), receipt.USD, s.nowParam(now), item.user)
			} else if receipt.CNY > 0 {
				_, err = tx.ExecContext(ctx, s.rebind("UPDATE user_debts SET debt_micro=?,updated_at=? WHERE user_id=?"), receipt.USD, s.nowParam(now), item.user)
			}
			if err != nil {
				return err
			}
			if receipt.CNY == 0 {
				continue
			}
			sign := int64(1)
			if receipt.Account == "debt" {
				sign = -1
			}
			for _, entry := range []struct {
				direction                  string
				generation, delta, balance int64
			}{{"close", 1, -sign * receipt.CNY, 0}, {"open", 2, sign * receipt.USD, sign * receipt.USD}} {
				key := "cutover:" + epoch.BatchID + ":" + item.user + ":" + receipt.Account + ":" + entry.direction
				stmt := "INSERT INTO ledger_entries(id,user_id,event_type,delta_micro,balance_after_micro,note,idempotency_key,created_at,ledger_generation) VALUES(?,?,?,?,?,?,?,?,?)"
				if _, err = tx.ExecContext(ctx, s.rebind(stmt), newID("ldg"), item.user, "migration_"+receipt.Account+"_"+entry.direction, entry.delta, entry.balance, epoch.BatchID, key, s.nowParam(now), entry.generation); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Store) UserConversionReceipts(ctx context.Context, user string) (LedgerCurrency, []ConversionReceipt, error) {
	epoch, err := s.LedgerCurrency(ctx)
	if err != nil || epoch.Generation == 1 {
		return epoch, nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.rebind("SELECT account,cny_micro,usd_micro,remainder FROM ledger_conversion_receipts WHERE batch_id=? AND subject_id=? ORDER BY account"), epoch.BatchID, user)
	if err != nil {
		return epoch, nil, err
	}
	defer rows.Close()
	var out []ConversionReceipt
	for rows.Next() {
		var receipt ConversionReceipt
		if err := rows.Scan(&receipt.Account, &receipt.CNY, &receipt.USD, &receipt.Remainder); err != nil {
			return epoch, nil, err
		}
		out = append(out, receipt)
	}
	if err := rows.Err(); err != nil {
		return epoch, nil, err
	}
	if len(out) == 0 {
		return epoch, nil, domain.ErrNotFound
	}
	return epoch, out, nil
}
