CREATE TABLE payment_checkout_quotes (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    payload TEXT NOT NULL,
    expires_at BIGINT NOT NULL
);
CREATE INDEX payment_checkout_expiry ON payment_checkout_quotes(expires_at);

ALTER TABLE redeem_batches ADD COLUMN ledger_generation BIGINT NOT NULL DEFAULT 1;

CREATE TABLE migrated_redemptions (
    batch_id TEXT PRIMARY KEY REFERENCES redeem_batches(id),
    ledger_generation BIGINT NOT NULL,
    amount_micro BIGINT,
    plan_revision BIGINT,
    CHECK ((amount_micro > 0 AND plan_revision IS NULL) OR
        (amount_micro IS NULL AND plan_revision > 0))
);

CREATE TABLE migrated_payments (
    order_id TEXT PRIMARY KEY REFERENCES payment_orders(id),
    ledger_generation BIGINT NOT NULL,
    amount_micro BIGINT NOT NULL CHECK (amount_micro > 0),
    plan_revision BIGINT
);
