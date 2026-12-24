CREATE TABLE reference_contract_versions (
    provider_id TEXT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    revision BIGINT NOT NULL CHECK (revision > 0),
    effective_at BIGINT NOT NULL,
    contract_json TEXT NOT NULL,
    PRIMARY KEY (provider_id, revision)
);
