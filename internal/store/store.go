package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// Driver identifies the active relational storage backend.
type Driver string

const (
	DriverSQLite   Driver = "sqlite"
	DriverPostgres Driver = "postgres"

	DefaultPGMaxOpenConns    = 50
	DefaultPGMaxIdleConns    = 15
	DefaultPGConnMaxLifetime = 30 * time.Minute
)

// Config holds dual-engine database connection settings.
type Config struct {
	Driver          Driver
	DSN             string
	SecretKey       string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// Store wraps a dialect-aware SQL connection pool supporting SQLite and PostgreSQL.
type Store struct {
	db              *sql.DB
	driver          Driver
	dsn             string
	secretKey       [32]byte
	hot             *hotConfig
	keyLastUsed     *keyLastUsedBuffer
	statusGen       atomic.Uint64
	maxOpenConns    int
	maxIdleConns    int
	connMaxLifetime time.Duration
}

// PoolStatsSnapshot exposes in-memory database connection pool utilization without running SQL.
type PoolStatsSnapshot struct {
	Driver             string `json:"driver"`
	OpenConnections    int    `json:"open_connections"`
	InUse              int    `json:"in_use"`
	Idle               int    `json:"idle"`
	MaxOpenConns       int    `json:"max_open_conns"`
	MaxIdleConns       int    `json:"max_idle_conns"`
	ConnMaxLifetimeSec int    `json:"conn_max_lifetime_sec"`
	WaitCount          int64  `json:"wait_count"`
	WaitDurationMs     int64  `json:"wait_duration_ms"`
	MaxIdleClosed      int64  `json:"max_idle_closed"`
	MaxIdleTimeClosed  int64  `json:"max_idle_time_closed"`
	MaxLifetimeClosed  int64  `json:"max_lifetime_closed"`
}

// ParseDriver normalizes driver names such as "sqlite", "sqlite3", "postgres", "postgresql".
func ParseDriver(raw string) (Driver, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "sqlite", "sqlite3":
		return DriverSQLite, nil
	case "postgres", "postgresql", "pgx":
		return DriverPostgres, nil
	default:
		return "", fmt.Errorf("%w: %q", domain.ErrUnsupportedDriver, raw)
	}
}

// ValidateConfig checks driver and DSN validity before opening a connection.
func ValidateConfig(cfg Config) (Driver, string, error) {
	driver, err := ParseDriver(string(cfg.Driver))
	if err != nil {
		return "", "", err
	}
	dsn := strings.TrimSpace(cfg.DSN)
	switch driver {
	case DriverSQLite:
		if dsn == "" {
			dsn = "./relaymux.db"
		}
	case DriverPostgres:
		if dsn == "" {
			return "", "", fmt.Errorf("%w: postgres DSN is required", domain.ErrInvalidConfig)
		}
		if _, err := pgx.ParseConfig(dsn); err != nil {
			return "", "", fmt.Errorf("%w: invalid postgres DSN: %v", domain.ErrInvalidConfig, err)
		}
	}
	return driver, dsn, nil
}

// Open initializes the configured SQLite or PostgreSQL store and runs embedded migrations.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	driver, dsn, err := ValidateConfig(cfg)
	if err != nil {
		return nil, err
	}

	var sqlDriver string
	switch driver {
	case DriverSQLite:
		sqlDriver = "sqlite"
		if err := ensureSQLiteDir(dsn); err != nil {
			return nil, err
		}
	case DriverPostgres:
		sqlDriver = "pgx"
	}

	db, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", driver, err)
	}

	var (
		maxOpen     int
		maxIdle     int
		maxLifetime time.Duration
	)
	switch driver {
	case DriverSQLite:
		// SQLite single-writer pool prevents SQLITE_BUSY lock thrashing and preserves :memory: DB lifetime.
		maxOpen = 1
		maxIdle = 1
		maxLifetime = 0
		db.SetMaxOpenConns(maxOpen)
		db.SetMaxIdleConns(maxIdle)
		db.SetConnMaxLifetime(maxLifetime)
		if err := configureSQLitePragmas(ctx, db, dsn); err != nil {
			_ = db.Close()
			return nil, err
		}
	case DriverPostgres:
		maxOpen = cfg.MaxOpenConns
		if maxOpen <= 0 {
			maxOpen = DefaultPGMaxOpenConns
		}
		maxIdle = cfg.MaxIdleConns
		if maxIdle <= 0 {
			maxIdle = DefaultPGMaxIdleConns
		}
		if maxIdle > maxOpen {
			maxIdle = maxOpen
		}
		maxLifetime = cfg.ConnMaxLifetime
		if maxLifetime <= 0 {
			maxLifetime = DefaultPGConnMaxLifetime
		}
		db.SetMaxOpenConns(maxOpen)
		db.SetMaxIdleConns(maxIdle)
		db.SetConnMaxLifetime(maxLifetime)
	}

	s := &Store{
		db:              db,
		driver:          driver,
		dsn:             dsn,
		secretKey:       deriveSecretKey(cfg.SecretKey),
		hot:             &hotConfig{},
		keyLastUsed:     newKeyLastUsedBuffer(),
		maxOpenConns:    maxOpen,
		maxIdleConns:    maxIdle,
		connMaxLifetime: maxLifetime,
	}

	if err := s.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping %s database: %w", driver, err)
	}
	if err := s.Migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Driver returns the active storage engine ("sqlite" or "postgres").
func (s *Store) Driver() Driver {
	return s.driver
}

// DSN returns the configured storage DSN (used by L0 ops backup/restore).
func (s *Store) DSN() string {
	return s.dsn
}

// SQLDB returns the underlying *sql.DB handle for L0 maintenance operations (backup/restore).
func (s *Store) SQLDB() *sql.DB {
	return s.db
}

// PoolStats returns an in-memory snapshot of the database connection pool and its configured limits.
func (s *Store) PoolStats() PoolStatsSnapshot {
	if s == nil || s.db == nil {
		return PoolStatsSnapshot{}
	}
	st := s.db.Stats()
	maxOpen := st.MaxOpenConnections
	if maxOpen <= 0 {
		maxOpen = s.maxOpenConns
	}
	return PoolStatsSnapshot{
		Driver:             string(s.driver),
		OpenConnections:    st.OpenConnections,
		InUse:              st.InUse,
		Idle:               st.Idle,
		MaxOpenConns:       maxOpen,
		MaxIdleConns:       s.maxIdleConns,
		ConnMaxLifetimeSec: int(s.connMaxLifetime.Seconds()),
		WaitCount:          st.WaitCount,
		WaitDurationMs:     st.WaitDuration.Milliseconds(),
		MaxIdleClosed:      st.MaxIdleClosed,
		MaxIdleTimeClosed:  st.MaxIdleTimeClosed,
		MaxLifetimeClosed:  st.MaxLifetimeClosed,
	}
}

// StatusGeneration returns a monotonic generation counter incremented whenever
// public status snapshots are mutated through this Store.
func (s *Store) StatusGeneration() uint64 {
	if s == nil {
		return 0
	}
	return s.statusGen.Load()
}

func (s *Store) bumpStatusGeneration() {
	if s == nil {
		return
	}
	s.statusGen.Add(1)
}

// PingContext checks database liveness for /health probes.
func (s *Store) PingContext(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Close releases underlying database resources.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	if s.keyLastUsed != nil {
		flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.FlushKeyLastUsed(flushCtx)
		cancel()
		s.keyLastUsed.close()
	}
	s.hot.close()
	return s.db.Close()
}

// LeaseTaskLane gives submissions and polls independent batches while using the
// same lease token as LeaseDueTasks and the existing task transition methods.
func (s *Store) LeaseTaskLane(ctx context.Context, now time.Time, leaseDuration time.Duration, limit int, queued bool) ([]domain.AsyncTask, error) {
	nowValue := s.nowParam(now)
	args := []any{s.nowParam(now.Add(leaseDuration)), nowValue, nowValue}
	due := "status = 'queued'"
	if !queued {
		due = `(
			(status = 'in_progress' AND (next_poll_at IS NULL OR next_poll_at <= ?))
			OR (status = 'submitting' AND EXISTS(SELECT 1 FROM compute_executions x WHERE x.owner_id = async_tasks.id))
			OR (status IN ('submitting', 'in_progress') AND timeout_at <= ?)
		)`
		args = append(args, nowValue, nowValue)
	}
	args = append(args, min(max(limit, 1), 100))
	lock := ""
	if s.driver == DriverPostgres {
		lock = " FOR UPDATE SKIP LOCKED"
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		UPDATE async_tasks SET lease_until = ?, updated_at = ?
		WHERE id IN (
			SELECT id FROM async_tasks WHERE (lease_until IS NULL OR lease_until <= ?) AND `+due+`
			ORDER BY created_at ASC, id ASC LIMIT ?`+lock+`
		) RETURNING id
	`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	tasks := make([]domain.AsyncTask, 0, len(ids))
	for _, id := range ids {
		task, err := s.GetAsyncTask(ctx, id, false)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func (s *Store) rebind(query string) string {
	if s.driver != DriverPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			fmt.Fprintf(&b, "$%d", idx)
			idx++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func ensureSQLiteDir(dsn string) error {
	if dsn == ":memory:" || strings.HasPrefix(dsn, "file:") {
		return nil
	}
	pathOnly := dsn
	if idx := strings.IndexByte(pathOnly, '?'); idx >= 0 {
		pathOnly = pathOnly[:idx]
	}
	dir := filepath.Dir(pathOnly)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("create sqlite directory %q: %w", dir, err)
	}
	return nil
}

func configureSQLitePragmas(ctx context.Context, db *sql.DB, dsn string) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
	}
	if dsn != ":memory:" && !strings.Contains(dsn, "mode=memory") {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL;", "PRAGMA synchronous = NORMAL;")
	}
	for _, stmt := range pragmas {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("apply sqlite pragma %q: %w", stmt, err)
		}
	}
	return nil
}
