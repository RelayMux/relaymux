package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const billingSnapshotPrefix = "compute_billing:"
const billingConnectionPrefix = "compute_billing_conn:"

func billingSnapshotKey(driver domain.ComputeDriverType, account, period string) string {
	return billingSnapshotPrefix + string(driver) + ":" + account + ":" + period
}

type computeBillingPointer struct {
	Account  string                                          `json:"billing_account_id"`
	Attempts map[string]domain.ComputeBillingConnectionState `json:"attempts"`
}

func readBillingSetting(ctx context.Context, tx *sql.Tx, s *Store, key string, out any) error {
	var raw string
	err := tx.QueryRowContext(ctx, s.rebind("SELECT value_json FROM settings WHERE key=?"), key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), out)
}

func (s *Store) writeBillingSetting(ctx context.Context, tx *sql.Tx, actor domain.Actor, key string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO settings(key,value_json,revision,updated_by,updated_at)
		VALUES (?,?,1,?,?) ON CONFLICT(key) DO UPDATE SET
		value_json=excluded.value_json,revision=settings.revision+1,updated_by=excluded.updated_by,updated_at=excluded.updated_at`),
		key, string(raw), actor.UserID, s.nowParam(time.Now().UTC()))
	return err
}

// SaveComputeBilling commits the account snapshot, connection pointer and audit event together.
func (s *Store) SaveComputeBilling(ctx context.Context, actor domain.Actor, conn domain.ComputeConnection, sample domain.ComputeBillingPeriodSnapshot) error {
	if !domain.ValidComputeBillingID(conn.ID) || sample.Driver != conn.Driver ||
		(sample.Driver != domain.ComputeDriverModal && sample.Driver != domain.ComputeDriverRunpod) ||
		sample.LastAttemptAt == nil || sample.BillingAccountID != "" && !domain.ValidComputeBillingID(sample.BillingAccountID) {
		return domain.ErrInvalidConfig
	}
	if _, err := domain.ComputeBillingMonth(sample.Period, *sample.LastAttemptAt); err != nil {
		return err
	}
	switch sample.SyncState {
	case domain.BillingSynced:
		if sample.BillingAccountID == "" || sample.Summary == nil || sample.Summary.Currency != domain.USD || sample.LastSyncedAt == nil {
			return domain.ErrInvalidConfig
		}
	case domain.BillingFailed:
		if sample.LastError == "" || len(sample.LastError) > 200 || sample.Summary != nil {
			return domain.ErrInvalidConfig
		}
	default:
		return domain.ErrInvalidConfig
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	check := "SELECT id FROM compute_connections WHERE id=? AND updated_at=?"
	if s.driver == DriverPostgres {
		// This namespace is independent of billing, commerce and ledger settings.
		const lockKey int64 = 0x524D4342494C4C
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
			return err
		}
		check += " FOR UPDATE"
	}
	var id string
	if err = tx.QueryRowContext(ctx, s.rebind(check), conn.ID, s.nowParam(conn.UpdatedAt)).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrConflict
		}
		return err
	}

	ptrKey := billingConnectionPrefix + conn.ID
	ptr := computeBillingPointer{}
	if err = readBillingSetting(ctx, tx, s, ptrKey, &ptr); err != nil {
		return err
	}
	if previous := ptr.Attempts[sample.Period].LastAttemptAt; previous != nil && !sample.LastAttemptAt.After(*previous) {
		return nil
	}
	if sample.BillingAccountID == "" {
		sample.BillingAccountID = ptr.Account
		if conn.Driver == domain.ComputeDriverModal && domain.ValidComputeBillingID(conn.WorkspaceID) {
			sample.BillingAccountID = conn.WorkspaceID
		}
	}
	if ptr.Account != sample.BillingAccountID || ptr.Attempts == nil {
		ptr = computeBillingPointer{Account: sample.BillingAccountID, Attempts: make(map[string]domain.ComputeBillingConnectionState)}
	}
	ptr.Attempts[sample.Period] = sample.ComputeBillingConnectionState
	if err = s.writeBillingSetting(ctx, tx, actor, ptrKey, ptr); err != nil {
		return err
	}
	if ptr.Account != "" {
		if err = s.saveBillingAccount(ctx, tx, actor, sample); err != nil {
			return err
		}
	}
	if err = s.audit(ctx, tx, actor, "compute.billing.sync", conn.ID, map[string]string{
		"driver": string(conn.Driver), "period": sample.Period, "sync_state": sample.SyncState,
	}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) saveBillingAccount(ctx context.Context, tx *sql.Tx, actor domain.Actor, sample domain.ComputeBillingPeriodSnapshot) error {
	key := billingSnapshotKey(sample.Driver, sample.BillingAccountID, sample.Period)
	var previous domain.ComputeBillingPeriodSnapshot
	if err := readBillingSetting(ctx, tx, s, key, &previous); err != nil {
		return err
	}
	if previous.LastAttemptAt != nil && !sample.LastAttemptAt.After(*previous.LastAttemptAt) {
		return nil
	}
	if sample.SyncState == domain.BillingFailed && previous.Period != "" {
		previous.SyncState, previous.LastAttemptAt, previous.LastError = sample.SyncState, sample.LastAttemptAt, sample.LastError
		sample = previous
	}
	return s.writeBillingSetting(ctx, tx, actor, key, sample)
}

// ComputeBillingSnapshots reads the connection and account rows in one statement.
func (s *Store) ComputeBillingSnapshots(ctx context.Context, period string, connections []domain.ComputeConnection) (map[string]domain.ComputeBillingPeriodSnapshot, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT key,value_json FROM settings
		WHERE key LIKE ? ESCAPE '^' OR key LIKE ? ESCAPE '^'`),
		"compute^_billing:%:"+period, "compute^_billing^_conn:%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	pointers := make(map[string]computeBillingPointer)
	accounts := make(map[string]domain.ComputeBillingPeriodSnapshot)
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		if id, ok := strings.CutPrefix(key, billingConnectionPrefix); ok {
			var ptr computeBillingPointer
			if err := json.Unmarshal([]byte(raw), &ptr); err != nil {
				return nil, fmt.Errorf("invalid compute billing pointer: %w", err)
			}
			pointers[id] = ptr
		} else {
			var sample domain.ComputeBillingPeriodSnapshot
			if err := json.Unmarshal([]byte(raw), &sample); err != nil {
				return nil, fmt.Errorf("invalid compute billing snapshot: %w", err)
			}
			accounts[key] = sample
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return billingSnapshotsForConnections(period, connections, pointers, accounts), nil
}

func billingSnapshotsForConnections(period string, connections []domain.ComputeConnection, pointers map[string]computeBillingPointer,
	accounts map[string]domain.ComputeBillingPeriodSnapshot) map[string]domain.ComputeBillingPeriodSnapshot {
	out := make(map[string]domain.ComputeBillingPeriodSnapshot)
	for _, conn := range connections {
		if conn.Driver != domain.ComputeDriverModal && conn.Driver != domain.ComputeDriverRunpod {
			continue
		}
		ptr := pointers[conn.ID]
		account := ptr.Account
		if conn.Driver == domain.ComputeDriverModal && domain.ValidComputeBillingID(conn.WorkspaceID) {
			account = conn.WorkspaceID
		}
		sample, found := accounts[billingSnapshotKey(conn.Driver, account, period)]
		if !found {
			sample = domain.ComputeBillingPeriodSnapshot{
				Driver: conn.Driver, BillingAccountID: account, Period: period, DetailStatus: domain.BillingDetailUnavailable,
				ComputeBillingConnectionState: domain.ComputeBillingConnectionState{SyncState: domain.BillingPending},
			}
		}
		local := ptr.Attempts[period]
		if (ptr.Account == account || ptr.Account == "") && local.SyncState == domain.BillingFailed &&
			local.LastAttemptAt != nil && (sample.LastAttemptAt == nil || local.LastAttemptAt.After(*sample.LastAttemptAt)) {
			sample.SyncState, sample.LastAttemptAt, sample.LastError = local.SyncState, local.LastAttemptAt, local.LastError
		}
		if sample.Summary == nil && sample.SyncState == domain.BillingFailed {
			sample.DetailStatus = domain.BillingDetailError
		}
		out[conn.ID] = sample
	}
	return out
}
