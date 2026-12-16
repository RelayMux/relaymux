-- RelayMux M1 Core Schema (SQLite)
-- Dialect: SQLite (modernc.org/sqlite)
-- Monetary Convention: All *_micro columns store exact int64 fixed-point micro-credits (1 credit = 1,000,000 micro).

CREATE TABLE IF NOT EXISTS egress_proxies (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    protocol TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password_enc TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user',
    status TEXT NOT NULL DEFAULT 'active',
    balance_micro INTEGER NOT NULL DEFAULT 0 CHECK (balance_micro >= 0),
    held_micro INTEGER NOT NULL DEFAULT 0 CHECK (held_micro >= 0),
    version INTEGER NOT NULL DEFAULT 0,
    totp_secret_enc TEXT NOT NULL DEFAULT '',
    totp_enabled INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    csrf_token TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    ip_addr TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS access_tiers (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    allowed_models_json TEXT NOT NULL DEFAULT '["*"]',
    rpm_limit INTEGER NOT NULL DEFAULT 60,
    max_concurrency INTEGER NOT NULL DEFAULT 5,
    max_async_tasks INTEGER NOT NULL DEFAULT 5,
    is_default INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 100,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT OR IGNORE INTO access_tiers (
    id, slug, name, allowed_models_json, rpm_limit, max_concurrency, max_async_tasks, is_default, sort_order
) VALUES (
    'tier_default', 'default', 'Standard', '["*"]', 60, 5, 5, 1, 10
);

CREATE TABLE IF NOT EXISTS user_tier_overrides (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    tier_id TEXT NOT NULL REFERENCES access_tiers(id),
    rpm_limit_override INTEGER DEFAULT NULL,
    max_concurrency_override INTEGER DEFAULT NULL,
    max_async_tasks_override INTEGER DEFAULT NULL,
    bypass_rate_limits INTEGER NOT NULL DEFAULT 0,
    updated_by TEXT NOT NULL DEFAULT 'system',
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS api_keys (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name TEXT NOT NULL DEFAULT '',
    key_prefix TEXT NOT NULL,
    key_hash TEXT NOT NULL UNIQUE,
    allowed_models_json TEXT NOT NULL DEFAULT '["*"]',
    rpm_limit INTEGER DEFAULT NULL,
    max_concurrency INTEGER DEFAULT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    expires_at TEXT DEFAULT NULL,
    last_used_at TEXT DEFAULT NULL,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_api_keys_user_status ON api_keys(user_id, status);

CREATE TABLE IF NOT EXISTS providers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    protocol_type TEXT NOT NULL,
    base_url TEXT NOT NULL,
    api_key_enc TEXT NOT NULL DEFAULT '',
    extra_headers_json TEXT NOT NULL DEFAULT '{}',
    egress_mode TEXT NOT NULL DEFAULT 'direct',
    proxy_id TEXT DEFAULT NULL REFERENCES egress_proxies(id) ON DELETE RESTRICT,
    timeout_ms INTEGER NOT NULL DEFAULT 120000,
    max_concurrency INTEGER NOT NULL DEFAULT 20,
    health_status TEXT NOT NULL DEFAULT 'unknown',
    circuit_open_until TEXT DEFAULT NULL,
    last_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS models (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL DEFAULT '',
    modality TEXT NOT NULL DEFAULT 'llm',
    access_mode TEXT NOT NULL DEFAULT 'public',
    routing_strategy TEXT NOT NULL DEFAULT 'failover',
    sticky_enabled INTEGER NOT NULL DEFAULT 0,
    sticky_ttl_sec INTEGER NOT NULL DEFAULT 1800,
    billing_mode TEXT NOT NULL DEFAULT 'per_token',
    input_micro_per_1m INTEGER NOT NULL DEFAULT 0,
    output_micro_per_1m INTEGER NOT NULL DEFAULT 0,
    cache_read_micro_per_1m INTEGER NOT NULL DEFAULT 0,
    cache_write_micro_per_1m INTEGER NOT NULL DEFAULT 0,
    fixed_micro INTEGER NOT NULL DEFAULT 0,
    min_hold_micro INTEGER NOT NULL DEFAULT 1000,
    retail_spec_json TEXT NOT NULL DEFAULT '{}',
    visible_in_storefront INTEGER NOT NULL DEFAULT 1,
    enabled INTEGER NOT NULL DEFAULT 1,
    sort_order INTEGER NOT NULL DEFAULT 100,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_models_enabled_modality ON models(enabled, modality, sort_order, id);

CREATE TABLE IF NOT EXISTS model_routes (
    id TEXT PRIMARY KEY,
    model_id TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    upstream_model TEXT NOT NULL,
    priority INTEGER NOT NULL DEFAULT 10,
    weight INTEGER NOT NULL DEFAULT 100,
    zone TEXT NOT NULL DEFAULT '',
    cost_spec_json TEXT NOT NULL DEFAULT '{}',
    allow_lossy_failover INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(model_id, provider_id, upstream_model)
);
CREATE INDEX IF NOT EXISTS idx_model_routes_model ON model_routes(model_id, enabled, priority, id);
CREATE INDEX IF NOT EXISTS idx_model_routes_provider ON model_routes(provider_id);

CREATE TABLE IF NOT EXISTS holds (
    request_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    api_key_id TEXT NOT NULL REFERENCES api_keys(id),
    model_id TEXT NOT NULL,
    endpoint TEXT NOT NULL DEFAULT '',
    hold_micro INTEGER NOT NULL CHECK (hold_micro >= 0),
    settled_micro INTEGER NOT NULL DEFAULT 0 CHECK (settled_micro >= 0),
    status TEXT NOT NULL DEFAULT 'held',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_holds_user_status ON holds(user_id, status, created_at);

CREATE TABLE IF NOT EXISTS ledger_entries (
    id TEXT PRIMARY KEY,
    request_id TEXT NOT NULL DEFAULT '',
    user_id TEXT NOT NULL REFERENCES users(id),
    api_key_id TEXT DEFAULT NULL,
    event_type TEXT NOT NULL,
    delta_micro INTEGER NOT NULL,
    balance_after_micro INTEGER NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_ledger_entries_user_created ON ledger_entries(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS user_debts (
    user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    debt_micro INTEGER NOT NULL DEFAULT 0 CHECK (debt_micro >= 0),
    last_request_id TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS usage_records (
    request_id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    api_key_id TEXT NOT NULL,
    model_id TEXT NOT NULL,
    provider_id TEXT NOT NULL DEFAULT '',
    route_id TEXT NOT NULL DEFAULT '',
    upstream_model TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL DEFAULT '',
    endpoint TEXT NOT NULL DEFAULT '',
    is_stream INTEGER NOT NULL DEFAULT 0,
    input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    cached_input_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    charge_micro INTEGER NOT NULL DEFAULT 0,
    ttft_ms INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    status_code INTEGER NOT NULL DEFAULT 200,
    error_code TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_usage_records_user ON usage_records(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_records_key ON usage_records(api_key_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_usage_records_model ON usage_records(model_id, created_at DESC);
