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
	hotProvidersAll
	hotProxy
	hotCommerce
	hotFX
	hotGuardrails
	hotRules
	hotBrand
	hotLedgerCurrency
	hotRefPlan
	hotProcurementRefs
	hotAccessTier
	hotUserTierOverride
	hotComputeRouteSet
	hotAuthKey
	hotAuthUser
	hotTierTrafficCeilings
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
		if kind == hotProvider {
			allPart := &s.hot.partitions[hotProvidersAll]
			allPart.generation++
			allPart.entries = nil
		}
	}
}

// invalidateProviderHealth evicts only the affected provider and the route entries
// referencing it while bumping generations so concurrent reads cannot repopulate stale rows.
func (s *Store) invalidateProviderHealth(providerID string) {
	if s.hot == nil {
		return
	}
	s.hot.mu.Lock()
	defer s.hot.mu.Unlock()

	pPart := &s.hot.partitions[hotProvider]
	pPart.generation++
	if pPart.entries != nil {
		delete(pPart.entries, hotKey{id: providerID, option: false})
		delete(pPart.entries, hotKey{id: providerID, option: true})
	}
	allPart := &s.hot.partitions[hotProvidersAll]
	allPart.generation++
	allPart.entries = nil

	rPart := &s.hot.partitions[hotRoutes]
	rPart.generation++
	for k, entry := range rPart.entries {
		routes, ok := entry.value.([]domain.RouteWithProvider)
		if !ok {
			delete(rPart.entries, k)
			continue
		}
		for _, rp := range routes {
			if rp.Provider.ID == providerID {
				delete(rPart.entries, k)
				break
			}
		}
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

func cloneHotProviders(providers []domain.Provider) []domain.Provider {
	cloned := slices.Clone(providers)
	for i := range cloned {
		cloned[i] = cloneHotProvider(cloned[i])
	}
	return cloned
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

type cachedRefPlan struct {
	found bool
	plan  ReferencePricePlan
}

func cloneHotRefPlan(v cachedRefPlan) cachedRefPlan {
	if v.found {
		v.plan.Content = slices.Clone(v.plan.Content)
	}
	return v
}

func cloneHotAccessTier(t domain.AccessTier) domain.AccessTier {
	t.AllowedModels = slices.Clone(t.AllowedModels)
	return t
}

type cachedUserTierOverride struct {
	found bool
	ov    domain.UserTierOverride
}

func cloneHotUserTierOverride(v cachedUserTierOverride) cachedUserTierOverride {
	if v.found {
		v.ov.RPMLimitOverride = cloneHotPtr(v.ov.RPMLimitOverride)
		v.ov.MaxConcurrencyOverride = cloneHotPtr(v.ov.MaxConcurrencyOverride)
		v.ov.MaxAsyncTasksOverride = cloneHotPtr(v.ov.MaxAsyncTasksOverride)
	}
	return v
}

func cloneHotAPIKey(k domain.APIKey) domain.APIKey {
	k.AllowedModels = slices.Clone(k.AllowedModels)
	k.AllowedIPs = slices.Clone(k.AllowedIPs)
	k.RPMLimit = cloneHotPtr(k.RPMLimit)
	k.MaxConcurrency = cloneHotPtr(k.MaxConcurrency)
	k.BudgetMicro = cloneHotPtr(k.BudgetMicro)
	k.ExpiresAt = cloneHotPtr(k.ExpiresAt)
	k.LastUsedAt = cloneHotPtr(k.LastUsedAt)
	return k
}
