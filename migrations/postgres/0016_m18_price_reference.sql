CREATE TABLE price_reference_sources (
    id TEXT PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    lease_token TEXT NOT NULL DEFAULT '',
    lease_until BIGINT NOT NULL DEFAULT 0,
    next_check BIGINT NOT NULL DEFAULT 0,
    last_check BIGINT NOT NULL DEFAULT 0,
    last_success BIGINT NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    etag TEXT NOT NULL DEFAULT '',
    last_modified TEXT NOT NULL DEFAULT '',
    parser_version INTEGER NOT NULL DEFAULT 0,
    latest_id TEXT,
    previous_id TEXT
);

CREATE TABLE price_reference_versions (
    id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL REFERENCES price_reference_sources(id),
    digest TEXT NOT NULL,
    source_digest TEXT NOT NULL,
    parser_version INTEGER NOT NULL,
    observed_at BIGINT NOT NULL,
    entry_count INTEGER NOT NULL CHECK (entry_count > 0),
    rows_json TEXT NOT NULL,
    previous_id TEXT REFERENCES price_reference_versions(id),
    UNIQUE (source_id, parser_version, digest)
);

ALTER TABLE price_reference_sources ADD FOREIGN KEY (latest_id) REFERENCES price_reference_versions(id);
ALTER TABLE price_reference_sources ADD FOREIGN KEY (previous_id) REFERENCES price_reference_versions(id);
CREATE INDEX idx_price_reference_versions_source ON price_reference_versions(source_id, observed_at DESC, id DESC);

CREATE TABLE price_reference_reviews (
    version_id TEXT PRIMARY KEY REFERENCES price_reference_versions(id),
    actor_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    reviewed_at BIGINT NOT NULL
);

INSERT INTO price_reference_sources (id) VALUES ('openai-standard'), ('litellm-discovery');
