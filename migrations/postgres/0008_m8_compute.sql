-- M8: Managed Model Deployment & GPU Compute Control Plane (Mod 9) + route drain fence.

ALTER TABLE model_routes ADD COLUMN drain_state TEXT NOT NULL DEFAULT 'active' CHECK (drain_state IN ('active', 'draining', 'drained'));
CREATE INDEX IF NOT EXISTS idx_async_tasks_route_active ON async_tasks(route_id, status);

CREATE TABLE IF NOT EXISTS compute_connections (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    driver TEXT NOT NULL CHECK (driver IN ('modal', 'fake')),
    credential_enc TEXT NOT NULL DEFAULT '',
    egress_mode TEXT NOT NULL DEFAULT 'direct' CHECK (egress_mode IN ('direct', 'proxy_required')),
    proxy_id TEXT REFERENCES egress_proxies(id) ON DELETE SET NULL,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'unverified',
    last_verified_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS compute_artifacts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    driver TEXT NOT NULL CHECK (driver IN ('modal', 'fake')),
    modality TEXT NOT NULL CHECK (modality IN ('llm', 'image', 'video', 'audio', 'embedding')),
    protocol_plugin_id TEXT NOT NULL DEFAULT '',
    runtime_spec_json TEXT NOT NULL DEFAULT '{}',
    artifact_sha256 TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    UNIQUE(name, version)
);

CREATE TABLE IF NOT EXISTS compute_deployments (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    connection_id TEXT NOT NULL REFERENCES compute_connections(id) ON DELETE RESTRICT,
    artifact_id TEXT NOT NULL REFERENCES compute_artifacts(id) ON DELETE RESTRICT,
    driver TEXT NOT NULL CHECK (driver IN ('modal', 'fake')),
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
    app_name TEXT NOT NULL,
    remote_app_id TEXT NOT NULL DEFAULT '',
    base_url TEXT NOT NULL DEFAULT '',
    inference_secret_enc TEXT NOT NULL DEFAULT '',
    lifecycle_state TEXT NOT NULL DEFAULT 'draft' CHECK (lifecycle_state IN ('draft', 'deploying', 'deployed', 'healthy', 'published', 'draining', 'stopped', 'failed')),
    drain_deadline_at TIMESTAMPTZ,
    health_status TEXT NOT NULL DEFAULT 'unknown',
    last_health_at TIMESTAMPTZ,
    published_provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
    published_model_id TEXT REFERENCES models(id) ON DELETE SET NULL,
    published_route_id TEXT REFERENCES model_routes(id) ON DELETE SET NULL,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_compute_deployments_conn ON compute_deployments(connection_id, lifecycle_state);

CREATE TABLE IF NOT EXISTS compute_revisions (
    id TEXT PRIMARY KEY,
    deployment_id TEXT NOT NULL REFERENCES compute_deployments(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL CHECK (revision >= 1),
    artifact_id TEXT NOT NULL REFERENCES compute_artifacts(id) ON DELETE RESTRICT,
    app_name TEXT NOT NULL,
    remote_app_id TEXT NOT NULL DEFAULT '',
    base_url TEXT NOT NULL DEFAULT '',
    provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
    route_id TEXT REFERENCES model_routes(id) ON DELETE SET NULL,
    state TEXT NOT NULL DEFAULT 'created',
    created_at TIMESTAMPTZ NOT NULL,
    stopped_at TIMESTAMPTZ,
    UNIQUE(deployment_id, revision)
);

CREATE TABLE IF NOT EXISTS compute_jobs (
    id TEXT PRIMARY KEY,
    deployment_id TEXT REFERENCES compute_deployments(id) ON DELETE CASCADE,
    connection_id TEXT NOT NULL REFERENCES compute_connections(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL DEFAULT 0,
    action TEXT NOT NULL CHECK (action IN ('verify_connection', 'deploy', 'reconcile', 'health_check', 'drain', 'stop')),
    idempotency_key TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'needs_reconcile', 'succeeded', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    remote_ref TEXT NOT NULL DEFAULT '',
    sanitized_log TEXT NOT NULL DEFAULT '',
    result_json TEXT NOT NULL DEFAULT '{}',
    error_message TEXT NOT NULL DEFAULT '',
    lease_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_compute_jobs_deployment ON compute_jobs(deployment_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_compute_jobs_status ON compute_jobs(status, updated_at DESC);
