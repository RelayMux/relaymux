-- M3: Unified multimodal routes, Goja plugins, 6-state async tasks,
-- white-label media custody, guardrails rules, and S3 backup ops.

ALTER TABLE model_routes ADD COLUMN plugin_id TEXT NOT NULL DEFAULT '';
ALTER TABLE model_routes ADD COLUMN plugin_config_json TEXT NOT NULL DEFAULT '{}';

CREATE TABLE plugin_bundles (
    id TEXT PRIMARY KEY,
    version TEXT NOT NULL,
    modality TEXT NOT NULL CHECK (modality IN ('llm', 'image', 'video', 'audio', 'embedding')),
    manifest_json TEXT NOT NULL,
    source_js TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE async_tasks (
    id TEXT PRIMARY KEY,
    request_id TEXT NOT NULL UNIQUE REFERENCES holds(request_id) ON DELETE RESTRICT,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id TEXT NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    model_id TEXT NOT NULL REFERENCES models(id) ON DELETE RESTRICT,
    provider_id TEXT NOT NULL REFERENCES providers(id) ON DELETE RESTRICT,
    route_id TEXT NOT NULL REFERENCES model_routes(id) ON DELETE RESTRICT,
    plugin_id TEXT NOT NULL,
    modality TEXT NOT NULL,
    endpoint TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('queued', 'submitting', 'in_progress', 'completed', 'failed', 'cancelled')),
    request_json TEXT NOT NULL DEFAULT '{}',
    upstream_task_id TEXT NOT NULL DEFAULT '',
    result_json TEXT NOT NULL DEFAULT '{}',
    error_code TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    webhook_url TEXT NOT NULL DEFAULT '',
    webhook_secret_enc TEXT NOT NULL DEFAULT '',
    poll_attempts INTEGER NOT NULL DEFAULT 0,
    next_poll_at TIMESTAMPTZ,
    lease_until TIMESTAMPTZ,
    timeout_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ
);
CREATE INDEX idx_async_tasks_user_active ON async_tasks(user_id, status);
CREATE INDEX idx_async_tasks_poll ON async_tasks(status, next_poll_at, lease_until);
CREATE INDEX idx_async_tasks_user_created ON async_tasks(user_id, created_at DESC);

CREATE TABLE task_webhook_deliveries (
    event_id TEXT PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES async_tasks(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    next_retry_at TIMESTAMPTZ NOT NULL,
    last_http_status INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_task_webhooks_pending ON task_webhook_deliveries(status, next_retry_at);

CREATE TABLE media_assets (
    id TEXT PRIMARY KEY,
    task_id TEXT,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    storage_key TEXT NOT NULL UNIQUE,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    sha256 TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('staging', 'ready', 'expired', 'deleted')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_media_assets_task ON media_assets(task_id);
CREATE INDEX idx_media_assets_status_exp ON media_assets(status, expires_at);

CREATE TABLE guardrail_rules (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('keyword', 'regex')),
    pattern TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    scope TEXT NOT NULL CHECK (scope IN ('pre', 'post', 'both')),
    action TEXT NOT NULL CHECK (action IN ('shadow', 'enforce')),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_guardrail_rules_enabled ON guardrail_rules(enabled, scope);

CREATE TABLE backup_runs (
    id TEXT PRIMARY KEY,
    trigger_source TEXT NOT NULL CHECK (trigger_source IN ('manual', 'scheduled')),
    storage_key TEXT NOT NULL DEFAULT '',
    size_bytes BIGINT NOT NULL DEFAULT 0 CHECK (size_bytes >= 0),
    sha256 TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ
);
CREATE INDEX idx_backup_runs_created ON backup_runs(created_at DESC);
