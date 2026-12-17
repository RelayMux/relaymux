-- M5 console: announcements plus read-path indexes for admin operations.

CREATE TABLE IF NOT EXISTS announcements (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL,
    body TEXT NOT NULL,
    level TEXT NOT NULL DEFAULT 'info' CHECK (level IN ('info', 'warning', 'critical')),
    pinned BOOLEAN NOT NULL DEFAULT FALSE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    starts_at TIMESTAMPTZ NULL,
    ends_at TIMESTAMPTZ NULL,
    created_by TEXT NOT NULL DEFAULT 'admin',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_usage_created_model ON usage_records(created_at DESC, model_id);
CREATE INDEX IF NOT EXISTS idx_usage_provider_created ON usage_records(provider_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_status_created ON payment_orders(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_subs_status_expires ON user_subscriptions(status, expires_at DESC);
