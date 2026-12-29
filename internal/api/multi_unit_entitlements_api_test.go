package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdminAPITokenIdempotentGrantAndEntitlementsEndpoint(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	const adminToken = "rmx-internal-headless-admin-token-0123456789abcdef"
	srv, err := NewServer(st, nil, "test", slog.New(slog.NewTextHandler(io.Discard, nil)), WithAdminAPIToken(adminToken))
	if err != nil {
		t.Fatal(err)
	}
	admin := domain.Actor{UserID: "adm_boot", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, admin, domain.CommerceSettings{BaseCurrency: domain.USD, MarginFloorBPS: 1000}); err != nil {
		t.Fatal(err)
	}

	doAdminToken := func(tok, method, path string, body any, want int) []byte {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}

	// Wrong Bearer token must be rejected with 401.
	doAdminToken("wrong-token", http.MethodGet, "/api/v1/admin/plans", nil, http.StatusUnauthorized)

	// Valid Bearer token works without Cookie or CSRF even on mutating Admin endpoints!
	planRaw := doAdminToken(adminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name":                "Translation 5M Token Pack",
		"price_micro":         4_900_000,
		"duration_days":       30,
		"quota_unit":          "tokens",
		"quota_total":         5_000_000,
		"stacking_mode":       "parallel",
		"model_scope":         []string{"translate-fast", "translate-pro"},
		"model_weights":       map[string]int64{"translate-fast": 1, "translate-pro": 3},
		"output_token_weight": 1,
		"enabled":             true,
	}, http.StatusCreated)
	var tokPlan domain.SubscriptionPlan
	if err := json.Unmarshal(planRaw, &tokPlan); err != nil {
		t.Fatal(err)
	}
	if tokPlan.QuotaUnit != domain.QuotaUnitTokens || tokPlan.QuotaTotal == nil || *tokPlan.QuotaTotal != 5_000_000 || tokPlan.Quota5hMicro != nil || tokPlan.Quota7dMicro != nil {
		t.Fatalf("unexpected created pure-total token plan: %+v", tokPlan)
	}

	// Create user + key via headless admin token.
	userRaw := doAdminToken(adminToken, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"email": "vertical-customer@example.test", "password": "strongpassword123", "role": "user",
	}, http.StatusCreated)
	var user domain.User
	if err := json.Unmarshal(userRaw, &user); err != nil {
		t.Fatal(err)
	}

	keyRaw := doAdminToken(adminToken, http.MethodPost, "/api/v1/admin/keys", map[string]any{
		"user_id": user.ID, "name": "tr-key", "allowed_models": []string{"translate-fast", "translate-pro"},
	}, http.StatusCreated)
	var keyResp struct {
		Secret string        `json:"secret"`
		Key    domain.APIKey `json:"key"`
	}
	if err := json.Unmarshal(keyRaw, &keyResp); err != nil || keyResp.Secret == "" {
		t.Fatalf("key creation failed: %s err=%v", string(keyRaw), err)
	}

	// Idempotent subscription grant via source_ref: first 201, replay 200 with same ID.
	grant1Raw := doAdminToken(adminToken, http.MethodPost, "/api/v1/admin/users/"+user.ID+"/subscriptions", map[string]any{
		"plan_id":    tokPlan.ID,
		"source_ref": "ext-order-20261229-001",
	}, http.StatusCreated)
	var sub1 domain.UserSubscription
	_ = json.Unmarshal(grant1Raw, &sub1)

	grant2Raw := doAdminToken(adminToken, http.MethodPost, "/api/v1/admin/users/"+user.ID+"/subscriptions", map[string]any{
		"plan_id":    tokPlan.ID,
		"source_ref": "ext-order-20261229-001",
	}, http.StatusOK)
	var sub2 domain.UserSubscription
	_ = json.Unmarshal(grant2Raw, &sub2)
	if sub1.ID != sub2.ID {
		t.Fatalf("expected idempotent replay %s, got %s", sub1.ID, sub2.ID)
	}

	// Verify GET /v1/entitlements returns structured active_entitlements and passes white-label JSON firewall!
	entReq := httptest.NewRequest(http.MethodGet, "/v1/entitlements", nil)
	entReq.Header.Set("Authorization", "Bearer "+keyResp.Secret)
	entRec := httptest.NewRecorder()
	srv.ServeHTTP(entRec, entReq)
	if entRec.Code != http.StatusOK {
		t.Fatalf("GET /v1/entitlements status=%d body=%s", entRec.Code, entRec.Body.String())
	}
	var entDecoded any
	if err := json.Unmarshal(entRec.Body.Bytes(), &entDecoded); err != nil {
		t.Fatal(err)
	}
	walkJSONKeys(t, "GET /v1/entitlements", entDecoded, "$")

	var ent struct {
		BaseCurrency       string `json:"base_currency"`
		ActiveEntitlements []struct {
			Plan struct {
				ID        string `json:"id"`
				QuotaUnit string `json:"quota_unit"`
			} `json:"plan"`
			WindowTotal *domain.WindowUsage `json:"window_total"`
		} `json:"active_entitlements"`
	}
	if err := json.Unmarshal(entRec.Body.Bytes(), &ent); err != nil {
		t.Fatal(err)
	}
	if ent.BaseCurrency != "USD" || len(ent.ActiveEntitlements) != 1 ||
		ent.ActiveEntitlements[0].Plan.QuotaUnit != "tokens" ||
		ent.ActiveEntitlements[0].WindowTotal == nil ||
		ent.ActiveEntitlements[0].WindowTotal.RemainingMicro != 5_000_000 {
		t.Fatalf("unexpected /v1/entitlements payload: %s", entRec.Body.String())
	}

	// Verify structured 429 headers: total window must NOT emit Retry-After, rolling 5h window MUST emit Retry-After!
	recTotal := httptest.NewRecorder()
	writeDomainError(recTotal, domain.ProtocolOpenAIChat, &domain.QuotaExceededError{
		QuotaUnit: domain.QuotaUnitTokens, LimitingWindow: domain.WindowKindTotal,
		RemainingMicro: 42, RequiredMicro: 100, ResetsAt: sub1.ExpiresAt,
	}, "req_test_total")
	if recTotal.Code != http.StatusTooManyRequests ||
		recTotal.Header().Get("X-RelayMux-Quota-Unit") != "tokens" ||
		recTotal.Header().Get("X-RelayMux-Limiting-Window") != "total" ||
		recTotal.Header().Get("X-RelayMux-Quota-Remaining") != "42" ||
		recTotal.Header().Get("Retry-After") != "" {
		t.Fatalf("unexpected total 429 headers: status=%d headers=%v", recTotal.Code, recTotal.Header())
	}

	rec5h := httptest.NewRecorder()
	writeDomainError(rec5h, domain.ProtocolOpenAIChat, &domain.QuotaExceededError{
		QuotaUnit: domain.QuotaUnitRequests, LimitingWindow: domain.WindowKind5h,
		RemainingMicro: 0, RequiredMicro: 1, ResetsAt: sub1.ExpiresAt,
	}, "req_test_5h")
	if rec5h.Code != http.StatusTooManyRequests ||
		rec5h.Header().Get("X-RelayMux-Quota-Unit") != "requests" ||
		rec5h.Header().Get("Retry-After") == "" {
		t.Fatalf("unexpected 5h 429 headers: status=%d headers=%v", rec5h.Code, rec5h.Header())
	}
}
