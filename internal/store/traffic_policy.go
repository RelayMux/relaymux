package store

import (
	"context"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

type tierTrafficCeilingSnapshot struct {
	defaultCeiling domain.TierTrafficCeiling
	byTier         map[string]domain.TierTrafficCeiling
}

// TierTrafficCeiling returns the cached per-tier maximum model concurrency and RPM across all
// enabled models, allowing the data plane to enforce a stable non-poisoning user total cap in O(1).
func (s *Store) TierTrafficCeiling(ctx context.Context, tierSlug string) (domain.TierTrafficCeiling, error) {
	snap, err := readHotConfig(ctx, s.hot, hotTierTrafficCeilings, hotKey{}, nil, func() (tierTrafficCeilingSnapshot, error) {
		return s.loadTierTrafficCeilings(ctx)
	})
	if err != nil {
		return domain.TierTrafficCeiling{}, err
	}
	slug := strings.ToLower(strings.TrimSpace(tierSlug))
	if slug != "" {
		if c, ok := snap.byTier[slug]; ok {
			return c, nil
		}
	}
	return snap.defaultCeiling, nil
}

func (s *Store) loadTierTrafficCeilings(ctx context.Context) (tierTrafficCeilingSnapshot, error) {
	q := `SELECT traffic_policy_json FROM models WHERE enabled = 1`
	if s.driver == DriverPostgres {
		q = `SELECT traffic_policy_json FROM models WHERE enabled = TRUE`
	}
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return tierTrafficCeilingSnapshot{}, err
	}
	defer func() { _ = rows.Close() }()

	var policies []domain.ModelTrafficPolicy
	tierSlugs := make(map[string]struct{})
	var def domain.TierTrafficCeiling

	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return tierTrafficCeilingSnapshot{}, err
		}
		p := domain.ParseModelTrafficPolicyLenient(raw)
		if p.IsEmpty() {
			continue
		}
		policies = append(policies, p)
		if p.UserMaxConcurrency > def.MaxConcurrency {
			def.MaxConcurrency = p.UserMaxConcurrency
		}
		if p.UserRPMLimit > def.RPMLimit {
			def.RPMLimit = p.UserRPMLimit
		}
		for slug := range p.TierOverrides {
			tierSlugs[slug] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return tierTrafficCeilingSnapshot{}, err
	}

	byTier := make(map[string]domain.TierTrafficCeiling, len(tierSlugs))
	for slug := range tierSlugs {
		var c domain.TierTrafficCeiling
		for _, p := range policies {
			res := p.ResolveForTier(slug)
			if res.UserMaxConcurrency > c.MaxConcurrency {
				c.MaxConcurrency = res.UserMaxConcurrency
			}
			if res.UserRPMLimit > c.RPMLimit {
				c.RPMLimit = res.UserRPMLimit
			}
		}
		byTier[slug] = c
	}
	return tierTrafficCeilingSnapshot{defaultCeiling: def, byTier: byTier}, nil
}
