-- M16: per-account Modal isolation and provider ownership.
ALTER TABLE compute_connections ADD COLUMN synthetic_hostname TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_connections ADD COLUMN namespace_prefix TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_connections ADD COLUMN last_egress_ip TEXT NOT NULL DEFAULT '';
-- Empty marks a pre-M16 deployment that keeps its legacy remote resource names.
ALTER TABLE compute_deployments ADD COLUMN resource_namespace TEXT NOT NULL DEFAULT '';
ALTER TABLE providers ADD COLUMN compute_connection_id TEXT REFERENCES compute_connections(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_providers_compute_conn ON providers(compute_connection_id);
CREATE UNIQUE INDEX IF NOT EXISTS ux_compute_conn_modal_ns ON compute_connections(namespace_prefix) WHERE driver = 'modal' AND namespace_prefix <> '';
CREATE UNIQUE INDEX IF NOT EXISTS ux_compute_conn_modal_host ON compute_connections(synthetic_hostname) WHERE driver = 'modal' AND synthetic_hostname <> '';
UPDATE providers SET compute_connection_id = (
    SELECT d.connection_id FROM compute_deployments d WHERE d.published_provider_id = providers.id ORDER BY d.created_at LIMIT 1
) WHERE compute_connection_id IS NULL;
