ALTER TABLE compute_connections ADD COLUMN workspace_id TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_connections ADD COLUMN environment_name TEXT NOT NULL DEFAULT '';
UPDATE compute_connections SET status='unverified', last_verified_at=NULL WHERE driver='modal';
CREATE UNIQUE INDEX ux_modal_target ON compute_connections(workspace_id,environment_name)
    WHERE driver='modal' AND workspace_id <> '';
CREATE UNIQUE INDEX ux_modal_bound_proxy ON compute_connections(proxy_id)
    WHERE driver='modal' AND workspace_id <> '' AND proxy_id IS NOT NULL;
