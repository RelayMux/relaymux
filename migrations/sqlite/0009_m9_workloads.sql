-- Keep FK enforcement enabled inside the migration transaction. Copy parents first, drop children first.
ALTER TABLE compute_connections RENAME TO old_compute_connections;
ALTER TABLE compute_artifacts RENAME TO old_compute_artifacts;
ALTER TABLE compute_deployments RENAME TO old_compute_deployments;
ALTER TABLE compute_revisions RENAME TO old_compute_revisions;
ALTER TABLE compute_jobs RENAME TO old_compute_jobs;

CREATE TABLE IF NOT EXISTS compute_connections (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    driver TEXT NOT NULL CHECK (length(trim(driver)) BETWEEN 1 AND 64),
    credential_enc TEXT NOT NULL DEFAULT '',
    egress_mode TEXT NOT NULL DEFAULT 'direct' CHECK (egress_mode IN ('direct', 'proxy_required')),
    proxy_id TEXT REFERENCES egress_proxies(id) ON DELETE SET NULL,
    metadata_json TEXT NOT NULL DEFAULT '{}',
    status TEXT NOT NULL DEFAULT 'unverified',
    last_verified_at TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS compute_artifacts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    driver TEXT NOT NULL CHECK (length(trim(driver)) BETWEEN 1 AND 64),
    modality TEXT NOT NULL CHECK (modality IN ('llm', 'image', 'video', 'audio', 'embedding')),
    protocol_plugin_id TEXT NOT NULL DEFAULT '',
    runtime_spec_json TEXT NOT NULL DEFAULT '{}',
    artifact_sha256 TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS compute_deployments (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    connection_id TEXT NOT NULL REFERENCES compute_connections(id) ON DELETE RESTRICT,
    artifact_id TEXT NOT NULL REFERENCES compute_artifacts(id) ON DELETE RESTRICT,
    driver TEXT NOT NULL CHECK (length(trim(driver)) BETWEEN 1 AND 64),
    revision INTEGER NOT NULL DEFAULT 1 CHECK (revision >= 1),
    app_name TEXT NOT NULL,
    remote_app_id TEXT NOT NULL DEFAULT '',
    base_url TEXT NOT NULL DEFAULT '',
    inference_secret_enc TEXT NOT NULL DEFAULT '',
    lifecycle_state TEXT NOT NULL DEFAULT 'draft' CHECK (lifecycle_state IN ('draft', 'deploying', 'deployed', 'healthy', 'published', 'draining', 'stopped', 'failed')),
    drain_deadline_at TEXT,
    health_status TEXT NOT NULL DEFAULT 'unknown',
    last_health_at TEXT,
    published_provider_id TEXT REFERENCES providers(id) ON DELETE SET NULL,
    published_model_id TEXT REFERENCES models(id) ON DELETE SET NULL,
    published_route_id TEXT REFERENCES model_routes(id) ON DELETE SET NULL,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);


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
    created_at TEXT NOT NULL,
    stopped_at TEXT,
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
    lease_until TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    completed_at TEXT
);

INSERT INTO compute_connections SELECT * FROM old_compute_connections;
INSERT INTO compute_artifacts SELECT * FROM old_compute_artifacts;
INSERT INTO compute_deployments SELECT * FROM old_compute_deployments;
INSERT INTO compute_revisions SELECT * FROM old_compute_revisions;
INSERT INTO compute_jobs SELECT * FROM old_compute_jobs;
DROP TABLE old_compute_jobs;
DROP TABLE old_compute_revisions;
DROP TABLE old_compute_deployments;
DROP TABLE old_compute_artifacts;
DROP TABLE old_compute_connections;

CREATE INDEX IF NOT EXISTS idx_compute_deployments_conn ON compute_deployments(connection_id, lifecycle_state);
CREATE INDEX IF NOT EXISTS idx_compute_jobs_deployment ON compute_jobs(deployment_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_compute_jobs_status ON compute_jobs(status, updated_at DESC);

-- Name and version identify the logical blueprint, never a particular build.
CREATE TABLE compute_blueprints (
    name TEXT NOT NULL,
    version TEXT NOT NULL,
    digest TEXT NOT NULL,
    definition TEXT NOT NULL,
    PRIMARY KEY(name, version),
    UNIQUE(digest)
);
CREATE TABLE compute_runtimes (
    digest TEXT PRIMARY KEY,
    definition TEXT NOT NULL
);
CREATE TABLE compute_builds (
    artifact_id TEXT PRIMARY KEY REFERENCES compute_artifacts(id),
    blueprint_digest TEXT NOT NULL REFERENCES compute_blueprints(digest),
    runtime_digest TEXT NOT NULL REFERENCES compute_runtimes(digest),
    build_digest TEXT NOT NULL UNIQUE,
    target_json TEXT NOT NULL
);
CREATE TABLE compute_leases (
    id TEXT PRIMARY KEY,
    connection_id TEXT NOT NULL REFERENCES compute_connections(id),
    target_json TEXT NOT NULL,
    remote_id TEXT,
    volume_id TEXT,
    cost_micro INTEGER NOT NULL DEFAULT 0 CHECK (cost_micro >= 0),
    state TEXT NOT NULL CHECK (state IN ('acquiring','active','releasing','released','deleting_volume','deleted','unknown')),
    pending_action TEXT NOT NULL,
    UNIQUE(connection_id,remote_id),
    UNIQUE(connection_id,volume_id)
);
CREATE TABLE compute_revision_plans (
    deployment_id TEXT PRIMARY KEY REFERENCES compute_deployments(id),
    series TEXT NOT NULL,
    revision INTEGER NOT NULL,
    artifact_id TEXT NOT NULL REFERENCES compute_artifacts(id),
    lease_id TEXT REFERENCES compute_leases(id),
    UNIQUE(series,revision),
    FOREIGN KEY(deployment_id,revision) REFERENCES compute_revisions(deployment_id,revision)
);
INSERT INTO compute_revision_plans(deployment_id,series,revision,artifact_id)
    SELECT id,id,revision,artifact_id FROM compute_deployments;
CREATE INDEX idx_compute_lease_usage ON compute_revision_plans(lease_id);

-- Short-lived admission records for synchronous relay and streaming calls.
CREATE TABLE compute_calls (
    request_id TEXT PRIMARY KEY,
    route_id TEXT NOT NULL REFERENCES model_routes(id),
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_compute_calls_route ON compute_calls(route_id,expires_at);

CREATE TABLE compute_requests (
    key_hash TEXT PRIMARY KEY,
    payload_hash TEXT NOT NULL,
    request_id TEXT NOT NULL UNIQUE
);

-- A plugin ID is mutable across releases. Preserve the exact codec for old jobs.
CREATE TABLE compute_route_plugins (
    route_id TEXT PRIMARY KEY REFERENCES model_routes(id) ON DELETE CASCADE,
    plugin_id TEXT NOT NULL,
    version TEXT NOT NULL,
    modality TEXT NOT NULL,
    manifest_json TEXT NOT NULL,
    source_js TEXT NOT NULL,
    sha256 TEXT NOT NULL
);
INSERT INTO compute_route_plugins(route_id,plugin_id,version,modality,manifest_json,source_js,sha256)
    SELECT r.id,p.id,p.version,p.modality,p.manifest_json,p.source_js,p.sha256
    FROM model_routes r JOIN plugin_bundles p ON p.id=r.plugin_id
    WHERE EXISTS (SELECT 1 FROM compute_revisions v WHERE v.route_id=r.id);
CREATE INDEX idx_compute_deployed_route ON compute_deployments(published_route_id);
CREATE INDEX idx_compute_deployed_provider ON compute_deployments(published_provider_id);
