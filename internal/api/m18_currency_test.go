package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18LedgerCurrencyCompatibility(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		srv, st := openM1TestServer(t)
		exerciseLedgerCompatibility(t, srv, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			srv, st := openM18PostgresServer(t, dsn)
			exerciseLedgerCompatibility(t, srv, st)
		})
	}
}

func exerciseLedgerCompatibility(t *testing.T, srv *Server, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	cookies, csrf := loginAdminHelper(t, srv)
	actor := domain.Actor{UserID: "currency-fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10000,"completion_tokens":0}}`)
	}))
	t.Cleanup(up.Close)
	key := seedSingleRouteCustomer(t, srv, st, up.URL, "epoch-model", "private-epoch")
	user := mustUserIDForKey(t, srv, key)
	infer := func() string {
		t.Helper()
		return p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"epoch-model","messages":[{"role":"user","content":"hi"}]}`, 200).Header().Get("X-RelayMux-Request-Id")
	}
	oldID := infer()
	// The compatibility test seeds its two epochs in an isolated database.
	// D1 exercises the transactional conversion and its reconciliation.
	tx, err := st.SQLDB().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, sql := range []string{
		`INSERT INTO ledger_currency_epochs (generation,currency,opened_at) VALUES (1,'CNY',100)`,
		`INSERT INTO ledger_currency_epochs (generation,currency,opened_at,batch_id,rate_ppm,rate_source) VALUES (2,'USD',200,'fixture-cutover',7200000,'fixture')`,
		`UPDATE settings SET value_json='{"base_currency":"USD","revision":2}',revision=2 WHERE key='commerce'`,
		`UPDATE ledger_maintenance SET generation=2 WHERE id=1`,
	} {
		if _, err := tx.ExecContext(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Add(-49 * time.Hour)
	if _, err := st.RecordFX(ctx, actor, domain.FXQuote{RatePPM: 7_100_000, Source: "fixture-market", QuotedAt: at, FetchedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	newID := infer()
	read := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	legacy := read("/v1/usage")
	if legacy.Header().Get("X-RelayMux-Compatibility-Currency") != "CNY" || legacy.Header().Get("X-RelayMux-Migration-Batch") != "fixture-cutover" {
		t.Fatal("missing compatibility metadata")
	}
	var old struct {
		Balance int64                `json:"balance_micro"`
		Rows    []domain.UsageRecord `json:"records"`
	}
	err = json.Unmarshal(legacy.Body.Bytes(), &old)
	legacyByID := make(map[string]domain.UsageRecord, len(old.Rows))
	for _, row := range old.Rows {
		legacyByID[row.RequestID] = row
	}
	if err != nil || old.Balance != 71_856_000 || len(old.Rows) != 2 ||
		legacyByID[newID].ChargeMicro != 72_000 || legacyByID[oldID].ChargeMicro != 10_000 ||
		!strings.Contains(string(legacyByID[newID].LineItems), `"amount_micro":72000`) ||
		strings.Contains(legacy.Body.String(), "private-epoch") {
		t.Fatalf("CNY projection: %s (%v)", legacy.Body, err)
	}
	v2 := read("/v2/usage").Body.String()
	if !strings.Contains(v2, `"micro":"10000","currency":"CNY"`) || !strings.Contains(v2, `"micro":"10000","currency":"USD"`) || !strings.Contains(v2, `"micro":"9980000","currency":"USD"`) {
		t.Fatalf("original currencies: %s", v2)
	}
	for _, record := range []struct{ id, generation, currency string }{{oldID, "1", "CNY"}, {newID, "2", "USD"}} {
		detail := usageV2GET(t, srv, "/v2/usage/"+record.id, key, 200)
		filtered := usageV2GET(t, srv, "/v2/usage?limit=1&request_id="+record.id, key, 200)
		rows := filtered["records"].([]any)
		if detail["generation"] != record.generation || detail["request_id"] != record.id ||
			!reflect.DeepEqual(detail["charge"], map[string]any{"micro": "10000", "currency": record.currency}) ||
			!reflect.DeepEqual(detail["wallet_debit"], map[string]any{"micro": "10000", "currency": record.currency}) ||
			len(rows) != 1 || !reflect.DeepEqual(rows[0], detail) || filtered["generation"] != "2" ||
			!reflect.DeepEqual(filtered["balance"], map[string]any{"micro": "9980000", "currency": "USD"}) {
			t.Fatalf("request %s lost its historical currency or envelope balance: %#v %#v", record.id, detail, filtered)
		}
	}
	portal, summary, _, err := st.ListPortalUsage(ctx, user, domain.PortalUsageFilter{})
	portalCurrencies := make(map[string]domain.Currency, len(portal))
	for _, row := range portal {
		portalCurrencies[row.RequestID] = row.AccountingCurrency
	}
	if err != nil || summary.ChargeMicro != 10000 || len(portal) != 2 ||
		portalCurrencies[newID] != domain.USD || portalCurrencies[oldID] != domain.CNY {
		t.Fatalf("portal: %+v %+v %v", portal, summary, err)
	}
	admin, adminSummary, _, err := st.ListAdminUsage(ctx, domain.UsageFilter{UserID: user})
	adminCurrencies := make(map[string]domain.Currency, len(admin))
	for _, row := range admin {
		adminCurrencies[row.RequestID] = row.AccountingCurrency
	}
	if err != nil || adminSummary.ChargeMicro != 10000 || len(admin) != 2 ||
		adminCurrencies[newID] != domain.USD || adminCurrencies[oldID] != domain.CNY {
		t.Fatalf("admin: %+v %+v %v", admin, adminSummary, err)
	}
	report := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/admin/analytics/margin?days=30", nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	srv.ServeHTTP(report, req)
	var margin domain.MarginAnalytics
	if err := json.Unmarshal(report.Body.Bytes(), &margin); err != nil || report.Code != 200 || len(margin.ByCurrency) != 2 || margin.ByCurrency[0].Currency != domain.CNY || margin.ByCurrency[1].Currency != domain.USD || margin.ByCurrency[0].Revenue != 10000 || margin.ByCurrency[1].Revenue != 10000 || margin.GrossRevenueMicro != 10000 {
		t.Fatalf("margin report: %s %v", report.Body, err)
	}
	journal := read("/v2/ledger").Body.String()
	if !strings.Contains(journal, `"generation":"1"`) || !strings.Contains(journal, `"generation":"2"`) || !strings.Contains(journal, `"currency":"CNY"`) || !strings.Contains(journal, `"currency":"USD"`) {
		t.Fatal(journal)
	}
	if display := read("/api/v1/public/display-currency").Body.String(); !strings.Contains(display, `"stale":true`) || !strings.Contains(display, `"rate_ppm":"7100000"`) {
		t.Fatal(display)
	}
	for _, tc := range []struct {
		generation, currency string
		status               int
	}{{"", "", 409}, {"1", "CNY", 409}, {"2", "CNY", 409}, {"2", "USD", 200}} {
		r := httptest.NewRequest("POST", "/api/v1/admin/users/"+user+"/adjust", strings.NewReader(`{"delta_micro":123,"idempotency_key":"adjust-fixture"}`))
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("X-RelayMux-Ledger-Generation", tc.generation)
		r.Header.Set("X-RelayMux-Ledger-Currency", tc.currency)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("adjustment %s %s: %d %s", tc.generation, tc.currency, w.Code, w.Body)
		}
	}
	if wallet, err := st.GetUserByID(ctx, user); err != nil || wallet.BalanceMicro != 9_980_123 {
		t.Fatalf("wrong generation adjustment: %d %v", wallet.BalanceMicro, err)
	}
}
