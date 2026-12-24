package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestM18OfficialIncreaseRequiresMatchingProcurementPublication(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		srv, st := openM1TestServer(t)
		exerciseOfficialIncrease(t, srv, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			srv, st := openM18PostgresServer(t, dsn)
			exerciseOfficialIncrease(t, srv, st)
		})
	}
}

func openM18PostgresServer(t *testing.T, dsn string) (*Server, *store.Store) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	schema := pgx.Identifier{newRequestID()}
	if _, err := db.ExecContext(t.Context(), "CREATE SCHEMA "+schema.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := db.ExecContext(ctx, "DROP SCHEMA "+schema.Sanitize()+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	address, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := address.Query()
	query.Set("search_path", schema[0])
	address.RawQuery = query.Encode()
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverPostgres, DSN: address.String(), SecretKey: "test-m18"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, nil, "m18-fixture", nil, WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	if err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func exerciseOfficialIncrease(t *testing.T, srv *Server, st *store.Store) {
	ctx := t.Context()
	cookies, csrf := loginAdminHelper(t, srv)
	actor := domain.Actor{UserID: "reference-fixture"}
	settings, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordFX(ctx, actor, domain.FXQuote{RatePPM: 7_200_000, Source: "fixture", QuotedAt: time.Now().Add(-time.Minute), FetchedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	t.Cleanup(upstream.Close)
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "follow-cny", "upstream-alias")
	model, err := st.GetModel(ctx, "follow-cny")
	if err != nil {
		t.Fatal(err)
	}
	routes, err := st.ListRoutesForModel(ctx, model.ID, false)
	if err != nil || len(routes) != 1 {
		t.Fatal(routes, err)
	}
	route := routes[0].Route
	updateCost := func(price int64) {
		t.Helper()
		route.CostSpecJSON = fmt.Sprintf(`{"v":1,"currency":"USD","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":%d}]}]}`, price)
		route, err = st.UpdateRoute(ctx, route)
		if err != nil {
			t.Fatal(err)
		}
	}
	updateCost(50_000)
	if _, err := st.SaveReferenceContractDraft(ctx, actor, route.ProviderID, store.ReferenceContractDraft{
		Contract: json.RawMessage(`{"mode":"usd","currency":"USD","multiplier":"0.5","follows_official":true}`),
	}); err != nil {
		t.Fatal(err)
	}
	referenceKey := domain.ReferenceKey{Vendor: "openai", Model: "fixture-exact-v1", Region: "global", ServiceTier: "standard", Modality: "text", Meter: "input_tokens", Unit: "token", Currency: domain.USD}
	seed := func(source, tag string, row domain.ReferenceKey, amount int64) (string, string) {
		t.Helper()
		now := time.Now().UTC()
		digest := strings.Repeat(tag, 64)
		_, lease, err := st.ClaimReferenceSource(ctx, source, now, time.Minute, true)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.CompleteReferenceSource(ctx, source, lease, now, now.Add(time.Hour), store.ReferenceCheck{
			Version: domain.ReferenceVersion{Digest: digest, SourceDigest: digest, ParserVersion: 1},
			Prices:  []domain.ReferencePrice{{ReferenceKey: row, State: "priced", PriceMicro: amount, Basis: 1_000_000}},
		}); err != nil {
			t.Fatal(err)
		}
		state, err := st.ReferenceSource(ctx, source)
		if err != nil {
			t.Fatal(err)
		}
		return state.LatestID, digest
	}
	callAdmin := func(method, endpoint string, body any, status int) []byte {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		res := doAdminReq(t, srv, cookies, csrf, method, referenceAdminPath+endpoint, string(raw))
		if res.Code != status {
			t.Fatalf("%s returned %d, want %d: %s", endpoint, res.Code, status, res.Body)
		}
		return res.Body.Bytes()
	}
	verify := func(id, digest string, effectiveAt int64, status int) {
		t.Helper()
		callAdmin("POST", "/versions/"+id+"/verify", map[string]any{"digest": digest, "reason": "fixture official review", "effective_at": effectiveAt}, status)
	}
	var previous string
	procure := func(id string, effectiveAt int64, status int) domain.ReferenceBatch {
		t.Helper()
		body := domain.ReferenceBatch{Reason: "fixture procurement approval", EffectiveAt: effectiveAt, Items: []domain.ReferencePublication{{
			TargetID: route.ID, TargetRevision: route.CostRevision, PreviousID: previous, Purpose: domain.ReferenceProcurement,
			FollowOfficial: true, VersionID: id, Selector: referenceKey.Selector(),
		}}}
		var batch domain.ReferenceBatch
		raw := callAdmin("POST", "/batches", body, status)
		if status == http.StatusCreated {
			if err := json.Unmarshal(raw, &batch); err != nil {
				t.Fatal(err)
			}
			if batch.PublishedAt != 0 {
				previous = batch.ID
			}
		}
		return batch
	}
	infer := func(status int) string {
		t.Helper()
		return p0aCall(t, srv, key, "/v1/chat/completions", `{"model":"follow-cny","messages":[{"role":"user","content":"hi"}]}`, status).Header().Get("X-RelayMux-Request-Id")
	}
	official := domain.PriceSourceOpenAIStandard
	first, digest := seed(official, "a", referenceKey, 100_000)
	verify(first, digest, time.Now().Add(-time.Hour).Unix(), 204)
	procure(first, 0, 201)
	fixedKey := seedSingleRouteCustomer(t, srv, st, upstream.URL, "fixed-cny", "fixed-upstream-alias")
	fixedRoutes, err := st.ListRoutesForModel(ctx, "fixed-cny", false)
	if err != nil || len(fixedRoutes) != 1 {
		t.Fatal(fixedRoutes, err)
	}
	fixedRoute := fixedRoutes[0].Route
	callAdmin("POST", "/batches", domain.ReferenceBatch{Reason: "fixture locked reference", Items: []domain.ReferencePublication{{
		TargetID: fixedRoute.ID, TargetRevision: fixedRoute.CostRevision, Purpose: domain.ReferenceProcurement,
		Locked: true, VersionID: first, Selector: referenceKey.Selector(),
	}}}, 201)
	oldRequest := infer(200)
	second, digest := seed(official, "b", referenceKey, 200_000)
	preview := callAdmin("GET", "/versions/"+second, nil, 200)
	if !strings.Contains(string(preview), `"assessment":"above_margin_floor"`) {
		t.Fatalf("unreviewed raise preview: %s", preview)
	}
	infer(200)
	thirdParty, thirdDigest := seed(domain.PriceSourceLiteLLM, "c", referenceKey, 9_000_000)
	verify(thirdParty, thirdDigest, 0, 409)
	preview = callAdmin("GET", "/versions/"+second, nil, 200)
	if !strings.Contains(string(preview), `"discovery_conflicts":[{`) {
		t.Fatalf("conflicting discovery was absent from review: %s", preview)
	}
	raiseAt := time.Now().Add(-time.Minute)
	verify(second, digest, raiseAt.Unix(), 204)
	if err := st.CheckReferenceDispatch(ctx, route, raiseAt.Add(-time.Second)); err != nil {
		t.Fatalf("review blocked the route before the effective time: %v", err)
	}
	infer(503)
	if hits.Load() != 2 {
		t.Fatalf("suspended route got %d upstream requests", hits.Load())
	}
	p0aCall(t, srv, fixedKey, "/v1/chat/completions", `{"model":"fixed-cny","messages":[{"role":"user","content":"hi"}]}`, 200)
	if err := st.StartAttempt(ctx, domain.SupplierAttempt{RequestID: oldRequest, Attempt: 2, RouteID: route.ID, ProviderID: route.ProviderID, Revision: route.CostRevision, Snapshot: route.CostSpecJSON}); !errors.Is(err, domain.ErrReferenceIncrease) {
		t.Fatalf("dispatch fence accepted an obsolete cost: %v", err)
	}
	procure(second, 0, 400)
	updateCost(100_000)
	dueAt := time.Now().Add(time.Minute)
	scheduled := procure(second, dueAt.Unix(), 201)
	settings.MarginFloorBPS = 5000
	settings, err = st.SaveCommerceSettings(ctx, actor, settings)
	if err != nil {
		t.Fatal(err)
	}
	srv.activateDueReferenceBatches(ctx, dueAt)
	failed, err := st.ReferenceBatch(ctx, scheduled.ID)
	if err != nil || failed.Failure == "" || failed.PublishedAt != 0 {
		t.Fatalf("scheduled batch failed to recheck margin: %+v %v", failed, err)
	}
	infer(503)
	settings.MarginFloorBPS = 0
	if _, err := st.SaveCommerceSettings(ctx, actor, settings); err != nil {
		t.Fatal(err)
	}
	procure(second, 0, 201)
	newRequest := infer(200)
	unknown := referenceKey
	unknown.Model = "different-exact-id"
	deletion, digest := seed(official, "d", unknown, 300_000)
	verify(deletion, digest, time.Now().Unix(), 204)
	infer(200)
	lower, digest := seed(official, "e", referenceKey, 150_000)
	verify(lower, digest, time.Now().Unix(), 204)
	infer(200)
	query := `SELECT a.original_micro, a.cost_micro, u.charge_micro FROM supplier_attempts a
		JOIN usage_records u ON u.request_id = a.request_id WHERE a.request_id = ?`
	if st.Driver() == store.DriverPostgres {
		query = strings.ReplaceAll(query, "?", "$1")
	}
	for index, id := range []string{oldRequest, newRequest} {
		var original, cost, charge int64
		err := st.SQLDB().QueryRowContext(ctx, query, id).Scan(&original, &cost, &charge)
		if err != nil || original != 1 || cost != int64(index+1) || charge != 3 {
			t.Fatalf("settlement %d: original=%d cost=%d charge=%d %v", index, original, cost, charge, err)
		}
	}
}
