package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const isolationAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

var hostnameStems = []string{"dev", "ws", "node", "host", "box", "lab", "work", "srv"}

func randomToken(n int) string {
	var b strings.Builder
	for range n {
		i, err := rand.Int(rand.Reader, big.NewInt(int64(len(isolationAlphabet))))
		if err != nil {
			panic(err)
		}
		b.WriteByte(isolationAlphabet[i.Int64()])
	}
	return b.String()
}

func uniqueIsolationName(used map[string]bool, gen func() string) string {
	for {
		if v := gen(); !used[v] && !realHostTokens()[v] {
			used[v] = true
			return v
		}
	}
}

func newNamespacePrefix(used map[string]bool) string {
	return uniqueIsolationName(used, func() string { return "m" + randomToken(6) })
}

func newSyntheticHostname(used map[string]bool) string {
	return uniqueIsolationName(used, func() string {
		i, _ := rand.Int(rand.Reader, big.NewInt(int64(len(hostnameStems))))
		return hostnameStems[i.Int64()] + "-" + randomToken(6)
	})
}

// realHostTokens returns the full and short names of this machine; a synthetic name must never equal them.
func realHostTokens() map[string]bool {
	out := map[string]bool{}
	if h, err := os.Hostname(); err == nil {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			out[h] = true
			out[strings.SplitN(h, ".", 2)[0]] = true
		}
	}
	return out
}

func (s *Store) modalIsolationUsed(ctx context.Context, q sqlQuerier, excludeID string) (hosts, namespaces map[string]bool, err error) {
	rows, err := q.QueryContext(ctx, s.rebind(`SELECT synthetic_hostname, namespace_prefix FROM compute_connections WHERE driver='modal' AND id<>?`), excludeID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	hosts, namespaces = map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var h, ns string
		if err := rows.Scan(&h, &ns); err != nil {
			return nil, nil, err
		}
		if h != "" {
			hosts[h] = true
		}
		if ns != "" {
			namespaces[ns] = true
		}
	}
	return hosts, namespaces, rows.Err()
}

// prepareModalConnection enforces the M16 account isolation invariants inside the caller's transaction:
// one proxy per Modal account, no https proxy for the Modal control plane, and unique neutral identities.
func (s *Store) prepareModalConnection(ctx context.Context, tx *sql.Tx, c *domain.ComputeConnection) error {
	if c.Driver != domain.ComputeDriverModal {
		c.SyntheticHostname, c.NamespacePrefix = "", ""
		return nil
	}
	if c.ProxyID != nil && strings.TrimSpace(*c.ProxyID) != "" {
		var proto string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT protocol FROM egress_proxies WHERE id=?`), *c.ProxyID).Scan(&proto)
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: egress proxy not found", domain.ErrInvalidConfig)
		}
		if err != nil {
			return err
		}
		if proto == "https" {
			return fmt.Errorf("%w: Modal control plane supports only http or socks5h proxies", domain.ErrInvalidConfig)
		}
		var otherName string
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT name FROM compute_connections WHERE driver='modal' AND proxy_id=? AND id<>? ORDER BY name LIMIT 1`), *c.ProxyID, c.ID).Scan(&otherName)
		if err == nil {
			return fmt.Errorf("%w: proxy is already bound to Modal connection %q", domain.ErrConflict, otherName)
		}
		if err != sql.ErrNoRows {
			return err
		}
	}
	hosts, namespaces, err := s.modalIsolationUsed(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	c.SyntheticHostname = strings.ToLower(strings.TrimSpace(c.SyntheticHostname))
	c.NamespacePrefix = strings.ToLower(strings.TrimSpace(c.NamespacePrefix))
	if c.SyntheticHostname == "" {
		c.SyntheticHostname = newSyntheticHostname(hosts)
	} else if !domain.IsolationNameRE.MatchString(c.SyntheticHostname) || realHostTokens()[c.SyntheticHostname] {
		return fmt.Errorf("%w: synthetic_hostname must match %s and differ from the real host name", domain.ErrInvalidConfig, domain.IsolationNameRE)
	} else if hosts[c.SyntheticHostname] {
		return fmt.Errorf("%w: synthetic_hostname is used by another Modal connection", domain.ErrConflict)
	}
	if c.NamespacePrefix == "" {
		c.NamespacePrefix = newNamespacePrefix(namespaces)
	} else if !domain.IsolationNameRE.MatchString(c.NamespacePrefix) || len(c.NamespacePrefix) > 20 {
		return fmt.Errorf("%w: namespace_prefix must match %s and be at most 20 characters", domain.ErrInvalidConfig, domain.IsolationNameRE)
	} else if namespaces[c.NamespacePrefix] {
		return fmt.Errorf("%w: namespace_prefix is used by another Modal connection", domain.ErrConflict)
	}
	return nil
}

// cascadeConnectionEgress keeps every provider owned by the connection on the connection's egress policy.
func (s *Store) cascadeConnectionEgress(ctx context.Context, tx *sql.Tx, c domain.ComputeConnection) error {
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE providers SET egress_mode=?, proxy_id=?, updated_at=? WHERE compute_connection_id=?`),
		string(c.EgressMode), nullableString(c.ProxyID), s.nowParam(time.Now().UTC()), c.ID)
	return err
}

// ensureModalIsolationDefaults backfills identities for Modal connections created before M16.
func (s *Store) ensureModalIsolationDefaults(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, synthetic_hostname, namespace_prefix FROM compute_connections WHERE driver='modal' ORDER BY created_at, id`)
	if err != nil {
		return err
	}
	type row struct{ id, host, ns string }
	var all []row
	hosts, namespaces := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.host, &r.ns); err != nil {
			_ = rows.Close()
			return err
		}
		hosts[r.host], namespaces[r.ns] = r.host != "", r.ns != ""
		all = append(all, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		if r.host != "" && r.ns != "" {
			continue
		}
		if r.host == "" {
			r.host = newSyntheticHostname(hosts)
		}
		if r.ns == "" {
			r.ns = newNamespacePrefix(namespaces)
		}
		if _, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_connections SET synthetic_hostname=?, namespace_prefix=? WHERE id=?`), r.host, r.ns, r.id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ownerRefs(ctx context.Context, q sqlQuerier, query string, args ...any) ([]domain.OwnerRef, error) {
	rows, err := q.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.OwnerRef{}
	for rows.Next() {
		var r domain.OwnerRef
		if err := rows.Scan(&r.ID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// proxyInUse returns a conflict naming every compute connection and provider that relies on the proxy.
func (s *Store) proxyInUse(ctx context.Context, q sqlQuerier, proxyID string, requiredOnly bool) error {
	conns, err := s.ownerRefs(ctx, q, `SELECT id, name FROM compute_connections WHERE proxy_id=? ORDER BY name`, proxyID)
	if err != nil {
		return err
	}
	provQ := `SELECT id, name FROM providers WHERE proxy_id=? ORDER BY name`
	if requiredOnly {
		provQ = `SELECT id, name FROM providers WHERE proxy_id=? AND egress_mode='proxy_required' ORDER BY name`
	}
	provs, err := s.ownerRefs(ctx, q, provQ, proxyID)
	if err != nil {
		return err
	}
	if len(conns)+len(provs) == 0 {
		return nil
	}
	var parts []string
	for _, c := range conns {
		parts = append(parts, fmt.Sprintf("compute connection %q", c.Name))
	}
	for _, p := range provs {
		parts = append(parts, fmt.Sprintf("provider %q", p.Name))
	}
	return fmt.Errorf("%w: proxy is in use by %s", domain.ErrConflict, strings.Join(parts, ", "))
}

// RecordComputeConnectionEgressIP stores the measured egress IP and returns other enabled same-driver accounts sharing it.
func (s *Store) RecordComputeConnectionEgressIP(ctx context.Context, id, ip string) ([]domain.OwnerRef, error) {
	ip = strings.TrimSpace(ip)
	if _, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_connections SET last_egress_ip=? WHERE id=?`), ip, id); err != nil {
		return nil, err
	}
	if ip == "" {
		return []domain.OwnerRef{}, nil
	}
	return s.ownerRefs(ctx, s.db, `SELECT id, name FROM compute_connections WHERE enabled=? AND last_egress_ip=? AND id<>?
		AND driver=(SELECT driver FROM compute_connections WHERE id=?) ORDER BY name`, true, ip, id, id)
}
