ALTER TABLE models ADD COLUMN traffic_policy_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE providers ADD COLUMN rpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0);
ALTER TABLE providers ADD COLUMN tpm_limit INTEGER NOT NULL DEFAULT 0 CHECK (tpm_limit >= 0);
ALTER TABLE providers ADD COLUMN max_queue_wait_ms INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_wait_ms >= 0);
ALTER TABLE providers ADD COLUMN max_queue_depth INTEGER NOT NULL DEFAULT 0 CHECK (max_queue_depth >= 0);
