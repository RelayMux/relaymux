package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const isolationAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

var (
	workspaceIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	environmentNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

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

func newNamespacePrefix(used map[string]bool) string {
	for {
		value := "m" + randomToken(6)
		if !used[value] {
			used[value] = true
			return value
		}
	}
}

func (s *Store) usedNamespaces(ctx context.Context, q sqlQuerier, excludeID string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, s.rebind("SELECT namespace_prefix FROM compute_connections WHERE driver='modal' AND id<>?"), excludeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var ns string
		if err := rows.Scan(&ns); err != nil {
			return nil, err
		}
		used[ns] = true
	}
	return used, rows.Err()
}

// prepareModalConnection enforces the M16 account isolation invariants inside the caller's transaction:
// one proxy per Modal account, no https proxy for the Modal control plane, and unique neutral identities.
func (s *Store) prepareModalConnection(ctx context.Context, tx *sql.Tx, c *domain.ComputeConnection) error {
	if c.Driver != domain.ComputeDriverModal {
		c.NamespacePrefix, c.WorkspaceID, c.EnvironmentName = "", "", ""
		return nil
	}
	// Serialize Modal saves so checks can name the existing binding even on concurrent writes.
	if s.driver == DriverPostgres {
		const modalConnectionLockKey int64 = 0x524D4D4F44414C
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", modalConnectionLockKey); err != nil {
			return err
		}
	}
	c.WorkspaceID, c.EnvironmentName = strings.TrimSpace(c.WorkspaceID), strings.TrimSpace(c.EnvironmentName)
	hasProxy := c.ProxyID != nil && strings.TrimSpace(*c.ProxyID) != ""
	if c.WorkspaceID != "" && (c.EgressMode == domain.EgressProxyRequired) != hasProxy {
		return fmt.Errorf("%w: select a proxy for restricted egress or clear the proxy for direct egress", domain.ErrInvalidConfig)
	}
	if c.WorkspaceID != "" || c.EnvironmentName != "" {
		if !workspaceIDPattern.MatchString(c.WorkspaceID) || !environmentNamePattern.MatchString(c.EnvironmentName) {
			return fmt.Errorf("%w: workspace ID and environment are both required", domain.ErrInvalidConfig)
		}
		var otherName string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT name FROM compute_connections
			WHERE driver='modal' AND workspace_id=? AND environment_name=? AND id<>?`),
			c.WorkspaceID, c.EnvironmentName, c.ID).Scan(&otherName)
		if err == nil {
			return fmt.Errorf("%w: workspace and environment are already bound to Modal connection %q", domain.ErrConflict, otherName)
		}
		if err != sql.ErrNoRows {
			return err
		}
	}

	if hasProxy {
		var proto string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT protocol FROM egress_proxies WHERE id=?`), *c.ProxyID).Scan(&proto)
		if err == sql.ErrNoRows {
			return fmt.Errorf("%w: egress proxy not found", domain.ErrInvalidConfig)
		}
		if err != nil {
			return err
		}
		if proto != "http" && proto != "socks5h" {
			return fmt.Errorf("%w: Modal control plane supports only http or socks5h proxies", domain.ErrInvalidConfig)
		}
		if err := s.checkModalProxyAvailable(ctx, tx, *c.ProxyID, c.ID); err != nil {
			return err
		}
	}
	namespaces, err := s.usedNamespaces(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	c.NamespacePrefix = strings.ToLower(strings.TrimSpace(c.NamespacePrefix))
	if c.NamespacePrefix == "" {
		c.NamespacePrefix = newNamespacePrefix(namespaces)
	} else if !domain.IsolationNameRE.MatchString(c.NamespacePrefix) || len(c.NamespacePrefix) > 20 {
		return fmt.Errorf("%w: namespace_prefix must match %s and be at most 20 characters", domain.ErrInvalidConfig, domain.IsolationNameRE)
	} else if namespaces[c.NamespacePrefix] {
		return fmt.Errorf("%w: namespace_prefix is used by another Modal connection", domain.ErrConflict)
	}
	return nil
}

// CheckModalOnboardingProxy rejects using an existing Modal connection's exclusive proxy.
func (s *Store) CheckModalOnboardingProxy(ctx context.Context, proxyID string) error {
	return s.checkModalProxyAvailable(ctx, s.db, proxyID, "")
}

func (s *Store) checkModalProxyAvailable(ctx context.Context, q sqlQuerier, proxyID, excludeID string) error {
	var name string
	err := q.QueryRowContext(ctx, s.rebind(`SELECT name FROM compute_connections
		WHERE driver='modal' AND proxy_id=? AND id<>? ORDER BY name LIMIT 1`), proxyID, excludeID).Scan(&name)
	switch err {
	case nil:
		return fmt.Errorf("%w: proxy is already bound to Modal connection %q", domain.ErrConflict, name)
	case sql.ErrNoRows:
		return nil
	default:
		return err
	}
}

// cascadeConnectionEgress keeps every provider owned by the connection on the connection's egress policy.
func (s *Store) cascadeConnectionEgress(ctx context.Context, tx *sql.Tx, c domain.ComputeConnection) error {
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE providers SET egress_mode=?, proxy_id=?, updated_at=? WHERE compute_connection_id=?`),
		string(c.EgressMode), nullableString(c.ProxyID), s.nowParam(time.Now().UTC()), c.ID)
	return err
}

// ensureModalIsolationDefaults backfills identities for Modal connections created before M16.
func (s *Store) ensureModalIsolationDefaults(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, namespace_prefix FROM compute_connections WHERE driver='modal' ORDER BY created_at, id`)
	if err != nil {
		return err
	}
	type row struct{ id, ns string }
	var all []row
	namespaces := map[string]bool{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.ns); err != nil {
			_ = rows.Close()
			return err
		}
		namespaces[r.ns] = r.ns != ""
		all = append(all, r)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		if r.ns != "" {
			continue
		}
		r.ns = newNamespacePrefix(namespaces)
		if _, err := s.db.ExecContext(ctx, s.rebind(`UPDATE compute_connections SET namespace_prefix=? WHERE id=?`), r.ns, r.id); err != nil {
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
