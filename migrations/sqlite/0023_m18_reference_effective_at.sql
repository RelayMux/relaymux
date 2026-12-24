ALTER TABLE price_reference_reviews ADD COLUMN effective_at BIGINT NOT NULL DEFAULT 0;
UPDATE price_reference_reviews SET effective_at = reviewed_at;
CREATE INDEX idx_price_reference_reviews_effective
    ON price_reference_reviews (effective_at DESC, reviewed_at DESC, version_id);
