package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func normalizeProxyProtocol(raw string) (string, error) {
	p := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ":")
	switch p {
	case "http", "https", "socks5h":
		return p, nil
	case "socks5":
		// Always upgrade socks5 to socks5h to guarantee remote DNS resolution.
		return "socks5h", nil
	default:
		return "", fmt.Errorf("%w: unsupported proxy protocol %q", domain.ErrInvalidConfig, raw)
	}
}

func (s *Store) CreateProxy(ctx context.Context, p domain.EgressProxy) (domain.EgressProxy, error) {
	proto, err := normalizeProxyProtocol(p.Protocol)
	if err != nil {
		return domain.EgressProxy{}, err
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Host = strings.Trim(strings.TrimSpace(p.Host), "[]")
	if p.Name == "" || p.Host == "" || p.Port < 1 || p.Port > 65535 {
		return domain.EgressProxy{}, fmt.Errorf("%w: invalid proxy name, host, or port", domain.ErrInvalidConfig)
	}
	if p.ID == "" {
		p.ID = newID("prx")
	}
	p.Protocol = proto
	encPass, err := s.encryptSecret(p.Password)
	if err != nil {
		return domain.EgressProxy{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		INSERT INTO egress_proxies (id, name, protocol, host, port, username, password_enc, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if _, err := s.db.ExecContext(ctx, q, p.ID, p.Name, p.Protocol, p.Host, p.Port, p.Username, encPass, p.Enabled, s.nowParam(now), s.nowParam(now)); err != nil {
		return domain.EgressProxy{}, classifyDBErr(err)
	}
	p.HasPassword = p.Password != ""
	p.CreatedAt = now
	p.UpdatedAt = now
	s.invalidateHot(hotProxy)
	return p, nil
}

func (s *Store) UpdateProxy(ctx context.Context, p domain.EgressProxy, keepPassword bool) (domain.EgressProxy, error) {
	existing, err := s.getProxy(ctx, p.ID, true)
	if err != nil {
		return domain.EgressProxy{}, err
	}
	proto, err := normalizeProxyProtocol(p.Protocol)
	if err != nil {
		return domain.EgressProxy{}, err
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Host = strings.Trim(strings.TrimSpace(p.Host), "[]")
	if p.Name == "" || p.Host == "" || p.Port < 1 || p.Port > 65535 {
		return domain.EgressProxy{}, fmt.Errorf("%w: invalid proxy fields", domain.ErrInvalidConfig)
	}
	p.Protocol = proto
	if existing.Enabled && !p.Enabled {
		if err := s.proxyInUse(ctx, s.db, p.ID, true); err != nil {
			return domain.EgressProxy{}, err
		}
	}
	if proto == "https" {
		if refs, err := s.ownerRefs(ctx, s.db, `SELECT id, name FROM compute_connections WHERE driver='modal' AND proxy_id=?`, p.ID); err != nil {
			return domain.EgressProxy{}, err
		} else if len(refs) > 0 {
			return domain.EgressProxy{}, fmt.Errorf("%w: proxy is bound to Modal connection %q, which supports only http or socks5h", domain.ErrInvalidConfig, refs[0].Name)
		}
	}
	password := p.Password
	if keepPassword {
		password = existing.Password
	}
	encPass, err := s.encryptSecret(password)
	if err != nil {
		return domain.EgressProxy{}, err
	}
	now := time.Now().UTC()
	q := s.rebind(`
		UPDATE egress_proxies
		SET name = ?, protocol = ?, host = ?, port = ?, username = ?, password_enc = ?, enabled = ?, updated_at = ?
		WHERE id = ?
	`)
	if _, err := s.db.ExecContext(ctx, q, p.Name, p.Protocol, p.Host, p.Port, p.Username, encPass, p.Enabled, s.nowParam(now), p.ID); err != nil {
		return domain.EgressProxy{}, classifyDBErr(err)
	}
	s.invalidateHot(hotProxy)
	return s.GetProxy(ctx, p.ID, false)
}

func (s *Store) DeleteProxy(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if err := s.proxyInUse(ctx, s.db, id, false); err != nil {
		return err
	}
	q := s.rebind(`DELETE FROM egress_proxies WHERE id = ?`)
	res, err := s.db.ExecContext(ctx, q, id)
	if err != nil {
		return classifyDBErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	s.invalidateHot(hotProxy, hotProvider, hotRoutes)
	return nil
}

func (s *Store) GetProxy(ctx context.Context, id string, includeSecret bool) (domain.EgressProxy, error) {
	id = strings.TrimSpace(id)
	return readHotConfig(ctx, s.hot, hotProxy, hotKey{id: id, option: includeSecret}, nil, func() (domain.EgressProxy, error) {
		return s.getProxy(ctx, id, includeSecret)
	})
}

func (s *Store) getProxy(ctx context.Context, id string, includeSecret bool) (domain.EgressProxy, error) {
	q := s.rebind(`
		SELECT id, name, protocol, host, port, username, password_enc, enabled, created_at, updated_at
		FROM egress_proxies WHERE id = ?
	`)
	var (
		p       domain.EgressProxy
		passEnc string
		ca, ua  any
	)
	err := s.db.QueryRowContext(ctx, q, strings.TrimSpace(id)).Scan(
		&p.ID, &p.Name, &p.Protocol, &p.Host, &p.Port, &p.Username, &passEnc, &p.Enabled, &ca, &ua,
	)
	if err == sql.ErrNoRows {
		return domain.EgressProxy{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.EgressProxy{}, err
	}
	p.HasPassword = passEnc != ""
	if includeSecret && passEnc != "" {
		plain, err := s.decryptSecret(passEnc)
		if err != nil {
			return domain.EgressProxy{}, err
		}
		p.Password = plain
	}
	p.CreatedAt = parseSQLTime(ca)
	p.UpdatedAt = parseSQLTime(ua)
	return p, nil
}

func (s *Store) ListProxies(ctx context.Context) ([]domain.EgressProxy, error) {
	q := `SELECT id, name, protocol, host, port, username, password_enc, enabled, created_at, updated_at FROM egress_proxies ORDER BY name ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.EgressProxy{}
	for rows.Next() {
		var (
			p       domain.EgressProxy
			passEnc string
			ca, ua  any
		)
		if err := rows.Scan(&p.ID, &p.Name, &p.Protocol, &p.Host, &p.Port, &p.Username, &passEnc, &p.Enabled, &ca, &ua); err != nil {
			return nil, err
		}
		p.HasPassword = passEnc != ""
		p.CreatedAt = parseSQLTime(ca)
		p.UpdatedAt = parseSQLTime(ua)
		out = append(out, p)
	}
	return out, rows.Err()
}
