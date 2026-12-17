package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// sqlQueryer is implemented by both *sql.DB and *sql.Tx so read paths can share
// one connection/transaction without nested transactions or SQLite deadlocks.
type sqlQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// withReadSnapshot runs fn against one read-only transaction. PostgreSQL uses
// REPEATABLE READ for a stable MVCC snapshot; SQLite uses the default deferred
// read transaction on the store's single connection for the same consistency.
func (s *Store) withReadSnapshot(ctx context.Context, fn func(sqlQueryer) error) error {
	opts := &sql.TxOptions{ReadOnly: true}
	if s.driver == DriverPostgres {
		opts.Isolation = sql.LevelRepeatableRead
	}
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// ceilMicrosecond rounds t up to PostgreSQL TIMESTAMPTZ microsecond precision.
// pgx truncates encoded time.Time values to microseconds; ceiling keeps both
// inclusive lower bounds and exclusive upper bounds exact against stored rows.
func ceilMicrosecond(t time.Time) time.Time {
	t = t.UTC()
	if rem := t.Nanosecond() % int(time.Microsecond); rem != 0 {
		t = t.Add(time.Duration(int(time.Microsecond)-rem) * time.Nanosecond)
	}
	return t
}

// sqliteSecondPrefix formats UTC whole seconds without the trailing Z. SQLite
// stores created_at as variable-precision RFC3339Nano text, so comparing
// "...:00Z" against "...:00.5Z" misorders '.' below 'Z'. A prefix lacking Z
// keeps the predicate indexed and sorts before both whole-second and fractional
// timestamps in the same second.
func sqliteSecondPrefix(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05")
}

// usageTimeCond builds the shared usage_records time predicate used by /usage,
// trends, and legacy analytics. lower: column >= t; upper: column < t.
func (s *Store) usageTimeCond(column string, t time.Time, upper bool) (string, []any) {
	t = t.UTC()
	if s.driver == DriverPostgres {
		bound := ceilMicrosecond(t)
		if upper {
			return column + " < ?", []any{bound}
		}
		return column + " >= ?", []any{bound}
	}
	prefix := sqliteSecondPrefix(t)
	if t.Nanosecond() == 0 {
		if upper {
			return column + " < ?", []any{prefix}
		}
		return column + " >= ?", []any{prefix}
	}
	next := t.Truncate(time.Second).Add(time.Second).UTC().Format("2006-01-02T15:04:05")
	frac := fmt.Sprintf("%09d", t.Nanosecond())
	fracExpr := "CASE WHEN substr(" + column + ", 20, 1) = '.' THEN substr(replace(substr(" + column + ", 21), 'Z', '000000000'), 1, 9) ELSE '000000000' END"
	if upper {
		cond := "(" + column + " < ? AND (" + column + " < ? OR substr(" + column + ", 20, 1) = 'Z' OR " + fracExpr + " < ?))"
		return cond, []any{next, prefix, frac}
	}
	cond := "(" + column + " >= ? AND (" + column + " >= ? OR (substr(" + column + ", 20, 1) = '.' AND " + fracExpr + " >= ?)))"
	return cond, []any{prefix, next, frac}
}
