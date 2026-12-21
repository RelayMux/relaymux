package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func resolveSecretKey(ctx context.Context, cfg serverConfig, driver store.Driver, logger *slog.Logger) (string, bool, error) {
	if cfg.Env != "production" || cfg.SecretKey != "" {
		return cfg.SecretKey, false, validateEnvConfig(cfg, logger)
	}
	key, err := loadOrCreateSecretKey(ctx, cfg, driver, logger)
	if err != nil {
		return "", false, fmt.Errorf("RELAYMUX_SECRET_KEY is unset: %w", err)
	}
	cfg.SecretKey = key
	if err := validateEnvConfig(cfg, logger); err != nil {
		return "", false, err
	}
	return key, true, nil
}

func loadOrCreateSecretKey(ctx context.Context, cfg serverConfig, driver store.Driver, logger *slog.Logger) (string, error) {
	path, err := secretKeyPath(cfg, driver)
	if err != nil {
		return "", err
	}
	if key, err := readSecretKeyFile(path); !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	if driver == store.DriverSQLite && cfg.SecretKeyFile == "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return "", err
		}
	}

	// Serialize probing and publishing so concurrent launches cannot replace the key.
	lock := path + ".lock"
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := os.Mkdir(lock, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if key, err := readSecretKeyFile(path); !errors.Is(err, os.ErrNotExist) {
			return key, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline.C:
			return "", fmt.Errorf("timed out waiting for key creation lock %q", lock)
		case <-ticker.C:
		}
	}
	defer func() {
		if err := os.Remove(lock); err != nil {
			logger.Warn("Could not remove secret key creation lock", "path", lock, "error", err)
		}
	}()
	if key, err := readSecretKeyFile(path); !errors.Is(err, os.ErrNotExist) {
		return key, err
	}

	probe, err := store.Open(ctx, store.Config{Driver: driver, DSN: cfg.DBDSN})
	if err != nil {
		if driver == store.DriverPostgres {
			return "", errors.New("cannot open PostgreSQL for the initial data check; verify the database configuration and connectivity")
		}
		return "", fmt.Errorf("open database for initial data check: %w", err)
	}
	hasData, probeErr := probe.HasStoredDataForSecretKey(ctx)
	closeErr := probe.Close()
	if err := errors.Join(probeErr, closeErr); err != nil {
		return "", fmt.Errorf("check for existing database data: %w", err)
	}
	if hasData {
		return "", errors.New("database already contains data; restore its original key file or set the original key")
	}

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	key := hex.EncodeToString(raw[:])
	if err := persistSecretKey(path, key); err != nil {
		return "", err
	}
	logger.Warn("Back up the generated RelayMux secret key with the database", "path", path)
	return key, nil
}

func secretKeyPath(cfg serverConfig, driver store.Driver) (string, error) {
	if cfg.SecretKeyFile != "" {
		return filepath.Abs(cfg.SecretKeyFile)
	}
	if driver == store.DriverPostgres {
		return "/data/.relaymux.key", nil
	}

	dsn, _, _ := strings.Cut(cfg.DBDSN, "?")
	filePath := dsn
	if strings.HasPrefix(dsn, "file:") {
		uri, err := url.Parse(cfg.DBDSN)
		if err != nil {
			return "", errors.New("invalid SQLite file URI")
		}
		if uri.Query().Get("mode") == "memory" {
			return "", errors.New("in-memory SQLite needs an explicit key or key file")
		}
		filePath = uri.Path
		if uri.Opaque != "" {
			filePath, err = url.PathUnescape(uri.Opaque)
			if err != nil {
				return "", errors.New("invalid SQLite file URI")
			}
		}
	}
	if filePath == "" || filePath == ":memory:" {
		return "", errors.New("in-memory SQLite needs an explicit key or key file")
	}
	if len(filePath) >= 3 && filePath[0] == '/' && filepath.VolumeName(filePath[1:]) != "" {
		filePath = filePath[1:]
	}
	return filepath.Abs(filepath.Join(filepath.Dir(filepath.FromSlash(filePath)), ".relaymux.key"))
}

func readSecretKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		// Preserve dangling links so an operator-mounted key file can be repaired.
		if errors.Is(err, os.ErrNotExist) {
			if _, linkErr := os.Lstat(path); linkErr == nil {
				return "", fmt.Errorf("key file %q points to a missing file", path)
			}
		}
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("key file %q must be a regular file", path)
	}
	raw, err := os.ReadFile(path)
	return strings.TrimSpace(string(raw)), err
}

func persistSecretKey(path, key string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".relaymux-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.WriteString(key); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("key file %q already exists", path)
	}
	return os.Rename(f.Name(), path)
}

func bootstrapConfiguredAdmin(ctx context.Context, st *store.Store, cfg serverConfig) error {
	if strings.TrimSpace(cfg.AdminEmail) == "" || cfg.AdminPassword == "" {
		return nil
	}
	count, err := st.CountUsers(ctx)
	if err != nil || count != 0 {
		return err
	}
	// Preserve the existing environment bootstrap's password policy.
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return err
	}
	_, err = st.InitializeFirstAdmin(ctx, store.FirstAdminParams{Email: cfg.AdminEmail, PasswordHash: hash})
	if errors.Is(err, domain.ErrConflict) {
		return nil
	}
	return err
}
