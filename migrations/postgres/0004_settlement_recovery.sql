-- Preserve exact final usage for retry if settlement cannot commit.
ALTER TABLE holds ADD COLUMN pending_usage_json TEXT;
CREATE INDEX idx_pending_settlement ON holds(updated_at, request_id)
    WHERE status = 'held' AND pending_usage_json IS NOT NULL;
