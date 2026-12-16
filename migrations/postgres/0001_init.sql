-- RelayMux M0 Schema (PostgreSQL)
-- Dialect: PostgreSQL (pgx/v5)

CREATE TABLE IF NOT EXISTS brand_configs (
    host TEXT PRIMARY KEY,
    brand_name TEXT NOT NULL,
    subtitle TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    accent_dark TEXT NOT NULL DEFAULT '#4C86C6',
    accent_light TEXT NOT NULL DEFAULT '#2E64A4',
    favicon_url TEXT NOT NULL DEFAULT '',
    default_theme TEXT NOT NULL DEFAULT 'dark',
    api_base_url TEXT NOT NULL DEFAULT '',
    commercial_license BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO brand_configs (
    host,
    brand_name,
    subtitle,
    description,
    accent_dark,
    accent_light,
    favicon_url,
    default_theme,
    api_base_url,
    commercial_license
) VALUES (
    'default',
    'RelayMux',
    'Model-First AI Gateway',
    'Unified OpenAI, Anthropic, Gemini, and asynchronous multimodal endpoints under one API key.',
    '#4C86C6',
    '#2E64A4',
    '',
    'dark',
    '',
    FALSE
) ON CONFLICT (host) DO NOTHING;
