CREATE TABLE ledger_maintenance (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    mode TEXT NOT NULL CHECK (mode IN ('normal', 'draining', 'frozen', 'verifying')),
    batch_id TEXT NOT NULL DEFAULT '',
    generation BIGINT NOT NULL DEFAULT 1,
    CHECK (generation > 0),
    CHECK ((mode = 'normal' AND batch_id = '') OR (mode <> 'normal' AND batch_id <> ''))
);
INSERT INTO ledger_maintenance (id, mode) VALUES (1, 'normal');

CREATE FUNCTION guard_ledger_maintenance() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE current_mode TEXT;
BEGIN
    SELECT mode INTO current_mode FROM ledger_maintenance WHERE id = 1 FOR SHARE;
    IF current_mode IS NULL OR current_mode IN ('frozen', 'verifying') OR
       (current_mode = 'draining' AND TG_OP = 'INSERT' AND TG_ARGV[0] = 'drain_insert') THEN
        RAISE EXCEPTION 'ledger maintenance read only' USING ERRCODE = '55000';
    END IF;
    RETURN NULL;
END;
$$;

CREATE TRIGGER ledger_gate_users BEFORE INSERT OR UPDATE OR DELETE ON users
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_api_keys BEFORE INSERT OR UPDATE OR DELETE ON api_keys
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_holds BEFORE INSERT OR UPDATE OR DELETE ON holds
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_ledger_entries BEFORE INSERT OR UPDATE OR DELETE ON ledger_entries
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_user_debts BEFORE INSERT OR UPDATE OR DELETE ON user_debts
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_usage_records BEFORE INSERT OR UPDATE OR DELETE ON usage_records
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_supplier_attempts BEFORE INSERT OR UPDATE OR DELETE ON supplier_attempts
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_subscription_plans BEFORE INSERT OR UPDATE OR DELETE ON subscription_plans
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_user_subscriptions BEFORE INSERT OR UPDATE OR DELETE ON user_subscriptions
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_subscription_window_usage BEFORE INSERT OR UPDATE OR DELETE ON subscription_window_usage
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_redeem_batches BEFORE INSERT OR UPDATE OR DELETE ON redeem_batches
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_redeem_codes BEFORE INSERT OR UPDATE OR DELETE ON redeem_codes
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_payment_orders BEFORE INSERT OR UPDATE OR DELETE ON payment_orders
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_payment_webhook_events BEFORE INSERT OR UPDATE OR DELETE ON payment_webhook_events
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
CREATE TRIGGER ledger_gate_payment_order_settlement_quotes BEFORE INSERT OR UPDATE OR DELETE ON payment_order_settlement_quotes
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_payment_settlement_facts BEFORE INSERT OR UPDATE OR DELETE ON payment_settlement_facts
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_models BEFORE INSERT OR UPDATE OR DELETE ON models
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_model_routes BEFORE INSERT OR UPDATE OR DELETE ON model_routes
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_settings BEFORE INSERT OR UPDATE OR DELETE ON settings
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('freeze');
CREATE TRIGGER ledger_gate_async_tasks BEFORE INSERT OR UPDATE OR DELETE ON async_tasks
    FOR EACH STATEMENT EXECUTE FUNCTION guard_ledger_maintenance('drain_insert');
