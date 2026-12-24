CREATE TABLE payment_order_settlement_quotes (
    order_id TEXT PRIMARY KEY REFERENCES payment_orders(id),
    ledger_generation BIGINT NOT NULL CHECK (ledger_generation > 0),
    currency TEXT NOT NULL CHECK (currency IN ('USD', 'CNY')),
    amount_micro BIGINT NOT NULL CHECK (amount_micro > 0),
    rate_ppm BIGINT NOT NULL DEFAULT 0,
    rate_source TEXT NOT NULL DEFAULT '',
    expires_at BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE payment_settlement_facts (
    order_id TEXT PRIMARY KEY REFERENCES payment_orders(id),
    ledger_generation BIGINT NOT NULL CHECK (ledger_generation >= 0),
    currency TEXT NOT NULL CHECK (currency IN ('USD', 'CNY')),
    amount_micro BIGINT NOT NULL CHECK (amount_micro > 0),
    debt_repaid_micro BIGINT NOT NULL DEFAULT 0 CHECK (debt_repaid_micro >= 0),
    wallet_credit_micro BIGINT NOT NULL DEFAULT 0 CHECK (wallet_credit_micro >= 0)
);
