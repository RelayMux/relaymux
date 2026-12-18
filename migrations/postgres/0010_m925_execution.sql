-- Delivery evidence survives cancellation, route drain and process restarts.
CREATE TABLE compute_executions (
    request_id TEXT PRIMARY KEY,
    deployment_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    artifact_id TEXT NOT NULL REFERENCES compute_builds(artifact_id),
    route_id TEXT NOT NULL,
    owner_id TEXT NOT NULL UNIQUE,
    input_digest TEXT NOT NULL,
    deadline BIGINT NOT NULL,
    phase TEXT NOT NULL CHECK (phase IN ('dispatch','accepted','running','unknown','completed','failed')),
    handle TEXT NOT NULL DEFAULT '',
    heartbeat BIGINT NOT NULL DEFAULT 0,
    cleaned INTEGER NOT NULL DEFAULT 0,
    FOREIGN KEY (deployment_id,revision) REFERENCES compute_revisions(deployment_id,revision)
);
CREATE INDEX idx_execution_drain ON compute_executions(route_id,phase);
CREATE INDEX idx_execution_cleanup ON compute_executions(cleaned,deadline);
