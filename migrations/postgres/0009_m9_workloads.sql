ALTER TABLE compute_connections DROP CONSTRAINT compute_connections_driver_check,
    ADD CHECK (length(trim(driver)) BETWEEN 1 AND 64);
ALTER TABLE compute_artifacts DROP CONSTRAINT compute_artifacts_driver_check,
    ADD CHECK (length(trim(driver)) BETWEEN 1 AND 64);
ALTER TABLE compute_deployments DROP CONSTRAINT compute_deployments_driver_check,
    ADD CHECK (length(trim(driver)) BETWEEN 1 AND 64);
ALTER TABLE compute_artifacts DROP CONSTRAINT compute_artifacts_name_version_key;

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
    cost_micro BIGINT NOT NULL DEFAULT 0 CHECK (cost_micro >= 0),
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
    expires_at TIMESTAMPTZ NOT NULL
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
