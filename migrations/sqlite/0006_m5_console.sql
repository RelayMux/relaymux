-- M5 console: announcements plus read-path indexes for admin operations.

CREATE TABLE IF NOT EXISTS announcements (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    level TEXT NOT NULL DEFAULT 'info' CHECK (level IN ('info', 'warning', 'critical')),
    pinned INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    starts_at TEXT NULL,
    ends_at TEXT NULL,
    created_by TEXT NOT NULL DEFAULT 'admin',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_usage_created_model ON usage_records(created_at DESC, model_id);
CREATE INDEX IF NOT EXISTS idx_usage_provider_created ON usage_records(provider_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_status_created ON payment_orders(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_subs_status_expires ON user_subscriptions(status, expires_at DESC);
