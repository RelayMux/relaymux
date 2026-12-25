ALTER TABLE compute_deployments ADD COLUMN scaledown_window_override INTEGER CHECK (scaledown_window_override BETWEEN 2 AND 3600);
ALTER TABLE compute_deployments ADD COLUMN scaledown_window_observed INTEGER CHECK (scaledown_window_observed BETWEEN 2 AND 3600);
ALTER TABLE compute_deployments ADD COLUMN scaledown_sync_status TEXT NOT NULL DEFAULT 'inherited'
    CHECK (scaledown_sync_status IN ('inherited', 'synced', 'pending', 'mismatch', 'failed'));
ALTER TABLE compute_deployments ADD COLUMN scaledown_sync_error TEXT NOT NULL DEFAULT '';
ALTER TABLE compute_deployments ADD COLUMN scaledown_synced_at TIMESTAMPTZ;
