package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestUsageV2Lookup(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		srv, st := openM1TestServer(t)
		exerciseUsageV2Lookup(t, srv, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			srv, st := openM18PostgresServer(t, dsn)
			exerciseUsageV2Lookup(t, srv, st)
		})
	}
}

func exerciseUsageV2Lookup(t *testing.T, srv *Server, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "usage-fixture"}, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/responses" {
			t.Errorf("unexpected upstream request %s: %v", r.URL.Path, err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if strings.Contains(string(body), "reject-fixture") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"request rejected"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: "+`{"type":"response.output_text.delta","delta":"partial"}`+"\n\n")
		_, _ = io.WriteString(w, "event: response.incomplete\ndata: "+`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":23,"output_tokens":11,"input_tokens_details":{"cached_tokens":5},"output_tokens_details":{"reasoning_tokens":3}}}}`+"\n\n")
	}))
	defer up.Close()
	const model = "usage-lookup"
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: model, Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, Enabled: true,
		BillingMode: domain.BillingPerToken, InputMicroPer1M: 1_000_000, OutputMicroPer1M: 1_000_000,
		CacheReadMicroPer1M: 1_000_000, MinHoldMicro: 100,
	}); err != nil {
		t.Fatal(err)
	}
	p0aProvider(t, st, domain.Provider{Name: "private-lookup-provider", ProtocolType: domain.ProtocolOpenAIResponses,
		BaseURL: up.URL}, model, "private-lookup-model", 10)
	owner, key := p0aUser(t, srv)
	_, siblingKey, err := srv.AuthService().CreateAPIKey(ctx, owner.ID, "second key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := srv.AuthService().CreateUser(ctx, "lookup-other@example.test", "LookupOther123!", domain.RoleUser, 10_000)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, err := srv.AuthService().CreateAPIKey(ctx, other.ID, "other key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	infer := func(text string, status int) *httptest.ResponseRecorder {
		t.Helper()
		body := fmt.Sprintf(`{"model":"usage-lookup","messages":[{"role":"user","content":%q}],"stream":true}`, text)
		return p0aCall(t, srv, key, "/v1/chat/completions", body, status)
	}
	stream := infer("truncated fixture", http.StatusOK)
	if !strings.Contains(stream.Body.String(), `"finish_reason":"length"`) ||
		strings.Contains(stream.Body.String(), "upstream_stream_error") {
		t.Fatalf("expected a normal truncated Chat stream: %s", stream.Body)
	}
	settledID := stream.Header().Get("X-RelayMux-Request-Id")
	if settledID == "" {
		t.Fatal("inference did not supply a request ID")
	}
	releasedID := infer("reject-fixture", http.StatusBadRequest).Header().Get("X-RelayMux-Request-Id")
	if releasedID == "" || releasedID == settledID {
		t.Fatalf("invalid released request ID: %q", releasedID)
	}

	for _, tc := range []struct {
		id, charge, errorCode                    string
		status, input, output, cached, reasoning int
	}{
		{settledID, "34", "", 200, 18, 8, 5, 3},
		{releasedID, "0", "upstream_client_error", 400, 0, 0, 0, 0},
	} {
		detail := usageV2GET(t, srv, "/v2/usage/"+url.PathEscape(tc.id), siblingKey, 200)
		envelope := usageV2GET(t, srv, "/v2/usage?limit=1&request_id="+url.QueryEscape(tc.id), key, 200)
		list := envelope["records"].([]any)
		if len(list) != 1 || !reflect.DeepEqual(detail, list[0]) {
			t.Fatalf("filtered envelope does not contain the exact detail: %#v", envelope)
		}
		for _, field := range []string{"balance", "held", "debt"} {
			if m, ok := envelope[field].(map[string]any); !ok || m["currency"] != "CNY" {
				t.Fatalf("missing envelope amount %s: %#v", field, envelope)
			}
		}
		if envelope["generation"] != "1" || detail["generation"] != "1" || detail["request_id"] != tc.id || detail["model"] != model ||
			detail["status_code"] != json.Number(fmt.Sprint(tc.status)) || detail["error_code"] != tc.errorCode ||
			detail["input_tokens"] != json.Number(fmt.Sprint(tc.input)) || detail["output_tokens"] != json.Number(fmt.Sprint(tc.output)) ||
			detail["cached_input_tokens"] != json.Number(fmt.Sprint(tc.cached)) || detail["cache_write_tokens"] != json.Number("0") ||
			detail["reasoning_tokens"] != json.Number(fmt.Sprint(tc.reasoning)) ||
			!reflect.DeepEqual(detail["charge"], map[string]any{"micro": tc.charge, "currency": "CNY"}) ||
			!reflect.DeepEqual(detail["wallet_debit"], map[string]any{"micro": tc.charge, "currency": "CNY"}) {
			t.Fatalf("incorrect usage projection: %#v", detail)
		}
	}
	if bal, err := srv.ledger.BalanceSummary(ctx, owner.ID); err != nil || bal.HeldMicro != 0 || bal.BalanceMicro != 10_000_000-34 {
		t.Fatalf("release did not restore the unused hold: %+v %v", bal, err)
	}

	bind := "?"
	if st.Driver() == store.DriverPostgres {
		bind = "$1"
	}
	if _, err := st.SQLDB().ExecContext(ctx, `INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id, provider_id, route_id, upstream_model, charge_micro, wallet_debit_micro
	) VALUES ('req_large_fixture', `+bind+`, 'fixture-key', 'usage-lookup', 'private-lookup-provider',
		'private-lookup-route', 'private-lookup-model', 9007199254740993, 9007199254740993)`, owner.ID); err != nil {
		t.Fatal(err)
	}
	large := usageV2GET(t, srv, "/v2/usage/req_large_fixture", key, 200)
	wantLarge := map[string]any{"micro": "9007199254740993", "currency": "CNY"}
	if !reflect.DeepEqual(large["charge"], wantLarge) || !reflect.DeepEqual(large["wallet_debit"], wantLarge) {
		t.Fatalf("amount lost precision: %#v", large)
	}

	for _, prefix := range []string{"/v2/usage/", "/v2/usage?request_id="} {
		unknown := usageV2GET(t, srv, prefix+"req_unknown", key, 404)
		foreign := usageV2GET(t, srv, prefix+settledID, otherKey, 404)
		invalidText := usageV2GET(t, srv, prefix+"req_%00", key, 404)
		for _, obj := range []map[string]any{unknown, foreign, invalidText} {
			e := obj["error"].(map[string]any)
			if e["code"] != "not_found" {
				t.Fatal(e)
			}
			delete(e, "request_id")
		}
		if !reflect.DeepEqual(unknown, foreign) || !reflect.DeepEqual(unknown, invalidText) {
			t.Fatalf("cross-account lookup differs from unknown ID: %#v / %#v", unknown, foreign)
		}
	}
	for _, path := range []string{
		"/v2/usage?request_id=", "/v2/usage/", "/v2/usage?request_id=%20",
		"/v2/usage?request_id=%ZZ", "/v2/usage?request_id=one&request_id=two",
	} {
		errBody := usageV2GET(t, srv, path, key, 400)
		if errBody["error"].(map[string]any)["code"] != "invalid_request" {
			t.Fatal(errBody)
		}
	}
}

func usageV2GET(t *testing.T, srv *Server, path, key string, status int) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-RelayMux-Request-Id") == "" {
		t.Fatalf("%s: status=%d headers=%v body=%s", path, w.Code, w.Header(), w.Body)
	}
	if strings.Contains(w.Body.String(), "private-lookup-") {
		t.Fatalf("internal identifier leaked in %s: %s", path, w.Body)
	}
	var body map[string]any
	dec := json.NewDecoder(w.Body)
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		t.Fatal(err)
	}
	walkJSONKeys(t, path, body, "$")
	return body
}

func TestUsageV2OpenAPIContract(t *testing.T) {
	srv, _ := openM1TestServer(t)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	var spec map[string]any
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	walkJSONKeys(t, "/openapi.json", spec, "$")
	schemas := spec["components"].(map[string]any)["schemas"].(map[string]any)
	money := schemas["UsageMoney"].(map[string]any)["properties"].(map[string]any)
	if money["micro"].(map[string]any)["type"] != "string" {
		t.Fatalf("micro amounts are not declared as strings: %#v", money)
	}
	paths := spec["paths"].(map[string]any)
	for path, want := range map[string]map[string]string{
		"/v2/usage":              {"limit": "query", "request_id": "query"},
		"/v2/usage/{request_id}": {"request_id": "path"},
	} {
		methods, ok := paths[path].(map[string]any)
		if !ok {
			t.Errorf("OpenAPI missing %s", path)
			continue
		}
		get := methods["get"].(map[string]any)
		params := get["parameters"].([]any)
		for _, raw := range params {
			p := raw.(map[string]any)
			name := p["name"].(string)
			if want[name] != p["in"] || (p["in"] == "path" && p["required"] != true) {
				t.Errorf("%s parameter %#v", path, p)
			}
			delete(want, name)
		}
		if len(want) != 0 {
			t.Errorf("%s missing parameters %v", path, want)
		}
		responses := get["responses"].(map[string]any)
		if responses["200"] == nil || responses["404"] == nil {
			t.Errorf("%s missing 200/404 responses", path)
		}
	}
	llms := httptest.NewRecorder()
	srv.ServeHTTP(llms, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	for _, path := range []string{"/v2/usage?request_id=", "/v2/usage/{request_id}"} {
		if llms.Code != 200 || !strings.Contains(llms.Body.String(), path) {
			t.Errorf("/llms.txt missing %s", path)
		}
	}
}
