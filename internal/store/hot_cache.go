package store

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	hotConfigTTL = 5 * time.Second
	hotKindLimit = 512
)

type hotKind int

const (
	hotModel hotKind = iota
	hotRoutes
	hotProvider
	hotProxy
	hotCommerce
	hotFX
	hotGuardrails
	hotRules
	hotKindCount
)

type hotConfig struct {
	mu         sync.RWMutex
	partitions [hotKindCount]hotPartition
	closed     bool
}

type hotPartition struct {
	generation uint64
	entries    map[hotKey]hotEntry
}

type hotKey struct {
	id     string
	option bool
}

type hotEntry struct {
	value   any
	expires time.Time
}

func readHotConfig[T any](ctx context.Context, cache *hotConfig, kind hotKind, key hotKey, clone func(T) T, load func() (T, error)) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	if cache == nil {
		return load()
	}
	cache.mu.RLock()
	part := &cache.partitions[kind]
	entry, ok := part.entries[key]
	generation := part.generation
	cache.mu.RUnlock()
	if ok && time.Now().Before(entry.expires) {
		value := entry.value.(T)
		if clone != nil {
			value = clone(value)
		}
		return value, nil
	}
	value, err := load()
	if err != nil {
		return value, err
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	// A read started before a write must never reinsert its obsolete snapshot.
	if cache.closed || part.generation != generation {
		return value, nil
	}
	if part.entries == nil || len(part.entries) >= hotKindLimit {
		part.entries = make(map[hotKey]hotEntry)
	}
	cached := value
	if clone != nil {
		cached = clone(value)
	}
	part.entries[key] = hotEntry{value: cached, expires: time.Now().Add(hotConfigTTL)}
	return value, nil
}

func (s *Store) invalidateHot(kinds ...hotKind) {
	if s.hot == nil {
		return
	}
	s.hot.mu.Lock()
	defer s.hot.mu.Unlock()
	for _, kind := range kinds {
		part := &s.hot.partitions[kind]
		part.generation++
		part.entries = nil
	}
}

func (c *hotConfig) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	clear(c.partitions[:])
}

func cloneHotPtr[T any](value *T) *T {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneHotProvider(p domain.Provider) domain.Provider {
	p.ExtraHeaders = maps.Clone(p.ExtraHeaders)
	p.ProxyID = cloneHotPtr(p.ProxyID)
	p.CircuitOpenUntil = cloneHotPtr(p.CircuitOpenUntil)
	p.ComputeConnectionID = cloneHotPtr(p.ComputeConnectionID)
	if p.ConnectionGate != nil {
		gate := *p.ConnectionGate
		gate.ProxyID = cloneHotPtr(gate.ProxyID)
		p.ConnectionGate = &gate
	}
	profile := &p.OutboundProfile
	profile.OperationPaths = maps.Clone(profile.OperationPaths)
	profile.Azure = cloneHotPtr(profile.Azure)
	profile.AWS = cloneHotPtr(profile.AWS)
	profile.Vertex = cloneHotPtr(profile.Vertex)
	return p
}

func cloneHotRoutes(routes []domain.RouteWithProvider) []domain.RouteWithProvider {
	cloned := slices.Clone(routes)
	for i := range cloned {
		cloned[i].Provider = cloneHotProvider(cloned[i].Provider)
	}
	return cloned
}

func cloneHotGuardrails(cfg domain.GuardrailsSettings) domain.GuardrailsSettings {
	cfg.RuleCategories = slices.Clone(cfg.RuleCategories)
	cfg.ExternalEndpoints = slices.Clone(cfg.ExternalEndpoints)
	cfg.ExemptModels = slices.Clone(cfg.ExemptModels)
	cfg.ExemptTiers = slices.Clone(cfg.ExemptTiers)
	return cfg
}
