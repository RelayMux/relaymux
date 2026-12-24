CREATE TABLE price_reference_batches (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    effective_at BIGINT NOT NULL,
    published_at BIGINT NOT NULL DEFAULT 0,
    failure TEXT NOT NULL DEFAULT '',
    items_json TEXT NOT NULL
);

CREATE INDEX idx_price_reference_batches_due
    ON price_reference_batches (effective_at, id) WHERE published_at = 0 AND failure = '';

CREATE TABLE active_price_references (
    purpose TEXT NOT NULL CHECK (purpose IN ('procurement', 'retail')),
    target_id TEXT NOT NULL,
    batch_id TEXT NOT NULL REFERENCES price_reference_batches(id),
    version_id TEXT NOT NULL REFERENCES price_reference_reviews(version_id),
    binding_json TEXT NOT NULL,
    PRIMARY KEY (purpose, target_id)
);
