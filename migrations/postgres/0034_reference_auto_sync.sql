ALTER TABLE price_reference_sources ADD COLUMN active_version_id TEXT REFERENCES price_reference_versions(id);
ALTER TABLE price_reference_sources ADD COLUMN pending_version_id TEXT REFERENCES price_reference_versions(id);
ALTER TABLE price_reference_sources ADD COLUMN breaker_status TEXT NOT NULL DEFAULT 'normal' CHECK (breaker_status IN ('normal', 'tripped'));
ALTER TABLE price_reference_sources ADD COLUMN breaker_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE price_reference_sources ADD COLUMN breaker_alerts_json TEXT NOT NULL DEFAULT '[]';

UPDATE price_reference_sources SET active_version_id = latest_id WHERE active_version_id IS NULL AND latest_id IS NOT NULL;

CREATE TABLE model_reference_pricing (
    model_id TEXT PRIMARY KEY REFERENCES models(id) ON DELETE CASCADE,
    pricing_mode TEXT NOT NULL DEFAULT 'fixed' CHECK (pricing_mode IN ('fixed', 'follow_reference')),
    reference_model TEXT NOT NULL DEFAULT '',
    reference_source TEXT NOT NULL DEFAULT '',
    multiplier_ppm BIGINT NOT NULL DEFAULT 1000000 CHECK (multiplier_ppm > 0),
    resolved_source TEXT NOT NULL DEFAULT '',
    resolved_version_id TEXT NOT NULL DEFAULT '',
    last_synced_at BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX idx_model_reference_pricing_mode ON model_reference_pricing(pricing_mode, reference_model);
