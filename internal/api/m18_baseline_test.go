package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
)

func TestM18CNYQuoteAndLegacyUsageBaseline(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "fixture"}, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	t.Cleanup(upstream.Close)
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "legacy-cny", "private-model")
	userID := mustUserIDForKey(t, srv, key)
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "legacy-usage", UserID: userID, ModelID: "legacy-cny", ChargeMicro: 72_000,
		CreatedAt: time.Now().UTC().AddDate(0, 0, -1), StatusCode: http.StatusOK,
	})
	res := p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"legacy-cny","messages":[{"role":"user","content":"hello"}]}`, http.StatusOK)
	id := res.Header().Get("X-RelayMux-Request-Id")
	raw, err := st.GetHoldRetailSnapshot(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var book pricing.Book
	if err := json.Unmarshal([]byte(raw), &book); err != nil || book.Version != 1 {
		t.Fatalf("retail snapshot %s: %v", raw, err)
	}
	quote, err := book.RetailQuote(pricing.TokenUsage(2, 1, 0, 0, 0))
	if err != nil || quote.Total != 3 {
		t.Fatalf("v1 retail quote %+v: %v", quote, err)
	}
	read := httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	read.Header.Set("Authorization", "Bearer "+key)
	usage := httptest.NewRecorder()
	srv.ServeHTTP(usage, read)
	var got struct {
		Balance int64                        `json:"balance_micro"`
		Records []map[string]json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(usage.Body.Bytes(), &got); err != nil || usage.Code != http.StatusOK || got.Balance != 9_999_997 || len(got.Records) != 2 {
		t.Fatalf("legacy usage: %d %s (%v)", usage.Code, usage.Body, err)
	}
	for i, want := range []struct{ id, charge string }{{id, "3"}, {"legacy-usage", "72000"}} {
		row := got.Records[i]
		if string(row["request_id"]) != `"`+want.id+`"` || string(row["charge_micro"]) != want.charge || row["currency"] != nil {
			t.Fatalf("legacy usage row %d: %s", i, usage.Body)
		}
	}
}
