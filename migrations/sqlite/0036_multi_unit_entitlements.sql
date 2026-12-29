-- relaymux:sqlite_fk_off
-- Multi-unit entitlements (money | tokens | requests), full-cycle quota_total,
-- parallel stacking mode, and per-model deduction weights.

CREATE TABLE new_subscription_plans (
    id TEXT NOT NULL,
    revision INTEGER NOT NULL CHECK (revision > 0),
    name TEXT NOT NULL,
    price_micro INTEGER NOT NULL CHECK (price_micro >= 0),
    duration_days INTEGER NOT NULL CHECK (duration_days > 0),
    quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    quota_total INTEGER CHECK (quota_total > 0),
    quota_5h_micro INTEGER CHECK (quota_5h_micro > 0),
    quota_7d_micro INTEGER CHECK (quota_7d_micro > 0),
    stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel')),
    model_scope_json TEXT NOT NULL,
    model_weights_json TEXT NOT NULL DEFAULT '{}',
    output_token_weight INTEGER NOT NULL DEFAULT 1 CHECK (output_token_weight >= 1 AND output_token_weight <= 100),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
    sort_order INTEGER NOT NULL DEFAULT 100,
    PRIMARY KEY (id, revision),
    CHECK (quota_total IS NOT NULL OR quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL)
);

INSERT INTO new_subscription_plans (
    id, revision, name, price_micro, duration_days, quota_unit, quota_total,
    quota_5h_micro, quota_7d_micro, stacking_mode, model_scope_json,
    model_weights_json, output_token_weight, enabled, sort_order
)
SELECT id, revision, name, price_micro, duration_days, 'money', NULL,
       quota_5h_micro, quota_7d_micro, 'queue', model_scope_json,
       '{}', 1, enabled, sort_order
FROM subscription_plans;

DROP TABLE subscription_plans;
ALTER TABLE new_subscription_plans RENAME TO subscription_plans;

CREATE TRIGGER ledger_gate_subscription_plans_insert BEFORE INSERT ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_update BEFORE UPDATE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_delete BEFORE DELETE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;

CREATE TABLE new_subscription_window_usage (
    id TEXT PRIMARY KEY,
    user_subscription_id TEXT NOT NULL REFERENCES user_subscriptions(id),
    window_kind TEXT NOT NULL CHECK (window_kind IN ('total','5h','7d')),
    window_start TEXT NOT NULL,
    used_micro INTEGER NOT NULL DEFAULT 0 CHECK (used_micro >= 0),
    held_micro INTEGER NOT NULL DEFAULT 0 CHECK (held_micro >= 0),
    UNIQUE (user_subscription_id, window_kind, window_start)
);

INSERT INTO new_subscription_window_usage (id, user_subscription_id, window_kind, window_start, used_micro, held_micro)
SELECT id, user_subscription_id, window_kind, window_start, used_micro, held_micro
FROM subscription_window_usage;

DROP TABLE subscription_window_usage;
ALTER TABLE new_subscription_window_usage RENAME TO subscription_window_usage;

CREATE TRIGGER ledger_gate_subscription_window_usage_insert BEFORE INSERT ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_update BEFORE UPDATE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_delete BEFORE DELETE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;

ALTER TABLE user_subscriptions ADD COLUMN stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel'));
DROP INDEX IF EXISTS idx_active_subscription;
CREATE UNIQUE INDEX idx_active_queue_subscription ON user_subscriptions(user_id) WHERE status = 'active' AND stacking_mode = 'queue';
CREATE INDEX IF NOT EXISTS idx_user_subs_active_lookup ON user_subscriptions(user_id, status, expires_at);

ALTER TABLE holds ADD COLUMN window_total_id TEXT REFERENCES subscription_window_usage(id);
ALTER TABLE holds ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests'));
ALTER TABLE holds ADD COLUMN hold_units INTEGER NOT NULL DEFAULT 0 CHECK (hold_units >= 0);
ALTER TABLE holds ADD COLUMN settled_units INTEGER NOT NULL DEFAULT 0 CHECK (settled_units >= 0);

UPDATE holds
SET hold_units = hold_micro, settled_units = settled_micro
WHERE funding_source = 'subscription' AND hold_units = 0 AND (hold_micro > 0 OR settled_micro > 0);
