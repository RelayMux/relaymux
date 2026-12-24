ALTER TABLE model_routes ADD COLUMN monthly_contract_id TEXT NOT NULL DEFAULT '';

CREATE TABLE monthly_contract_periods (
    id TEXT PRIMARY KEY,
    provider_id TEXT NOT NULL,
    contract_id TEXT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    starts_at BIGINT NOT NULL,
    ends_at BIGINT NOT NULL DEFAULT 0,
    currency TEXT NOT NULL CHECK (currency IN ('CNY','USD')),
    amount_micro BIGINT NOT NULL CHECK (amount_micro > 0),
    accounting_currency TEXT NOT NULL CHECK (accounting_currency IN ('CNY','USD')),
    accounting_micro BIGINT NOT NULL CHECK (accounting_micro > 0),
    rate_ppm BIGINT NOT NULL,
    rate_source TEXT NOT NULL,
    fx_id TEXT NOT NULL,
    ledger_generation BIGINT NOT NULL,
    CHECK (ends_at = 0 OR ends_at >= starts_at),
    UNIQUE (provider_id, contract_id, revision)
);

CREATE UNIQUE INDEX idx_monthly_contract_active
    ON monthly_contract_periods(provider_id, contract_id) WHERE ends_at = 0;

CREATE TABLE monthly_contract_routes (
    route_id TEXT PRIMARY KEY REFERENCES model_routes(id) ON DELETE CASCADE,
    period_id TEXT NOT NULL REFERENCES monthly_contract_periods(id)
);
CREATE INDEX idx_monthly_contract_routes_period ON monthly_contract_routes(period_id);
