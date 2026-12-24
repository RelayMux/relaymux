CREATE TABLE ledger_currency_epochs (
    generation BIGINT PRIMARY KEY CHECK (generation > 0),
    currency TEXT NOT NULL CHECK (currency IN ('CNY','USD')),
    batch_id TEXT NOT NULL DEFAULT '',
    rate_ppm BIGINT NOT NULL DEFAULT 0,
    rate_source TEXT NOT NULL DEFAULT '',
    opened_at BIGINT NOT NULL,
    CHECK ((generation = 1 AND rate_ppm = 0 AND batch_id = '') OR
        (generation > 1 AND currency = 'USD' AND rate_ppm BETWEEN 4000000 AND 10000000
            AND batch_id <> '' AND rate_source <> ''))
);

ALTER TABLE usage_records ADD COLUMN ledger_generation BIGINT NOT NULL DEFAULT 1 CHECK (ledger_generation > 0);
ALTER TABLE ledger_entries ADD COLUMN ledger_generation BIGINT NOT NULL DEFAULT 1 CHECK (ledger_generation > 0);
ALTER TABLE holds ADD COLUMN ledger_generation BIGINT NOT NULL DEFAULT 1 CHECK (ledger_generation > 0);
ALTER TABLE supplier_attempts ADD COLUMN ledger_generation BIGINT NOT NULL DEFAULT 1 CHECK (ledger_generation > 0);
