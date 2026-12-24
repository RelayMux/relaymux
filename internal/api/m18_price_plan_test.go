package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18PricePlanVersionedSettlementAndReplay(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		srv, st := openM1TestServer(t)
		exerciseM18PricePlan(t, srv, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			srv, st := openM18PostgresServer(t, dsn)
			exerciseM18PricePlan(t, srv, st)
		})
	}
}

func exerciseM18PricePlan(t *testing.T, srv *Server, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	now := time.Now().UTC().Add(-time.Minute)
	actor := domain.Actor{UserID: "m18-plan-fixture"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD, DefaultRetailPPM: 100_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordFX(ctx, actor, domain.FXQuote{RatePPM: 7_200_000, Source: "fixture FX", QuotedAt: now, FetchedAt: now}); err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10000,"completion_tokens":2000}}`)
	}))
	t.Cleanup(up.Close)
	const modelID = "m18-quote-plan"
	cookies, csrf := loginAdminHelper(t, srv)
	key := seedSingleRouteCustomer(t, srv, st, up.URL, modelID, "provider-model")
	model, err := st.GetModel(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := st.ListRoutesForModel(ctx, modelID, false)
	if err != nil || len(routes) != 1 {
		t.Fatal(routes, err)
	}
	route := routes[0].Route
	path := "/api/v1/admin/models/" + modelID
	admin := func(method, url string, body any, status int) string {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := doAdminReq(t, srv, cookies, csrf, method, url, string(raw))
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, url, w.Code, status, w.Body)
		}
		return w.Body.String()
	}
	if _, err := st.SaveReferenceContractDraft(ctx, actor, route.ProviderID, store.ReferenceContractDraft{
		Contract: json.RawMessage(`{"mode":"bundle","currency":"CNY","multiplier":"0.8","bundle_micro":"400000000","bundle_points":"1000"}`),
	}); err != nil {
		t.Fatal(err)
	}
	selector := domain.ReferenceKey{Vendor: "openai", Model: "official-plan-v1", Region: "global", ServiceTier: "standard",
		Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}
	output := selector
	output.Meter = "output_tokens"
	source := domain.PriceSourceOpenAIStandard
	_, lease, err := st.ClaimReferenceSource(ctx, source, now, time.Minute, true)
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Repeat("a", 64)
	if err := st.CompleteReferenceSource(ctx, source, lease, now, now.Add(time.Hour), store.ReferenceCheck{
		Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
		Prices: []domain.ReferencePrice{
			{ReferenceKey: selector, State: "priced", PriceMicro: 8_000_000, Basis: 1_000_000},
			{ReferenceKey: output, State: "priced", PriceMicro: 40_000_000, Basis: 1_000_000},
		},
	}); err != nil {
		t.Fatal(err)
	}
	state, err := st.ReferenceSource(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.VerifyReferenceEffective(ctx, actor, state.LatestID, digest, "fixture source", now.Add(-time.Hour), now.Unix()); err != nil {
		t.Fatal(err)
	}
	admin("POST", referenceAdminPath+"/batches", domain.ReferenceBatch{Reason: "fixture approved reference", Items: []domain.ReferencePublication{
		{TargetID: modelID, TargetRevision: model.RetailRevision, Purpose: domain.ReferenceRetail, VersionID: state.LatestID, Selector: selector.Selector()},
		{TargetID: route.ID, TargetRevision: route.CostRevision, Purpose: domain.ReferenceProcurement, VersionID: state.LatestID, Selector: selector.Selector()},
	}}, 201)
	infer := func() string {
		t.Helper()
		return p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"m18-quote-plan","messages":[{"role":"user","content":"hi"}]}`, 200).Header().Get("X-RelayMux-Request-Id")
	}
	oldID := infer()
	walletAfterOld, err := st.GetUserByID(ctx, mustUserIDForKey(t, srv, key))
	if err != nil || walletAfterOld.BalanceMicro != 9_988_000 {
		t.Fatalf("v1 debit: %+v %v", walletAfterOld.BalanceMicro, err)
	}
	var ledgerBefore, ledgerAfter int
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM ledger_entries").Scan(&ledgerBefore); err != nil {
		t.Fatal(err)
	}
	input := map[string]any{"route_id": route.ID, "history_all": true, "usage": map[string]int{"input_tokens": 10000, "output_tokens": 2000}}
	inherited := admin("POST", path+"/reference-simulation", input, 200)
	if !strings.Contains(inherited, `"total_micro":"7112"`) {
		t.Fatalf("inherited cost: %s", inherited)
	}
	input["route_multiplier"] = "0.5"
	override := admin("POST", path+"/reference-simulation", input, 200)
	for _, expected := range []string{`"cost":{"lines"`, `"total_micro":"4446"`, `"total_micro":"16000"`, `"matched":1`, `"unavailable":0`} {
		if !strings.Contains(override, expected) {
			t.Fatalf("expected %s in real-request replay %s", expected, override)
		}
	}
	input["contract"] = map[string]any{"mode": "usd", "currency": "USD", "multiplier": "0.5"}
	if direct := admin("POST", path+"/reference-simulation", input, 200); !strings.Contains(direct, `"total_micro":"80000"`) || !strings.Contains(direct, `"allowed":false`) {
		t.Fatalf("direct USD simulation: %s", direct)
	}
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM ledger_entries").Scan(&ledgerAfter); err != nil || ledgerAfter != ledgerBefore {
		t.Fatalf("simulation wrote to ledger: %d -> %d (%v)", ledgerBefore, ledgerAfter, err)
	}
	body := map[string]any{"expected_revision": 0, "reason": "isolated USD pricing proposal", "contract_routes": map[string]string{route.ID: "0.5"}}
	admin("POST", path+"/reference-plans", body, 201)
	admin("POST", path+"/reference-plans", body, 409)
	admin("GET", path+"/reference-plans", nil, 200)
	if _, err := st.ActiveReferencePricePlan(ctx, modelID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("staging activated prices: %v", err)
	}

	// Attach the staged proposal only inside the disposable database. Production
	// activation has its own later gate.
	proposed, err := st.LatestReferencePricePlan(ctx, modelID)
	if err != nil {
		t.Fatal(err)
	}
	rollout := store.RolloutApproval{ID: "pilot", Mode: "pilot", Operator: actor.UserID, Reviewer: "fixture-reviewer", Observation: "isolated quote fixture", Models: []store.RolloutModel{{ModelID: modelID, Revision: proposed.Revision, Digest: proposed.Digest()}}}
	if err := st.PublishReferenceRollout(ctx, rollout); err != nil {
		t.Fatal(err)
	}
	newID := infer()
	reconciliation, err := st.ReconcileReferenceRollout(ctx, rollout.ID, actor, store.SupplierInvoice{RequestID: newID, Attempt: 1, ActualUSD: 4446})
	if err != nil || reconciliation.State != "confirmed" {
		t.Fatal(reconciliation, err)
	}
	if err := st.RevertReferenceRollout(ctx, rollout.ID, actor, "revert isolated multiplier"); err != nil {
		t.Fatal(err)
	}
	restored := infer()
	if hold, err := st.GetHold(ctx, restored); err != nil || hold.SettledMicro != 12000 {
		t.Fatal(hold, err)
	}
	raw, err := st.GetHoldRetailSnapshot(ctx, newID)
	if err != nil || !strings.Contains(raw, `"v":2`) || !strings.Contains(raw, `"multiplier_ppm":"100000"`) {
		t.Fatalf("USD retail snapshot: %s %v", raw, err)
	}
	book, err := pricing.DecodeRetailSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	wantUsage := pricing.TokenUsage(10000, 2000, 0, 0, 0)
	if bill, err := book.RetailQuote(wantUsage); err != nil || bill.Total != 16_000 {
		t.Fatalf("retail snapshot replay: %+v %v", bill, err)
	}
	query := "SELECT cost_snapshot_json, original_micro, cost_micro FROM supplier_attempts WHERE request_id = ?"
	if st.Driver() == store.DriverPostgres {
		query = strings.ReplaceAll(query, "?", "$1")
	}
	var original, cost int64
	if err := st.SQLDB().QueryRowContext(ctx, query, newID).Scan(&raw, &original, &cost); err != nil || original != 32_000 || cost != 4_446 {
		t.Fatalf("supplier settlement: %d %d %v", original, cost, err)
	}
	supplier, err := pricing.DecodePurchaseSnapshot(raw)
	if err != nil {
		t.Fatal(err)
	}
	if quote, err := supplier.Cost(wantUsage, domain.USD); err != nil || quote.Total != 4_446 {
		t.Fatalf("procurement snapshot replay: %+v %v", quote, err)
	}
	for id, want := range map[string]int64{oldID: 12_000, newID: 16_000} {
		hold, err := st.GetHold(ctx, id)
		if err != nil || hold.SettledMicro != want || hold.HoldMicro <= 0 {
			t.Fatalf("hold did not keep its retail revision: %+v %v", hold, err)
		}
	}
}
