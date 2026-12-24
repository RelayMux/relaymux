CREATE TABLE reference_rollouts (
    id TEXT PRIMARY KEY,
    mode TEXT NOT NULL CHECK(mode IN ('pilot','batch')),
    approval TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('observing','confirmed','paused','reverted')),
    reconciliation TEXT NOT NULL DEFAULT ''
);
CREATE TABLE reference_rollout_models (
    rollout_id TEXT NOT NULL REFERENCES reference_rollouts(id),
    model_id TEXT NOT NULL,
    revision BIGINT NOT NULL,
    previous_revision BIGINT NOT NULL,
    PRIMARY KEY(rollout_id,model_id)
);
