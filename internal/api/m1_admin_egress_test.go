package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM1AdminCRUDZeroCostProbeAndFailClosedEgress(t *testing.T) {
	ctx := context.Background()
	srv, st := openM1TestServer(t)

	if err := srv.AuthService().BootstrapAdmin(ctx, "root@relaymux.test", "RootPass123!"); err != nil {
		t.Fatalf("BootstrapAdmin: %v", err)
	}
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"email":"root@relaymux.test","password":"RootPass123!"}`)))
	var loginRes struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginRes)
	cookies := loginRec.Result().Cookies()

	doAdmin := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if method != http.MethodGet {
			req.Header.Set(auth.CSRFHeaderName, loginRes.CSRFToken)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Upstream for probe & inference
	var directHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			_, _ = w.Write([]byte(`{"data":[{"id":"m1"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","model":"raw","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
	}))
	defer upstream.Close()

	// 1. Create disabled proxy -> bind to proxy_required provider -> verify fail-closed 503 & 0 direct hits!
	prxRec := doAdmin(http.MethodPost, "/api/v1/admin/proxies",
		`{"name":"disabled-socks","protocol":"socks5","host":"127.0.0.1","port":1080,"enabled":false}`)
	if prxRec.Code != http.StatusCreated {
		t.Fatalf("create proxy status=%d body=%s", prxRec.Code, prxRec.Body.String())
	}
	var prx domain.EgressProxy
	_ = json.Unmarshal(prxRec.Body.Bytes(), &prx)
	if prx.Protocol != "socks5h" {
		t.Fatalf("expected socks5 normalized to socks5h, got %q", prx.Protocol)
	}

	provBlockedRec := doAdmin(http.MethodPost, "/api/v1/admin/providers",
		`{"name":"p-blocked","protocol_type":"openai_chat","base_url":"`+upstream.URL+`","api_key":"sk-up","egress_mode":"proxy_required","proxy_id":"`+prx.ID+`"}`)
	if provBlockedRec.Code != http.StatusCreated {
		t.Fatalf("create blocked provider status=%d body=%s", provBlockedRec.Code, provBlockedRec.Body.String())
	}
	var provBlocked domain.Provider
	_ = json.Unmarshal(provBlockedRec.Body.Bytes(), &provBlocked)

	// Deleting a proxy bound to a provider MUST fail (ON DELETE RESTRICT).
	delPrx := doAdmin(http.MethodDelete, "/api/v1/admin/proxies/"+prx.ID, "")
	if delPrx.Code != http.StatusConflict {
		t.Fatalf("deleting referenced proxy status=%d, want 409", delPrx.Code)
	}

	// Create direct provider and zero-cost probe it.
	provOKRec := doAdmin(http.MethodPost, "/api/v1/admin/providers",
		`{"name":"p-direct","protocol_type":"openai_chat","base_url":"`+upstream.URL+`","api_key":"sk-up","egress_mode":"direct"}`)
	if provOKRec.Code != http.StatusCreated {
		t.Fatalf("create direct provider status=%d body=%s", provOKRec.Code, provOKRec.Body.String())
	}
	var provOK domain.Provider
	_ = json.Unmarshal(provOKRec.Body.Bytes(), &provOK)

	probeRec := doAdmin(http.MethodPost, "/api/v1/admin/providers/"+provOK.ID+"/probe", "")
	if probeRec.Code != http.StatusOK || !strings.Contains(probeRec.Body.String(), `"ok":true`) {
		t.Fatalf("zero-cost probe failed: status=%d body=%s", probeRec.Code, probeRec.Body.String())
	}

	if rec := doAdmin(http.MethodPut, "/api/v1/admin/settings", `{"revision":0,"base_currency":"CNY","margin_floor_bps":0,"sync_fx":false}`); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	// Create blocked-only model + route + user + key -> call MUST fail closed 503 with 0 direct hits & full Hold release!
	if rec := doAdmin(http.MethodPost, "/api/v1/admin/models",
		`{"id":"blocked-model","modality":"llm","access_mode":"public","billing_mode":"per_call","fixed_micro":50000,"min_hold_micro":50000,"enabled":true}`); rec.Code != http.StatusOK {
		t.Fatalf("create model status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doAdmin(http.MethodPost, "/api/v1/admin/models/blocked-model/routes",
		`{"provider_id":"`+provBlocked.ID+`","upstream_model":"raw","priority":10,"weight":100,"cost_spec_json":"{\"v\":1,\"currency\":\"CNY\",\"items\":[{\"meter\":\"calls\",\"basis\":1,\"tiers\":[{\"price_micro\":10000}]}]}"}`); rec.Code != http.StatusCreated {
		t.Fatalf("create route status=%d body=%s", rec.Code, rec.Body.String())
	}

	userRec := doAdmin(http.MethodPost, "/api/v1/admin/users",
		`{"email":"vip@relaymux.test","password":"VipPassword123!","balance_micro":500000}`)
	if userRec.Code != http.StatusCreated {
		t.Fatalf("create user status=%d body=%s", userRec.Code, userRec.Body.String())
	}
	var u domain.User
	_ = json.Unmarshal(userRec.Body.Bytes(), &u)

	// Grant bypass_rate_limits via tier override!
	if rec := doAdmin(http.MethodPut, "/api/v1/admin/users/"+u.ID+"/tier",
		`{"tier_id":"tier_default","bypass_rate_limits":true}`); rec.Code != http.StatusOK {
		t.Fatalf("set user tier override status=%d body=%s", rec.Code, rec.Body.String())
	}

	keyRec := doAdmin(http.MethodPost, "/api/v1/admin/keys",
		`{"user_id":"`+u.ID+`","name":"vip-key","allowed_models":["*"]}`)
	if keyRec.Code != http.StatusCreated {
		t.Fatalf("create key status=%d body=%s", keyRec.Code, keyRec.Body.String())
	}
	var keyResp struct {
		Key    domain.APIKey `json:"key"`
		Secret string        `json:"secret"`
	}
	_ = json.Unmarshal(keyRec.Body.Bytes(), &keyResp)

	hitsBefore := directHits.Load()
	callReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"blocked-model","messages":[{"role":"user","content":"test"}]}`))
	callReq.Header.Set("Authorization", "Bearer "+keyResp.Secret)
	callRec := httptest.NewRecorder()
	srv.ServeHTTP(callRec, callReq)
	if callRec.Code != http.StatusServiceUnavailable || directHits.Load() != hitsBefore {
		t.Fatalf("fail-closed egress violated: code=%d hitsDelta=%d body=%s", callRec.Code, directHits.Load()-hitsBefore, callRec.Body.String())
	}

	// Verify Hold was completely released (balance still 500,000, held = 0).
	uAfter, _ := st.GetUserByID(ctx, u.ID)
	if uAfter.BalanceMicro != 500_000 || uAfter.HeldMicro != 0 {
		t.Fatalf("hold not released after egress block: bal=%d held=%d", uAfter.BalanceMicro, uAfter.HeldMicro)
	}

	// Now create a direct per_call model (fixed 100,000 micro) and fire 20 concurrent HTTP requests against 500,000 balance!
	// Because user has bypass_rate_limits=true, all 20 hit the CAS ledger concurrently -> exactly 5 succeed (200), 15 get 402!
	_, _ = st.UpsertModel(ctx, domain.Model{
		ID: "cas-http-model", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic,
		BillingMode: domain.BillingPerCall, FixedMicro: 100_000, MinHoldMicro: 100_000, Enabled: true,
	})
	_, _ = st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "cas-http-model", ProviderID: provOK.ID, UpstreamModel: "raw", Priority: 10, Enabled: true,
	})

	var ok200, pay402, other atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"cas-http-model","messages":[{"role":"user","content":"race"}]}`))
			req.Header.Set("Authorization", "Bearer "+keyResp.Secret)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusOK:
				ok200.Add(1)
			case http.StatusPaymentRequired:
				pay402.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if ok200.Load() != 5 || pay402.Load() != 15 || other.Load() != 0 {
		t.Fatalf("HTTP concurrent CAS = 200:%d 402:%d other:%d, want 200:5 402:15 other:0", ok200.Load(), pay402.Load(), other.Load())
	}
	uFinal, _ := st.GetUserByID(ctx, u.ID)
	if uFinal.BalanceMicro != 0 || uFinal.HeldMicro != 0 {
		t.Fatalf("final CAS balance mismatch: bal=%d held=%d", uFinal.BalanceMicro, uFinal.HeldMicro)
	}
}
