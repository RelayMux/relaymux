package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/store"
)

const (
	minDBMaxOpenConns    = 5
	maxDBMaxOpenConns    = 500
	minDBMaxIdleConns    = 1
	minDBConnMaxLifeSec  = 60
	maxDBConnMaxLifeSec  = 86400
	defaultDBConnLifeSec = 1800
	defaultEgressPerHost = 128
	minEgressPerHost     = 16
	maxEgressPerHost     = 1024
	defaultEgressMaxIdle = 256
	minEgressMaxIdle     = 32
	maxEgressMaxIdle     = 2048
	defaultEgressProxies = 256
	minEgressProxies     = 16
	maxEgressProxies     = 2048
)

type poolConfig struct {
	DBMaxOpenConns       int
	DBMaxIdleConns       int
	DBConnMaxLifetime    time.Duration
	EgressMaxIdlePerHost int
	EgressMaxIdleConns   int
	EgressMaxPooledProxy int
}

func parsePoolConfigFromEnv() (poolConfig, error) {
	return parsePoolConfig(os.Getenv)
}

func parsePoolConfig(getenv func(string) string) (poolConfig, error) {
	dbMaxOpen, _, err := parseBoundedIntEnv(getenv, "RELAYMUX_DB_MAX_OPEN_CONNS", store.DefaultPGMaxOpenConns, minDBMaxOpenConns, maxDBMaxOpenConns)
	if err != nil {
		return poolConfig{}, err
	}
	defaultIdle := min(store.DefaultPGMaxIdleConns, dbMaxOpen)
	dbMaxIdle, _, err := parseBoundedIntEnv(getenv, "RELAYMUX_DB_MAX_IDLE_CONNS", defaultIdle, minDBMaxIdleConns, dbMaxOpen)
	if err != nil {
		return poolConfig{}, err
	}
	dbLifeSec, _, err := parseBoundedIntEnv(getenv, "RELAYMUX_DB_CONN_MAX_LIFETIME_SEC", defaultDBConnLifeSec, minDBConnMaxLifeSec, maxDBConnMaxLifeSec)
	if err != nil {
		return poolConfig{}, err
	}

	egressPerHost, _, err := parseBoundedIntEnv(getenv, "RELAYMUX_EGRESS_MAX_IDLE_PER_HOST", defaultEgressPerHost, minEgressPerHost, maxEgressPerHost)
	if err != nil {
		return poolConfig{}, err
	}
	defaultMaxIdle := max(defaultEgressMaxIdle, egressPerHost)
	egressMaxIdle, idleExplicit, err := parseBoundedIntEnv(getenv, "RELAYMUX_EGRESS_MAX_IDLE_CONNS", defaultMaxIdle, minEgressMaxIdle, maxEgressMaxIdle)
	if err != nil {
		return poolConfig{}, err
	}
	if idleExplicit && egressMaxIdle < egressPerHost {
		return poolConfig{}, fmt.Errorf("invalid RELAYMUX_EGRESS_MAX_IDLE_CONNS %d: must be >= RELAYMUX_EGRESS_MAX_IDLE_PER_HOST (%d)", egressMaxIdle, egressPerHost)
	}
	egressProxies, _, err := parseBoundedIntEnv(getenv, "RELAYMUX_EGRESS_MAX_POOLED_PROXIES", defaultEgressProxies, minEgressProxies, maxEgressProxies)
	if err != nil {
		return poolConfig{}, err
	}

	return poolConfig{
		DBMaxOpenConns:       dbMaxOpen,
		DBMaxIdleConns:       dbMaxIdle,
		DBConnMaxLifetime:    time.Duration(dbLifeSec) * time.Second,
		EgressMaxIdlePerHost: egressPerHost,
		EgressMaxIdleConns:   egressMaxIdle,
		EgressMaxPooledProxy: egressProxies,
	}, nil
}

func parseBoundedIntEnv(getenv func(string) string, name string, fallback, minVal, maxVal int) (int, bool, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, false, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, true, fmt.Errorf("invalid %s %q: %w", name, raw, err)
	}
	if v < minVal || v > maxVal {
		return 0, true, fmt.Errorf("invalid %s %d: must be between %d and %d", name, v, minVal, maxVal)
	}
	return v, true, nil
}
