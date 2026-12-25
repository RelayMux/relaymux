package store

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestUsageRecordByRequestID(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		exerciseUsageRecordByRequestID(t, upgradeCommerce(t, DriverSQLite, ":memory:"))
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			exerciseUsageRecordByRequestID(t, upgradeCommerce(t, DriverPostgres, dsn))
		})
	}
}

func exerciseUsageRecordByRequestID(t *testing.T, st *Store) {
	t.Helper()
	ctx := t.Context()
	const exactCharge int64 = 9_007_199_254_740_993
	const insert = `INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model, protocol, charge_micro,
		wallet_debit_micro, estimated_fields_json, line_items_json, ledger_generation, status_code, error_code
	) VALUES (?, ?, 'fixture-key', 'public-model', 'private-provider', 'private-route', 'private-model', 'openai_chat',
		?, ?, ?, ?, ?, ?, ?)`
	for _, row := range []struct {
		id, owner, code string
		amount, gen     int64
		status          int
	}{
		{"req_settled", "m1", "", exactCharge, 1, 200},
		{"req_released", "m1", "upstream_client_error", 0, 2, 400},
		{"req_other", "other-account", "", 1, 2, 200},
	} {
		if _, err := st.SQLDB().ExecContext(ctx, st.rebind(insert),
			row.id, row.owner, row.amount, row.amount, `["input_tokens"]`, `[{"amount_micro":1}]`, row.gen, row.status, row.code); err != nil {
			t.Fatal(err)
		}
	}
	list, err := st.ListUsageRecords(ctx, "m1", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list usage: %d %v", len(list), err)
	}
	for _, want := range list {
		got, err := st.GetUsageRecordByRequestID(ctx, "m1", want.RequestID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("lookup differs from history: %#v want %#v, %v", got, want, err)
		}
	}
	settled, err := st.GetUsageRecordByRequestID(ctx, "m1", "req_settled")
	if err != nil || settled.ChargeMicro != exactCharge || settled.WalletDebitMicro != exactCharge ||
		settled.LedgerGeneration != 1 || settled.Protocol != domain.ProtocolOpenAIChat || settled.CreatedAt.IsZero() {
		t.Fatalf("settled lookup: %+v %v", settled, err)
	}
	released, err := st.GetUsageRecordByRequestID(ctx, "m1", "req_released")
	if err != nil || released.ChargeMicro != 0 || released.WalletDebitMicro != 0 || released.LedgerGeneration != 2 ||
		released.StatusCode != 400 || released.ErrorCode != "upstream_client_error" {
		t.Fatalf("released lookup: %+v %v", released, err)
	}
	for _, test := range []struct{ user, request string }{
		{"m1", "req_unknown"}, {"m1", "req_other"}, {"m1", "REQ_SETTLED"}, {"m1", "req_settled "},
		{"other-account", "req_settled"}, {"m1", "' OR 1=1 --"}, {"m1", "req_\x00"}, {"m1", "req_\xff"},
	} {
		if row, err := st.GetUsageRecordByRequestID(ctx, test.user, test.request); !errors.Is(err, domain.ErrNotFound) || row.RequestID != "" {
			t.Fatalf("nonmatching record was visible: %#v %v", row, err)
		}
	}
}
