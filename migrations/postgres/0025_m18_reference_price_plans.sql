CREATE TABLE reference_price_plans (
    model_id TEXT NOT NULL REFERENCES models(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL CHECK (revision > 0),
    model_revision BIGINT NOT NULL,
    actor_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    content_json TEXT NOT NULL,
    PRIMARY KEY (model_id, revision)
);

CREATE TABLE active_reference_price_plans (
    model_id TEXT PRIMARY KEY,
    revision BIGINT NOT NULL,
    FOREIGN KEY (model_id, revision) REFERENCES reference_price_plans(model_id, revision) ON DELETE CASCADE
);
