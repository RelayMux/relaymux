CREATE TABLE ledger_cutovers (
    batch_id TEXT PRIMARY KEY,
    generation BIGINT UNIQUE NOT NULL,
    approval TEXT NOT NULL,
    source_report TEXT NOT NULL,
    target_digest TEXT NOT NULL,
    verified_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE ledger_conversion_receipts (
    batch_id TEXT NOT NULL REFERENCES ledger_cutovers(batch_id),
    subject_id TEXT NOT NULL,
    account TEXT NOT NULL,
    cny_micro BIGINT NOT NULL CHECK(cny_micro >= 0),
    usd_micro BIGINT NOT NULL CHECK(usd_micro >= 0),
    remainder BIGINT NOT NULL,
    PRIMARY KEY(batch_id,subject_id,account)
);

CREATE TABLE ledger_plan_versions (
    batch_id TEXT NOT NULL REFERENCES ledger_cutovers(batch_id),
    plan_id TEXT NOT NULL,
    old_revision BIGINT NOT NULL,
    new_revision BIGINT NOT NULL,
    PRIMARY KEY(batch_id,plan_id,old_revision),
    UNIQUE(plan_id,new_revision)
);

CREATE TABLE ledger_retail_versions (
    batch_id TEXT NOT NULL REFERENCES ledger_cutovers(batch_id),
    model_id TEXT NOT NULL,
    source_revision BIGINT NOT NULL,
    target_revision BIGINT NOT NULL,
    original_model TEXT NOT NULL,
    usd_book TEXT NOT NULL,
    PRIMARY KEY(batch_id,model_id)
);

CREATE TABLE ledger_allowance_versions (
    batch_id TEXT NOT NULL REFERENCES ledger_cutovers(batch_id),
    kind TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    old_limit BIGINT,
    old_used BIGINT NOT NULL,
    new_limit BIGINT,
    new_used BIGINT NOT NULL,
    PRIMARY KEY(batch_id,kind,subject_id)
);
