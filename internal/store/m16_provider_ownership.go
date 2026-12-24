package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// providerGateSQL selects a provider's owning connection and that connection's live egress policy.
func providerGateSQL(alias string) string {
	sub := func(col string) string {
		return fmt.Sprintf("(SELECT cc.%s FROM compute_connections cc WHERE cc.id = %s.compute_connection_id)", col, alias)
	}
	return fmt.Sprintf("%s.compute_connection_id, %s, %s, %s", alias, sub("enabled"), sub("egress_mode"), sub("proxy_id"))
}

type providerGateScan struct {
	connID  sql.NullString
	enabled sql.NullBool
	mode    sql.NullString
	proxyID sql.NullString
}

func (g *providerGateScan) targets() []any {
	return []any{&g.connID, &g.enabled, &g.mode, &g.proxyID}
}

func (g *providerGateScan) apply(p *domain.Provider) {
	if !g.connID.Valid || g.connID.String == "" {
		return
	}
	id := g.connID.String
	p.ComputeConnectionID = &id
	gate := &domain.ProviderConnectionGate{Missing: !g.enabled.Valid, Enabled: g.enabled.Bool, EgressMode: domain.EgressMode(g.mode.String)}
	if g.proxyID.Valid && g.proxyID.String != "" {
		v := g.proxyID.String
		gate.ProxyID = &v
	}
	p.ConnectionGate = gate
}

// bindProviderOwnership makes the owning connection the single source of truth for a provider's egress,
// and refuses managed-platform endpoints that would otherwise egress without account isolation.
func (s *Store) bindProviderOwnership(ctx context.Context, q sqlQuerier, p *domain.Provider) error {
	if id := deref(p.ComputeConnectionID); id != "" {
		var (
			mode    string
			proxyID sql.NullString
		)
		err := q.QueryRowContext(ctx, s.rebind(`SELECT egress_mode, proxy_id FROM compute_connections WHERE id=?`), id).Scan(&mode, &proxyID)
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: compute connection not found", domain.ErrInvalidConfig)
		}
		if err != nil {
			return err
		}
		p.ComputeConnectionID = &id
		p.EgressMode = domain.EgressMode(mode)
		p.ProxyID = nil
		if proxyID.Valid && proxyID.String != "" {
			v := proxyID.String
			p.ProxyID = &v
		}
		return nil
	}
	p.ComputeConnectionID = nil
	if !domain.IsManagedComputeHost(p.BaseURL) {
		return nil
	}
	if p.EgressMode == domain.EgressProxyRequired && deref(p.ProxyID) != "" {
		var enabled bool
		err := q.QueryRowContext(ctx, s.rebind(`SELECT enabled FROM egress_proxies WHERE id=?`), deref(p.ProxyID)).Scan(&enabled)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if enabled {
			return nil
		}
	}
	return fmt.Errorf("%w: managed GPU platform endpoints must be bound to their compute connection or use an enabled required proxy", domain.ErrInvalidConfig)
}

// ProviderOwnership is the Admin-only ownership summary of a provider; it never carries credentials.
type ProviderOwnership struct {
	ComputeConnectionName      string `json:"compute_connection_name"`
	ComputeConnectionNamespace string `json:"compute_connection_namespace"`
	ProxyName                  string `json:"proxy_name"`
	IsOrphanModal              bool   `json:"is_orphan_modal"`
	ProviderHost               string `json:"provider_host"`
}

type ownershipIndex struct {
	conns   map[string]domain.ComputeConnection
	proxies map[string]domain.EgressProxy
}

func (s *Store) loadOwnershipIndex(ctx context.Context) (ownershipIndex, error) {
	idx := ownershipIndex{conns: map[string]domain.ComputeConnection{}, proxies: map[string]domain.EgressProxy{}}
	conns, err := s.ListComputeConnections(ctx)
	if err != nil {
		return idx, err
	}
	for _, c := range conns {
		idx.conns[c.ID] = c
	}
	proxies, err := s.ListProxies(ctx)
	if err != nil {
		return idx, err
	}
	for _, p := range proxies {
		idx.proxies[p.ID] = p
	}
	return idx, nil
}

func (idx ownershipIndex) of(p domain.Provider) ProviderOwnership {
	o := ProviderOwnership{ProviderHost: domain.ProviderHost(p.BaseURL)}
	if c, ok := idx.conns[deref(p.ComputeConnectionID)]; ok {
		o.ComputeConnectionName, o.ComputeConnectionNamespace = c.Name, c.NamespacePrefix
	}
	px, hasProxy := idx.proxies[deref(p.ProxyID)]
	if hasProxy {
		o.ProxyName = px.Name
	}
	isolated := p.EgressMode == domain.EgressProxyRequired && hasProxy && px.Enabled
	o.IsOrphanModal = domain.IsManagedComputeHost(p.BaseURL) && o.ComputeConnectionName == "" && !isolated
	return o
}

// ProviderOwnerships returns the ownership summary for each provider keyed by provider ID.
func (s *Store) ProviderOwnerships(ctx context.Context, providers []domain.Provider) (map[string]ProviderOwnership, error) {
	idx, err := s.loadOwnershipIndex(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ProviderOwnership, len(providers))
	for _, p := range providers {
		out[p.ID] = idx.of(p)
	}
	return out, nil
}

// ConnectionUsage summarizes bound objects and egress risks of one compute connection for Admin views.
type ConnectionUsage struct {
	ProxyName           string            `json:"proxy_name"`
	ProxyProtocol       string            `json:"proxy_protocol"`
	DeploymentCount     int               `json:"deployment_count"`
	ProviderCount       int               `json:"provider_count"`
	IPCollisionAccounts []domain.OwnerRef `json:"ip_collision_accounts"`
	ProxyConflictWith   []domain.OwnerRef `json:"proxy_conflict_with"`
}

func (s *Store) countBy(ctx context.Context, query string) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var (
			id sql.NullString
			n  int
		)
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id.String] = n
	}
	return out, rows.Err()
}

// ConnectionUsages returns usage and collision summaries for every compute connection keyed by ID.
func (s *Store) ConnectionUsages(ctx context.Context, conns []domain.ComputeConnection) (map[string]ConnectionUsage, error) {
	idx, err := s.loadOwnershipIndex(ctx)
	if err != nil {
		return nil, err
	}
	deps, err := s.countBy(ctx, `SELECT connection_id, COUNT(*) FROM compute_deployments WHERE lifecycle_state <> 'stopped' GROUP BY connection_id`)
	if err != nil {
		return nil, err
	}
	provs, err := s.countBy(ctx, `SELECT compute_connection_id, COUNT(*) FROM providers WHERE compute_connection_id IS NOT NULL GROUP BY compute_connection_id`)
	if err != nil {
		return nil, err
	}
	out := make(map[string]ConnectionUsage, len(conns))
	for _, c := range conns {
		u := ConnectionUsage{DeploymentCount: deps[c.ID], ProviderCount: provs[c.ID], IPCollisionAccounts: []domain.OwnerRef{}, ProxyConflictWith: []domain.OwnerRef{}}
		if px, ok := idx.proxies[deref(c.ProxyID)]; ok {
			u.ProxyName, u.ProxyProtocol = px.Name, px.Protocol
		}
		for _, o := range conns {
			if o.ID == c.ID || o.Driver != c.Driver {
				continue
			}
			ref := domain.OwnerRef{ID: o.ID, Name: o.Name}
			if o.Enabled && c.LastEgressIP != "" && strings.EqualFold(o.LastEgressIP, c.LastEgressIP) {
				u.IPCollisionAccounts = append(u.IPCollisionAccounts, ref)
			}
			if c.Driver == domain.ComputeDriverModal && deref(c.ProxyID) != "" && deref(o.ProxyID) == deref(c.ProxyID) {
				u.ProxyConflictWith = append(u.ProxyConflictWith, ref)
			}
		}
		out[c.ID] = u
	}
	return out, nil
}

// ProxyOwners maps each proxy ID to the first Modal connection bound to it.
func (s *Store) ProxyOwners(ctx context.Context) (map[string]domain.OwnerRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT proxy_id, id, name FROM compute_connections WHERE driver='modal' AND proxy_id IS NOT NULL ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]domain.OwnerRef{}
	for rows.Next() {
		var proxyID string
		var ref domain.OwnerRef
		if err := rows.Scan(&proxyID, &ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		if _, seen := out[proxyID]; !seen {
			out[proxyID] = ref
		}
	}
	return out, rows.Err()
}
