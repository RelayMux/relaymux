CREATE TABLE ledger_maintenance (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    mode TEXT NOT NULL CHECK (mode IN ('normal', 'draining', 'frozen', 'verifying')),
    batch_id TEXT NOT NULL DEFAULT '',
    generation BIGINT NOT NULL DEFAULT 1,
    CHECK (generation > 0),
    CHECK ((mode = 'normal' AND batch_id = '') OR (mode <> 'normal' AND batch_id <> ''))
);
INSERT INTO ledger_maintenance (id, mode) VALUES (1, 'normal');

CREATE TRIGGER ledger_gate_users_insert BEFORE INSERT ON users
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_users_update BEFORE UPDATE ON users
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_users_delete BEFORE DELETE ON users
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_api_keys_insert BEFORE INSERT ON api_keys
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_api_keys_update BEFORE UPDATE ON api_keys
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_api_keys_delete BEFORE DELETE ON api_keys
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_holds_insert BEFORE INSERT ON holds
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_holds_update BEFORE UPDATE ON holds
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_holds_delete BEFORE DELETE ON holds
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_ledger_entries_insert BEFORE INSERT ON ledger_entries
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_ledger_entries_update BEFORE UPDATE ON ledger_entries
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_ledger_entries_delete BEFORE DELETE ON ledger_entries
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_debts_insert BEFORE INSERT ON user_debts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_debts_update BEFORE UPDATE ON user_debts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_debts_delete BEFORE DELETE ON user_debts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_usage_records_insert BEFORE INSERT ON usage_records
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_usage_records_update BEFORE UPDATE ON usage_records
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_usage_records_delete BEFORE DELETE ON usage_records
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_supplier_attempts_insert BEFORE INSERT ON supplier_attempts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_supplier_attempts_update BEFORE UPDATE ON supplier_attempts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_supplier_attempts_delete BEFORE DELETE ON supplier_attempts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_insert BEFORE INSERT ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_update BEFORE UPDATE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_plans_delete BEFORE DELETE ON subscription_plans
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_subscriptions_insert BEFORE INSERT ON user_subscriptions
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_subscriptions_update BEFORE UPDATE ON user_subscriptions
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_user_subscriptions_delete BEFORE DELETE ON user_subscriptions
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_insert BEFORE INSERT ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_update BEFORE UPDATE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_subscription_window_usage_delete BEFORE DELETE ON subscription_window_usage
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_batches_insert BEFORE INSERT ON redeem_batches
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_batches_update BEFORE UPDATE ON redeem_batches
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_batches_delete BEFORE DELETE ON redeem_batches
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_codes_insert BEFORE INSERT ON redeem_codes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_codes_update BEFORE UPDATE ON redeem_codes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_redeem_codes_delete BEFORE DELETE ON redeem_codes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_orders_insert BEFORE INSERT ON payment_orders
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_orders_update BEFORE UPDATE ON payment_orders
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_orders_delete BEFORE DELETE ON payment_orders
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_webhook_events_insert BEFORE INSERT ON payment_webhook_events
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_webhook_events_update BEFORE UPDATE ON payment_webhook_events
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_webhook_events_delete BEFORE DELETE ON payment_webhook_events
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_order_settlement_quotes_insert BEFORE INSERT ON payment_order_settlement_quotes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_order_settlement_quotes_update BEFORE UPDATE ON payment_order_settlement_quotes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_order_settlement_quotes_delete BEFORE DELETE ON payment_order_settlement_quotes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_settlement_facts_insert BEFORE INSERT ON payment_settlement_facts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_settlement_facts_update BEFORE UPDATE ON payment_settlement_facts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_payment_settlement_facts_delete BEFORE DELETE ON payment_settlement_facts
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_models_insert BEFORE INSERT ON models
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_models_update BEFORE UPDATE ON models
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_models_delete BEFORE DELETE ON models
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_model_routes_insert BEFORE INSERT ON model_routes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_model_routes_update BEFORE UPDATE ON model_routes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_model_routes_delete BEFORE DELETE ON model_routes
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_settings_insert BEFORE INSERT ON settings
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_settings_update BEFORE UPDATE ON settings
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_settings_delete BEFORE DELETE ON settings
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_async_tasks_insert BEFORE INSERT ON async_tasks
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('draining', 'frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_async_tasks_update BEFORE UPDATE ON async_tasks
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
CREATE TRIGGER ledger_gate_async_tasks_delete BEFORE DELETE ON async_tasks
    WHEN (SELECT mode FROM ledger_maintenance WHERE id = 1) IN ('frozen', 'verifying')
    BEGIN SELECT RAISE(ABORT, 'ledger maintenance read only'); END;
