-- Multi-unit entitlements (money | tokens | requests), full-cycle quota_total,
-- parallel stacking mode, and per-model deduction weights.

ALTER TABLE subscription_plans
    ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    ADD COLUMN quota_total BIGINT CHECK (quota_total > 0),
    ADD COLUMN stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel')),
    ADD COLUMN model_weights_json TEXT NOT NULL DEFAULT '{}',
    ADD COLUMN output_token_weight BIGINT NOT NULL DEFAULT 1 CHECK (output_token_weight >= 1 AND output_token_weight <= 100);

DO $$
DECLARE
    c RECORD;
BEGIN
    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'subscription_plans'::regclass AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%quota_5h_micro%'
          AND pg_get_constraintdef(oid) LIKE '%quota_7d_micro%'
          AND pg_get_constraintdef(oid) NOT LIKE '%quota_total%'
    LOOP
        EXECUTE format('ALTER TABLE subscription_plans DROP CONSTRAINT %I', c.conname);
    END LOOP;

    FOR c IN
        SELECT conname FROM pg_constraint
        WHERE conrelid = 'subscription_window_usage'::regclass AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%window_kind%'
    LOOP
        EXECUTE format('ALTER TABLE subscription_window_usage DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;

ALTER TABLE subscription_plans
    ADD CONSTRAINT subscription_plans_quota_nonempty_check
    CHECK (quota_total IS NOT NULL OR quota_5h_micro IS NOT NULL OR quota_7d_micro IS NOT NULL);

ALTER TABLE subscription_window_usage
    ADD CONSTRAINT subscription_window_usage_window_kind_check
    CHECK (window_kind IN ('total','5h','7d'));

ALTER TABLE user_subscriptions
    ADD COLUMN stacking_mode TEXT NOT NULL DEFAULT 'queue' CHECK (stacking_mode IN ('queue','parallel'));
DROP INDEX IF EXISTS idx_active_subscription;
CREATE UNIQUE INDEX idx_active_queue_subscription ON user_subscriptions(user_id) WHERE status = 'active' AND stacking_mode = 'queue';
CREATE INDEX IF NOT EXISTS idx_user_subs_active_lookup ON user_subscriptions(user_id, status, expires_at);

ALTER TABLE holds
    ADD COLUMN window_total_id TEXT REFERENCES subscription_window_usage(id),
    ADD COLUMN quota_unit TEXT NOT NULL DEFAULT 'money' CHECK (quota_unit IN ('money','tokens','requests')),
    ADD COLUMN hold_units BIGINT NOT NULL DEFAULT 0 CHECK (hold_units >= 0),
    ADD COLUMN settled_units BIGINT NOT NULL DEFAULT 0 CHECK (settled_units >= 0);

UPDATE holds
SET hold_units = hold_micro, settled_units = settled_micro
WHERE funding_source = 'subscription' AND hold_units = 0 AND (hold_micro > 0 OR settled_micro > 0);
