-- M2 commerce. All monetary values are integer micro-units.
-- An unconfigured installation carries no implicit currency, even on an M1 upgrade.
CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value_json TEXT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    updated_by TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE admin_audit_logs (
    id TEXT PRIMARY KEY,
    actor_user_id TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL,
    detail_json TEXT NOT NULL,
    ip TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_audit_recent ON admin_audit_logs(created_at DESC, id DESC);

CREATE TABLE fx_rates (
    id TEXT PRIMARY KEY,
    pair TEXT NOT NULL CHECK (pair = 'USD/CNY'),
    rate_ppm BIGINT NOT NULL CHECK (rate_ppm BETWEEN 4000000 AND 10000000),
    source TEXT NOT NULL,
    quoted_at TIMESTAMPTZ NOT NULL,
    fetched_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX idx_fx_latest ON fx_rates(pair, quoted_at DESC, fetched_at DESC, id DESC);

CREATE TABLE subscription_plans (
    id TEXT NOT NULL,
    revision BIGINT NOT NULL CHECK (revision > 0),
    name TEXT NOT NULL,
    price_micro BIGINT NOT NULL CHECK (price_micro >= 0),
    duration_days BIGINT NOT NULL CHECK (duration_days > 0),
    quota_5h_micro BIGINT CHECK (quota_5h_micro > 0),
    quota_7d_micro BIGINT CHECK (quota_7d_micro > 0),
    model_scope_json TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order BIGINT NOT NULL DEFAULT 100,
    PRIMARY KEY (id, revision),
    CHECK (quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL)
);

CREATE TABLE user_subscriptions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    plan_id TEXT NOT NULL,
    plan_revision BIGINT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active','expired','cancelled','scheduled')),
    starts_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL CHECK (expires_at > starts_at),
    source TEXT NOT NULL CHECK (source IN ('admin','redeem','payment')),
    source_ref TEXT NOT NULL,
    wallet_opt_in BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (source, source_ref),
    FOREIGN KEY (plan_id, plan_revision) REFERENCES subscription_plans(id, revision)
);
CREATE UNIQUE INDEX idx_active_subscription ON user_subscriptions(user_id) WHERE status = 'active';

CREATE TABLE subscription_window_usage (
    id TEXT PRIMARY KEY,
    user_subscription_id TEXT NOT NULL REFERENCES user_subscriptions(id),
    window_kind TEXT NOT NULL CHECK (window_kind IN ('5h','7d')),
    window_start TIMESTAMPTZ NOT NULL,
    used_micro BIGINT NOT NULL DEFAULT 0 CHECK (used_micro >= 0),
    held_micro BIGINT NOT NULL DEFAULT 0 CHECK (held_micro >= 0),
    UNIQUE (user_subscription_id, window_kind, window_start)
);

CREATE TABLE redeem_batches (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('wallet','plan')),
    amount_micro BIGINT,
    plan_id TEXT,
    plan_revision BIGINT,
    code_count BIGINT NOT NULL CHECK (code_count > 0),
    code_expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (plan_id, plan_revision) REFERENCES subscription_plans(id, revision),
    CHECK ((kind = 'wallet' AND amount_micro IS NOT NULL AND amount_micro > 0 AND plan_id IS NULL AND plan_revision IS NULL)
        OR (kind = 'plan' AND amount_micro IS NULL AND plan_id IS NOT NULL AND plan_revision IS NOT NULL))
);
CREATE TABLE redeem_codes (
    code_hash TEXT PRIMARY KEY,
    batch_id TEXT NOT NULL REFERENCES redeem_batches(id),
    code_hint TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('unused','redeemed','revoked')),
    redeemed_by TEXT REFERENCES users(id),
    redeemed_at TIMESTAMPTZ
);
CREATE INDEX idx_redeem_batch ON redeem_codes(batch_id, status);

CREATE TABLE payment_orders (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users(id),
    kind TEXT NOT NULL CHECK (kind IN ('topup','plan')),
    plan_id TEXT,
    plan_revision BIGINT,
    amount_micro BIGINT NOT NULL CHECK (amount_micro > 0),
    currency TEXT NOT NULL CHECK (currency IN ('USD','CNY')),
    status TEXT NOT NULL CHECK (status IN ('pending','paid','failed','expired','amount_mismatch')),
    provider_ref TEXT UNIQUE,
    checkout_url TEXT,
    created_at TIMESTAMPTZ NOT NULL,
    paid_at TIMESTAMPTZ,
    FOREIGN KEY (plan_id, plan_revision) REFERENCES subscription_plans(id, revision),
    CHECK ((kind = 'topup' AND plan_id IS NULL AND plan_revision IS NULL)
        OR (kind = 'plan' AND plan_id IS NOT NULL AND plan_revision IS NOT NULL))
);
CREATE INDEX idx_orders_user ON payment_orders(user_id, created_at DESC);
CREATE TABLE payment_webhook_events (
    event_id TEXT PRIMARY KEY,
    order_id TEXT NOT NULL REFERENCES payment_orders(id),
    payload_sha256 TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL
);

ALTER TABLE api_keys ADD COLUMN budget_micro BIGINT CHECK (budget_micro >= 0);
ALTER TABLE api_keys ADD COLUMN held_micro BIGINT NOT NULL DEFAULT 0 CHECK (held_micro >= 0);
ALTER TABLE api_keys ADD COLUMN spent_micro BIGINT NOT NULL DEFAULT 0 CHECK (spent_micro >= 0);
ALTER TABLE providers ADD COLUMN pricing_sync_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE models ADD COLUMN retail_revision BIGINT NOT NULL DEFAULT 1;
ALTER TABLE model_routes ADD COLUMN cost_revision BIGINT NOT NULL DEFAULT 1;

ALTER TABLE holds ADD COLUMN funding_source TEXT NOT NULL DEFAULT 'wallet' CHECK (funding_source IN ('wallet','subscription'));
ALTER TABLE holds ADD COLUMN retail_revision BIGINT;
ALTER TABLE holds ADD COLUMN retail_snapshot_json TEXT;
ALTER TABLE holds ADD COLUMN user_subscription_id TEXT REFERENCES user_subscriptions(id);
ALTER TABLE holds ADD COLUMN window_5h_id TEXT REFERENCES subscription_window_usage(id);
ALTER TABLE holds ADD COLUMN window_7d_id TEXT REFERENCES subscription_window_usage(id);

ALTER TABLE usage_records ADD COLUMN funding_source TEXT NOT NULL DEFAULT 'wallet' CHECK (funding_source IN ('wallet','subscription'));
ALTER TABLE usage_records ADD COLUMN line_items_json TEXT;
ALTER TABLE usage_records ADD COLUMN estimated_fields_json TEXT;
ALTER TABLE usage_records ADD COLUMN wallet_debit_micro BIGINT CHECK (wallet_debit_micro >= 0);
ALTER TABLE usage_records ADD COLUMN debt_micro BIGINT CHECK (debt_micro >= 0);
ALTER TABLE usage_records ADD COLUMN allowance_micro BIGINT CHECK (allowance_micro >= 0);

-- Failover may incur multiple purchase costs for a single customer settlement.
CREATE TABLE supplier_attempts (
    request_id TEXT NOT NULL REFERENCES holds(request_id),
    attempt BIGINT NOT NULL CHECK (attempt > 0),
    route_id TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    cost_revision BIGINT NOT NULL,
    cost_snapshot_json TEXT NOT NULL,
    currency TEXT CHECK (currency IN ('USD','CNY')),
    original_micro BIGINT CHECK (original_micro >= 0),
    fx_id TEXT REFERENCES fx_rates(id),
    rate_ppm BIGINT CHECK (rate_ppm > 0),
    cost_micro BIGINT CHECK (cost_micro >= 0),
    status TEXT NOT NULL CHECK (status IN ('pending','unknown','settled')),
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (request_id, attempt),
    CHECK (status <> 'settled' OR (cost_micro IS NOT NULL AND original_micro IS NOT NULL AND currency IS NOT NULL))
);
CREATE INDEX idx_supplier_attempts ON supplier_attempts(provider_id, created_at DESC);
