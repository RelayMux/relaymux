package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ResolveBrandByHost resolves a tenant brand configuration by HTTP Host header,
// falling back to the persisted "default" brand row and finally domain defaults.
func (s *Store) ResolveBrandByHost(ctx context.Context, rawHost string) (domain.BrandConfig, error) {
	host := domain.NormalizeHost(rawHost)
	return readHotConfig(ctx, s.hot, hotBrand, hotKey{id: host}, nil, func() (domain.BrandConfig, error) {
		if brand, ok, err := s.getBrand(ctx, host); err != nil {
			return domain.BrandConfig{}, err
		} else if ok {
			return brand, nil
		}

		if host != domain.DefaultBrandHost {
			if brand, ok, err := s.getBrand(ctx, domain.DefaultBrandHost); err != nil {
				return domain.BrandConfig{}, err
			} else if ok {
				return brand, nil
			}
		}
		return domain.DefaultBrand(), nil
	})
}

// UpsertBrand inserts or updates a white-label brand configuration for a host.
func (s *Store) UpsertBrand(ctx context.Context, raw domain.BrandConfig) (domain.BrandConfig, error) {
	if err := raw.Validate(); err != nil {
		return domain.BrandConfig{}, err
	}
	brand := raw.Normalized()

	updatedExpr := "CURRENT_TIMESTAMP"
	if s.driver == DriverPostgres {
		updatedExpr = "NOW()"
	}
	query := s.rebind(fmt.Sprintf(`
		INSERT INTO brand_configs (
			host, brand_name, subtitle, description,
			accent_dark, accent_light, favicon_url,
			default_theme, api_base_url, commercial_license
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (host) DO UPDATE SET
			brand_name = excluded.brand_name,
			subtitle = excluded.subtitle,
			description = excluded.description,
			accent_dark = excluded.accent_dark,
			accent_light = excluded.accent_light,
			favicon_url = excluded.favicon_url,
			default_theme = excluded.default_theme,
			api_base_url = excluded.api_base_url,
			commercial_license = excluded.commercial_license,
			updated_at = %s
	`, updatedExpr))

	_, err := s.db.ExecContext(
		ctx,
		query,
		brand.Host,
		brand.BrandName,
		brand.Subtitle,
		brand.Description,
		brand.AccentDark,
		brand.AccentLight,
		brand.FaviconURL,
		string(brand.DefaultTheme),
		brand.APIBaseURL,
		brand.CommercialLicense,
	)
	if err != nil {
		return domain.BrandConfig{}, fmt.Errorf("upsert brand %q: %w", brand.Host, err)
	}
	s.invalidateHot(hotBrand)
	return brand, nil
}

// ListBrands returns all persisted white-label brand rows ordered by host.
func (s *Store) ListBrands(ctx context.Context) ([]domain.BrandConfig, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT host, brand_name, subtitle, description,
		       accent_dark, accent_light, favicon_url,
		       default_theme, api_base_url, commercial_license
		FROM brand_configs
		ORDER BY host ASC
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.BrandConfig{}
	for rows.Next() {
		var (
			b     domain.BrandConfig
			theme string
		)
		if err := rows.Scan(
			&b.Host, &b.BrandName, &b.Subtitle, &b.Description,
			&b.AccentDark, &b.AccentLight, &b.FaviconURL,
			&theme, &b.APIBaseURL, &b.CommercialLicense,
		); err != nil {
			return nil, err
		}
		b.DefaultTheme = domain.ThemeMode(theme)
		out = append(out, b.Normalized())
	}
	return out, rows.Err()
}

func (s *Store) getBrand(ctx context.Context, host string) (domain.BrandConfig, bool, error) {
	query := s.rebind(`
		SELECT host, brand_name, subtitle, description,
		       accent_dark, accent_light, favicon_url,
		       default_theme, api_base_url, commercial_license
		FROM brand_configs
		WHERE host = ?
	`)
	var (
		b     domain.BrandConfig
		theme string
	)
	err := s.db.QueryRowContext(ctx, query, host).Scan(
		&b.Host,
		&b.BrandName,
		&b.Subtitle,
		&b.Description,
		&b.AccentDark,
		&b.AccentLight,
		&b.FaviconURL,
		&theme,
		&b.APIBaseURL,
		&b.CommercialLicense,
	)
	if err == sql.ErrNoRows {
		return domain.BrandConfig{}, false, nil
	}
	if err != nil {
		return domain.BrandConfig{}, false, fmt.Errorf("query brand %q: %w", host, err)
	}
	b.DefaultTheme = domain.ThemeMode(theme)
	b = b.Normalized()
	return b, true, nil
}
