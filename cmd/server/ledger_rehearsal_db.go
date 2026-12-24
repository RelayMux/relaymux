package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/store"
)

type rehearsalDB struct {
	st             *store.Store
	driver         store.Driver
	dir, container string
	restored       string
}

func (db *rehearsalDB) docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (db *rehearsalDB) open(ctx context.Context) error {
	var err error
	db.dir, err = os.MkdirTemp("", "relaymux-ledger-fixture-")
	if err != nil {
		return err
	}
	dsn := filepath.Join(db.dir, "source.sqlite")
	db.restored = filepath.Join(db.dir, "restored.sqlite")
	if db.driver == store.DriverPostgres {
		// A dedicated, short-lived loopback container prevents any use of a
		// configured application DSN. No existing database is an input.
		name := "relaymux-rehearsal-" + strings.ToLower(rand.Text())
		secret := rand.Text()
		cmd := exec.CommandContext(ctx, "docker", "run", "-d", "--rm", "--pull=never", "--name", name, "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_USER=fixture", "-e", "POSTGRES_DB=fixture", "-p", "127.0.0.1::5432", "postgres:16-alpine")
		cmd.Env = append(os.Environ(), "POSTGRES_PASSWORD="+secret)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("start disposable postgres: %w", err)
		}
		db.container = name
		address, err := db.docker(ctx, "port", name, "5432/tcp")
		if err != nil {
			return err
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil || host != "127.0.0.1" {
			return fmt.Errorf("invalid local fixture port")
		}
		u := url.URL{Scheme: "postgres", User: url.UserPassword("fixture", secret), Host: address, Path: "fixture", RawQuery: "sslmode=disable"}
		dsn = u.String()
		u.Path = "restored"
		db.restored = u.String()
		deadline := time.Now().Add(30 * time.Second)
		for {
			connection, err := sql.Open("pgx", dsn)
			if err != nil {
				return err
			}
			err = connection.PingContext(ctx)
			connection.Close()
			if err == nil {
				break
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				return fmt.Errorf("disposable database did not become ready")
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	db.st, err = store.Open(ctx, store.Config{Driver: db.driver, DSN: dsn, SecretKey: rand.Text()})
	if err == nil && db.driver == store.DriverSQLite {
		_, err = db.st.SQLDB().ExecContext(ctx, "PRAGMA wal_autocheckpoint=0")
	}
	return err
}

func (db *rehearsalDB) close() error {
	if db.st != nil {
		if err := db.st.Close(); err != nil {
			return err
		}
	}
	if db.container != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := db.docker(ctx, "stop", db.container); err != nil {
			return err
		}
	}
	if db.dir != "" {
		return os.RemoveAll(db.dir)
	}
	return nil
}

func (db *rehearsalDB) backup(ctx context.Context) (int64, string, error) {
	if db.driver == store.DriverSQLite {
		return ops.NewBackupService(db.st, nil, nil).BackupSQLiteLocal(ctx, db.restored)
	}
	if _, err := db.docker(ctx, "exec", db.container, "pg_dump", "-U", "fixture", "-d", "fixture", "-Fc", "-f", "/tmp/fixture.dump"); err != nil {
		return 0, "", err
	}
	if _, err := db.docker(ctx, "cp", db.container+":/tmp/fixture.dump", filepath.Join(db.dir, "fixture.dump")); err != nil {
		return 0, "", err
	}
	data, err := os.ReadFile(filepath.Join(db.dir, "fixture.dump"))
	if err != nil {
		return 0, "", err
	}
	return int64(len(data)), fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (db *rehearsalDB) restore(ctx context.Context) (*store.Store, error) {
	if db.driver == store.DriverPostgres {
		if _, err := db.docker(ctx, "exec", db.container, "createdb", "-U", "fixture", "restored"); err != nil {
			return nil, err
		}
		if _, err := db.docker(ctx, "exec", db.container, "pg_restore", "-U", "fixture", "-d", "restored", "--no-owner", "--single-transaction", "--exit-on-error", "/tmp/fixture.dump"); err != nil {
			return nil, err
		}
	}
	return store.Open(ctx, store.Config{Driver: db.driver, DSN: db.restored})
}

func (db *rehearsalDB) journalSize(ctx context.Context) (int64, error) {
	if db.driver == store.DriverPostgres {
		var n int64
		err := db.st.SQLDB().QueryRowContext(ctx, "SELECT pg_wal_lsn_diff(pg_current_wal_insert_lsn(),'0/0')::bigint").Scan(&n)
		return n, err
	}
	file, err := os.Stat(db.st.DSN() + "-wal")
	if err != nil {
		return 0, err
	}
	return file.Size(), nil
}
