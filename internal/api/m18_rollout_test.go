package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18RolloutRehearsal(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { srv, st := openM1TestServer(t); exerciseRollout(t, srv, st) })
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { srv, st := openM18PostgresServer(t, dsn); exerciseRollout(t, srv, st) })
	}
}

func exerciseRollout(t *testing.T, srv *Server, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "rehearsal-operator"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.USD}); err != nil {
		t.Fatal(err)
	}
	entered, unblock := make(chan struct{}), make(chan struct{})
	var calls, badCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			select {
			case <-unblock:
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":10000,"completion_tokens":2000}}`)
	}))
	defer upstream.Close()
	failed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { badCalls.Add(1); w.WriteHeader(503) }))
	defer failed.Close()
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "pilot", "supplier-private")
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "failed", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: failed.URL, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	cost := `{"v":1,"currency":"USD","items":[{"meter":"input_tokens","basis":1000000,"tiers":[{"price_micro":100000}]},{"meter":"output_tokens","basis":1000000,"tiers":[{"price_micro":100000}]}]}`
	for _, id := range []string{"pilot", "batch-a", "batch-b"} {
		m, err := st.GetModel(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			m, err = st.UpsertModel(ctx, domain.Model{ID: id, Modality: domain.ModalityLLM, BillingMode: domain.BillingPerToken, InputMicroPer1M: 1000000, OutputMicroPer1M: 1000000, Enabled: true, AccessMode: domain.AccessPublic, VisibleInStorefront: true})
			if err != nil {
				t.Fatal(err)
			}
			routes, err := st.ListRoutesForModel(ctx, "pilot", false)
			if err != nil {
				t.Fatal(err)
			}
			healthy := routes[0].Route.ProviderID
			if healthy == provider.ID {
				healthy = routes[1].Route.ProviderID
			}
			if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: id, ProviderID: healthy, UpstreamModel: id, Enabled: true, CostSpecJSON: cost}); err != nil {
				t.Fatal(err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		if id == "pilot" {
			m.VisibleInStorefront = true
			if _, err := st.UpsertModel(ctx, m); err != nil {
				t.Fatal(err)
			}
			routes, err := st.ListRoutesForModel(ctx, id, false)
			if err != nil {
				t.Fatal(err)
			}
			route := routes[0].Route
			route.CostSpecJSON = cost
			if _, err := st.UpdateRoute(ctx, route); err != nil {
				t.Fatal(err)
			}
			if _, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: id, ProviderID: provider.ID, UpstreamModel: id, Enabled: true, Priority: 1, CostSpecJSON: cost}); err != nil {
				t.Fatal(err)
			}
		}
	}
	stage := func(id string, price, previous int64) store.RolloutModel {
		t.Helper()
		m, err := st.GetModel(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		retail, err := pricing.Retail(domain.Model{BillingMode: domain.BillingPerToken, InputMicroPer1M: price, OutputMicroPer1M: price})
		if err != nil {
			t.Fatal(err)
		}
		plan, pins, err := pricing.BuildReferencePlan(ctx, st, m, pricing.ReferencePlanInput{FixedRetail: &retail}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		routes := map[string]int64{}
		for id, r := range plan.Routes {
			routes[id] = r.RouteRevision
		}
		proposal, err := st.StageReferencePricePlan(ctx, actor, previous, store.ReferencePricePlan{ModelID: id, ModelRevision: m.RetailRevision, Reason: "rehearsal", Content: raw}, routes, pins)
		if err != nil {
			t.Fatal(err)
		}
		return store.RolloutModel{ModelID: id, Revision: proposal.Revision, Previous: previous, Digest: proposal.Digest()}
	}
	pilot := store.RolloutApproval{ID: "pilot", Operator: actor.UserID, Reviewer: "rehearsal-reviewer", Mode: "pilot", Observation: "simulated 1h, 24h, 7d windows", Models: []store.RolloutModel{stage("pilot", 2000000, 0)}}
	batch := store.RolloutApproval{ID: "batch", Operator: actor.UserID, Reviewer: "rehearsal-reviewer", Mode: "batch", PilotID: pilot.ID, Observation: "verified pilot", Models: []store.RolloutModel{stage("batch-a", 3000000, 0), stage("batch-b", 3000000, 0)}}
	request := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+id+`","messages":[{"role":"user","content":"test"}]}`))
		req.Header.Set("Authorization", "Bearer "+key)
		response := httptest.NewRecorder()
		srv.ServeHTTP(response, req)
		return response
	}
	check := func(response *httptest.ResponseRecorder, want int64) string {
		t.Helper()
		if response.Code != 200 {
			t.Fatal(want, response.Code, response.Body.String())
		}
		id := response.Header().Get("X-RelayMux-Request-Id")
		hold, err := st.GetHold(ctx, id)
		if err != nil || hold.SettledMicro != want {
			t.Fatal(hold, err)
		}
		return id
	}
	old := make(chan *httptest.ResponseRecorder, 1)
	go func() { old <- request("pilot") }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no inflight request")
	}
	if err := st.PublishReferenceRollout(ctx, pilot); err != nil {
		t.Fatal(err)
	}
	close(unblock)
	check(<-old, 12000)
	if err := srv.router.ResetProviderCircuit(ctx, provider.ID); err != nil {
		t.Fatal(err)
	}
	fresh := check(request("pilot"), 24000)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/public/models", nil))
	var published struct {
		Data []publicModelView `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &published); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || len(published.Data) != 3 || published.Data[2].ID != "pilot" || !strings.Contains(published.Data[2].RetailSpecJSON, `"price_micro":2000000`) || strings.Contains(w.Body.String(), "supplier-private") || strings.Contains(w.Body.String(), "retail_ppm") {
		t.Fatal(w.Body.String())
	}
	if badCalls.Load() != 2 || calls.Load() != 2 {
		t.Fatal(badCalls.Load(), calls.Load())
	}
	if err := st.PublishReferenceRollout(ctx, batch); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("unconfirmed pilot", err)
	}
	invoice := store.SupplierInvoice{RequestID: fresh, Attempt: 2, ActualUSD: 1261, TaxUSD: 60, RoundingUSD: 1}
	reconciled, err := st.ReconcileReferenceRollout(ctx, pilot.ID, actor, invoice)
	if err != nil || reconciled.State != "confirmed" || reconciled.Estimated != 1200 || reconciled.Variance != "0" {
		t.Fatal(reconciled, err)
	}
	broken := batch
	broken.Models = append([]store.RolloutModel(nil), batch.Models...)
	broken.Models[1].Digest = "stale"
	if err := st.PublishReferenceRollout(ctx, broken); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("accepted changed digest", err)
	}
	check(request("batch-a"), 12000)
	if err := st.PublishReferenceRollout(ctx, batch); err != nil {
		t.Fatal(err)
	}
	check(request("batch-b"), 36000)
	id := check(request("batch-a"), 36000)
	result, err := st.ReconcileReferenceRollout(ctx, batch.ID, actor, store.SupplierInvoice{RequestID: id, Attempt: 1, ActualUSD: 1400})
	if err != nil || result.State != "paused" || result.Variance != "200" {
		t.Fatal(result, err)
	}
	more := batch
	more.ID = "expansion"
	if err := st.PublishReferenceRollout(ctx, more); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("continued expansion", err)
	}
	if err := st.RevertReferenceRollout(ctx, batch.ID, actor, "unexplained supplier difference"); err != nil {
		t.Fatal(err)
	}
	check(request("batch-a"), 12000)
	check(request("batch-b"), 12000)
	check(request("pilot"), 24000)
	user, err := st.GetUserByID(ctx, mustUserIDForKey(t, srv, key))
	if err != nil || user.BalanceMicro != 10000000-168000 {
		t.Fatal("duplicate charge", user.BalanceMicro, err)
	}
}
