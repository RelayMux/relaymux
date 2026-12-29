package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

var ledgerManifestQueries = []string{
	"SELECT request_id,model_id,hold_micro,settled_micro,quota_unit,hold_units,settled_units,status,retail_snapshot_json,ledger_generation FROM holds ORDER BY request_id",
	"SELECT request_id,attempt,route_id,original_micro,cost_micro,currency,status,ledger_generation FROM supplier_attempts ORDER BY request_id,attempt",
	"SELECT event_id,order_id,payload_sha256 FROM payment_webhook_events ORDER BY event_id",
	"SELECT id,status FROM async_tasks ORDER BY id",
	"SELECT * FROM active_reference_price_plans ORDER BY model_id",
	"SELECT id,version,balance_micro,held_micro FROM users ORDER BY id",
	"SELECT user_id,debt_micro FROM user_debts ORDER BY user_id",
	"SELECT id,user_id,budget_micro,spent_micro,held_micro,status,expires_at FROM api_keys ORDER BY id",
	"SELECT id,revision,price_micro,duration_days,quota_unit,quota_total,quota_5h_micro,quota_7d_micro,stacking_mode,model_scope_json,model_weights_json,output_token_weight,enabled FROM subscription_plans ORDER BY id,revision",
	"SELECT id,user_id,plan_id,plan_revision,status,starts_at,expires_at,wallet_opt_in FROM user_subscriptions ORDER BY id",
	"SELECT id,user_subscription_id,window_kind,window_start,used_micro,held_micro FROM subscription_window_usage ORDER BY id",
	"SELECT id,kind,amount_micro,plan_id,plan_revision,code_expires_at,ledger_generation FROM redeem_batches ORDER BY id",
	"SELECT code_hash,batch_id,status FROM redeem_codes ORDER BY code_hash",
	"SELECT id,user_id,kind,amount_micro,currency,status,plan_id,plan_revision FROM payment_orders ORDER BY id",
	"SELECT * FROM payment_order_settlement_quotes ORDER BY order_id",
	"SELECT * FROM payment_settlement_facts ORDER BY order_id",
	"SELECT id,user_id,event_type,delta_micro,balance_after_micro,ledger_generation,idempotency_key FROM ledger_entries ORDER BY id",
	"SELECT request_id,user_id,charge_micro,ledger_generation,allowance_micro,wallet_debit_micro,debt_micro FROM usage_records ORDER BY request_id",
	"SELECT id,billing_mode,retail_revision,input_micro_per_1m,output_micro_per_1m,cache_read_micro_per_1m,cache_write_micro_per_1m,fixed_micro,min_hold_micro,retail_spec_json FROM models ORDER BY id",
	"SELECT id,provider_id,model_id,cost_revision,cost_spec_json,monthly_contract_id,enabled FROM model_routes ORDER BY id",
	"SELECT * FROM monthly_contract_periods ORDER BY id",
	"SELECT * FROM monthly_contract_routes ORDER BY route_id",
	"SELECT * FROM ledger_currency_epochs ORDER BY generation",
	"SELECT * FROM ledger_conversion_receipts ORDER BY batch_id,account,subject_id",
	"SELECT * FROM ledger_allowance_versions ORDER BY batch_id,kind,subject_id",
	"SELECT * FROM ledger_plan_versions ORDER BY batch_id,plan_id,old_revision",
	"SELECT * FROM ledger_retail_versions ORDER BY batch_id,model_id",
	"SELECT * FROM migrated_payments ORDER BY order_id",
	"SELECT * FROM migrated_redemptions ORDER BY batch_id",
	"SELECT value_json,revision FROM settings WHERE key='commerce'",
}

func ledgerManifest(ctx context.Context, db sqlQueryer, enc *json.Encoder) error {
	for _, query := range ledgerManifestQueries {
		if err := enc.Encode(query); err != nil {
			return err
		}
		if err := encodeLedgerRows(ctx, db, query, enc); err != nil {
			return fmt.Errorf("ledger manifest %s: %w", query, err)
		}
	}
	return nil
}

func encodeLedgerRows(ctx context.Context, db sqlQueryer, query string, enc *json.Encoder) error {
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	values := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		if err := enc.Encode(values); err != nil {
			return err
		}
	}
	return rows.Err()
}

func targetLedgerDigest(ctx context.Context, db sqlQueryer) (string, error) {
	hash := sha256.New()
	if err := ledgerManifest(ctx, db, json.NewEncoder(hash)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
