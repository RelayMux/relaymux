package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// PaymentInbox is separate from the ledger's database and restore lifecycle.
type PaymentInbox struct {
	db *sql.DB
}

type PaymentReceipt struct {
	EventID      string
	OrderID      string
	SHA256       string
	ReceivedUnix int64
	Raw          []byte
	Seal         string
}

func OpenPaymentInbox(ctx context.Context, path string) (*PaymentInbox, error) {
	if strings.TrimSpace(path) == "" || path == ":memory:" {
		return nil, fmt.Errorf("%w: durable inbox file path required", domain.ErrInvalidConfig)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsnPath := filepath.ToSlash(path)
	if !strings.HasPrefix(dsnPath, "/") {
		dsnPath = "/" + dsnPath
	}
	dsn := url.URL{Scheme: "file", Path: dsnPath, RawQuery: "_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var foreignSchema bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master
		WHERE type = 'table' AND name NOT IN ('verified_paymux_receipts','sqlite_sequence'))`).Scan(&foreignSchema)
	if err != nil || foreignSchema {
		db.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: inbox path contains an unrelated database", domain.ErrInvalidConfig)
	}
	_, err = db.ExecContext(ctx, `PRAGMA journal_mode=WAL;
	CREATE TABLE IF NOT EXISTS verified_paymux_receipts (
		event_id TEXT PRIMARY KEY, order_id TEXT NOT NULL, payload_sha256 TEXT NOT NULL,
		received_unix BIGINT NOT NULL, body BLOB NOT NULL, receipt_seal TEXT NOT NULL,
		state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','processed','review')),
		result TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS idx_pending_paymux_receipts ON verified_paymux_receipts(received_unix, event_id)
		WHERE state = 'pending'`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &PaymentInbox{db: db}, nil
}

func (i *PaymentInbox) Close() error { return i.db.Close() }

func (i *PaymentInbox) SaveReceipt(ctx context.Context, r PaymentReceipt) (bool, error) {
	result, err := i.db.ExecContext(ctx, `INSERT INTO verified_paymux_receipts
		(event_id, order_id, payload_sha256, received_unix, body, receipt_seal)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (event_id) DO NOTHING`,
		r.EventID, r.OrderID, r.SHA256, r.ReceivedUnix, r.Raw, r.Seal)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 1 {
		return false, err
	}
	var order, digest string
	err = i.db.QueryRowContext(ctx, `SELECT order_id, payload_sha256 FROM verified_paymux_receipts WHERE event_id = ?`, r.EventID).Scan(&order, &digest)
	if err == nil && (order != r.OrderID || digest != r.SHA256) {
		err = domain.ErrConflict
	}
	return true, err
}

func (i *PaymentInbox) PendingReceipts(ctx context.Context, limit int) ([]PaymentReceipt, error) {
	rows, err := i.db.QueryContext(ctx, `SELECT event_id, order_id, payload_sha256, received_unix, body, receipt_seal
		FROM verified_paymux_receipts WHERE state = 'pending' ORDER BY received_unix, event_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	receipts := []PaymentReceipt{}
	for rows.Next() {
		var r PaymentReceipt
		if err := rows.Scan(&r.EventID, &r.OrderID, &r.SHA256, &r.ReceivedUnix, &r.Raw, &r.Seal); err != nil {
			return nil, err
		}
		receipts = append(receipts, r)
	}
	return receipts, rows.Err()
}

func (i *PaymentInbox) FinishReceipt(ctx context.Context, r PaymentReceipt, review bool, code string) error {
	state := "processed"
	if review {
		state = "review"
	}
	_, err := i.db.ExecContext(ctx, `UPDATE verified_paymux_receipts SET state = ?, result = ?
		WHERE event_id = ? AND payload_sha256 = ? AND state = 'pending'`, state, code, r.EventID, r.SHA256)
	return err
}
