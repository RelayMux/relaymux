package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	testHeadlessAdminToken      = "rmx-test-headless-admin-token-0123456789abcdef"
	testHeadlessStorefrontToken = "rmx-test-headless-storefront-token-fedcba9876543210"
)

func openHeadlessTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := NewServer(st, nil, "test", slog.New(slog.NewTextHandler(io.Discard, nil)),
		WithAdminAPIToken(testHeadlessAdminToken),
		WithStorefrontAPIToken(testHeadlessStorefrontToken),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: "adm_boot", IP: "127.0.0.1"}, domain.CommerceSettings{
		BaseCurrency:   domain.USD,
		MarginFloorBPS: 1000,
	}); err != nil {
		t.Fatal(err)
	}
	return srv, st
}

func doBearerJSON(t *testing.T, srv *Server, token, method, path string, body any, want int) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func countTableRows(t *testing.T, st *store.Store, table string) int64 {
	t.Helper()
	var n int64
	if err := st.SQLDB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestHeadlessRedeemProvisionInspectRevokeAndEntitlements(t *testing.T) {
	srv, st := openHeadlessTestServer(t)
	ctx := t.Context()

	tier, err := st.CreateAccessTier(ctx, domain.AccessTier{
		ID:             "tier_headless_pro",
		Slug:           "headless-pro",
		Name:           "Headless Pro",
		AllowedModels:  []string{"model-a", "model-b"},
		RPMLimit:       120,
		MaxConcurrency: 12,
		MaxAsyncTasks:  4,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create 3 distinct plan shapes: queue total-token, parallel booster, and rolling 5h/7d money.
	var queuePlan, parallelPlan, rollingPlan domain.SubscriptionPlan
	rec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name":          "5M Token Pack",
		"price_micro":   5_000_000,
		"duration_days": 30,
		"quota_unit":    "tokens",
		"quota_total":   5_000_000,
		"stacking_mode": "queue",
		"model_scope":   []string{"model-a", "model-b"},
		"enabled":       true,
	}, http.StatusCreated)
	_ = json.Unmarshal(rec.Body.Bytes(), &queuePlan)

	rec = doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name":          "2M Booster Pack",
		"price_micro":   2_000_000,
		"duration_days": 15,
		"quota_unit":    "tokens",
		"quota_total":   2_000_000,
		"stacking_mode": "parallel",
		"model_scope":   []string{"model-a"},
		"enabled":       true,
	}, http.StatusCreated)
	_ = json.Unmarshal(rec.Body.Bytes(), &parallelPlan)

	rec = doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name":           "Rolling Pro",
		"price_micro":    10_000_000,
		"duration_days":  30,
		"quota_unit":     "money",
		"quota_5h_micro": 1_000_000,
		"quota_7d_micro": 5_000_000,
		"stacking_mode":  "queue",
		"model_scope":    []string{"*"},
		"enabled":        true,
	}, http.StatusCreated)
	_ = json.Unmarshal(rec.Body.Bytes(), &rollingPlan)

	createBatch := func(body map[string]any) domain.RedeemBatchCreated {
		t.Helper()
		r := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/redeem-batches", body, http.StatusCreated)
		var out domain.RedeemBatchCreated
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	futureExp := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	pastExp := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	queueBatch := createBatch(map[string]any{"kind": "plan", "plan_id": queuePlan.ID, "code_count": 4, "code_expires_at": futureExp})
	parallelBatch := createBatch(map[string]any{"kind": "plan", "plan_id": parallelPlan.ID, "code_count": 1})
	rollingBatch := createBatch(map[string]any{"kind": "plan", "plan_id": rollingPlan.ID, "code_count": 1})
	walletBatch := createBatch(map[string]any{"kind": "wallet", "amount_micro": 3_500_000, "code_count": 2})
	expiredBatch := createBatch(map[string]any{"kind": "plan", "plan_id": queuePlan.ID, "code_count": 1, "code_expires_at": pastExp})

	// 1. Read-only inspect across invalid_format, not_found, unused, expired.
	inspect := func(code string) domain.RedeemCodeInspection {
		t.Helper()
		r := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/inspect", map[string]any{"code": code}, http.StatusOK)
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("inspect missing Cache-Control: no-store")
		}
		raw := r.Body.String()
		if strings.Contains(raw, "code_hash") || (strings.HasPrefix(code, "RMX-") && strings.Contains(raw, code)) {
			t.Fatalf("inspect leaked sensitive code material: %s", raw)
		}
		var out domain.RedeemCodeInspection
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := inspect("NOT-A-CODE"); got.Valid || got.Status != "invalid_format" {
		t.Fatalf("inspect malformed = %+v", got)
	}
	if got := inspect("RMX-0000-0000-0000-0000"); got.Valid || got.Status != "not_found" {
		t.Fatalf("inspect unknown = %+v", got)
	}
	if got := inspect(queueBatch.Codes[0]); !got.Valid || got.Status != "unused" || got.Kind != "plan" ||
		got.PlanID != queuePlan.ID || got.PlanName != "5M Token Pack" || got.QuotaUnit != "tokens" ||
		got.QuotaTotal == nil || *got.QuotaTotal != 5_000_000 || got.DurationDays != 30 || got.CodeExpiresAt == nil {
		t.Fatalf("inspect unused plan = %+v", got)
	}
	if got := inspect(expiredBatch.Codes[0]); got.Valid || got.Status != "expired" {
		t.Fatalf("inspect expired = %+v", got)
	}

	// 2. Single-code revoke: only revokes target code, siblings remain usable.
	revRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/revoke",
		map[string]any{"code": queueBatch.Codes[3]}, http.StatusOK)
	var revRes domain.RedeemCodeRevokeResult
	_ = json.Unmarshal(revRec.Body.Bytes(), &revRes)
	if !revRes.Revoked || revRes.Status != "revoked" || revRes.BatchID != queueBatch.Batch.ID || revRes.CodeHint == "" {
		t.Fatalf("unexpected revoke result: %+v", revRes)
	}
	// Idempotent re-revoke returns revoked=false.
	revRec2 := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/revoke",
		map[string]any{"code": queueBatch.Codes[3]}, http.StatusOK)
	_ = json.Unmarshal(revRec2.Body.Bytes(), &revRes)
	if revRes.Revoked || revRes.Status != "revoked" {
		t.Fatalf("expected idempotent re-revoke, got %+v", revRes)
	}
	if got := inspect(queueBatch.Codes[3]); got.Valid || got.Status != "revoked" {
		t.Fatalf("expected revoked status on inspect, got %+v", got)
	}
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/revoke",
		map[string]any{"code": "RMX-0000-0000-0000-0000"}, http.StatusNotFound)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/revoke",
		map[string]any{"code": "bad-format"}, http.StatusBadRequest)

	// 3. Zero ghost users: invalid, unknown, expired, revoked codes & invalid tier leave users/api_keys untouched.
	usersBefore := countTableRows(t, st, "users")
	keysBefore := countTableRows(t, st, "api_keys")
	for _, badCode := range []string{"", "BAD-CODE", "RMX-0000-0000-0000-0000", expiredBatch.Codes[0], queueBatch.Codes[3]} {
		doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/provision",
			map[string]any{"code": badCode}, http.StatusBadRequest)
	}
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/provision",
		map[string]any{"code": queueBatch.Codes[0], "tier_id": "tier_does_not_exist"}, http.StatusNotFound)
	if countTableRows(t, st, "users") != usersBefore || countTableRows(t, st, "api_keys") != keysBefore {
		t.Fatalf("ghost users/keys leaked after failed provisions: users=%d->%d keys=%d->%d",
			usersBefore, countTableRows(t, st, "users"), keysBefore, countTableRows(t, st, "api_keys"))
	}

	// 4. Atomic provision with plan code + tier_id + allowed_models.
	provRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/provision", map[string]any{
		"code":           queueBatch.Codes[0],
		"email_prefix":   "reader",
		"email_domain":   "headless.test",
		"tier_id":        tier.ID,
		"key_name":       "auto-key",
		"allowed_models": []string{"model-a"},
	}, http.StatusCreated)
	if provRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("provision missing Cache-Control: no-store")
	}
	var prov domain.HeadlessProvisionResult
	if err := json.Unmarshal(provRec.Body.Bytes(), &prov); err != nil {
		t.Fatal(err)
	}
	if prov.User.ID == "" || !strings.HasPrefix(prov.User.Email, "reader_") || !strings.HasSuffix(prov.User.Email, "@headless.test") ||
		prov.Key.ID == "" || !strings.HasPrefix(prov.Secret, "sk-rm-") ||
		prov.Redeem.Kind != "plan" || prov.Redeem.PlanID != queuePlan.ID || prov.Redeem.PlanName != "5M Token Pack" ||
		prov.Redeem.SubscriptionStatus != "active" || prov.Redeem.StartsAt == nil || prov.Redeem.ExpiresAt == nil ||
		prov.Redeem.QuotaUnit != "tokens" || prov.Redeem.QuotaTotal == nil || *prov.Redeem.QuotaTotal != 5_000_000 ||
		prov.Redeem.StackingMode != "queue" {
		t.Fatalf("unexpected provision response: %+v", prov)
	}
	if eff, err := st.ResolveEffectiveUserLimits(ctx, prov.User.ID); err != nil || eff.TierID != tier.ID {
		t.Fatalf("provision did not bind tier_id: eff=%+v err=%v", eff, err)
	}
	// Headless user must not be loginable via password.
	doBearerJSON(t, srv, "", http.MethodPost, "/api/v1/auth/login",
		map[string]any{"email": prov.User.Email, "password": "any-password-123"}, http.StatusUnauthorized)

	// Re-using the redeemed code on provision returns 400 and leaves zero ghost rows.
	uAfterProv := countTableRows(t, st, "users")
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/provision",
		map[string]any{"code": queueBatch.Codes[0]}, http.StatusBadRequest)
	if countTableRows(t, st, "users") != uAfterProv {
		t.Fatal("duplicate provision created a ghost user")
	}
	// Revoking an already redeemed code must fail with 409 Conflict.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/redeem-codes/revoke",
		map[string]any{"code": queueBatch.Codes[0]}, http.StatusConflict)
	// Inspect on redeemed code reports redeemer metadata.
	if got := inspect(queueBatch.Codes[0]); got.Valid || got.Status != "redeemed" ||
		got.RedeemedByUserID != prov.User.ID || got.RedeemedByEmail != prov.User.Email || got.RedeemedAt == nil {
		t.Fatalf("inspect redeemed code mismatch: %+v", got)
	}

	// Atomic provision with wallet code reflects credited balance on user and RedeemResult.
	wProvRec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/redeem-codes/provision",
		map[string]any{"code": walletBatch.Codes[0]}, http.StatusCreated)
	var wProv domain.HeadlessProvisionResult
	_ = json.Unmarshal(wProvRec.Body.Bytes(), &wProv)
	if wProv.Redeem.Kind != "wallet" || wProv.Redeem.AmountMicro != 3_500_000 ||
		wProv.Redeem.BalanceAfterMicro != 3_500_000 || wProv.User.BalanceMicro != 3_500_000 {
		t.Fatalf("wallet provision mismatch: %+v", wProv)
	}

	// 5. Admin headless redeem on existing user: queue renewal + parallel booster + wallet + rolling 5h/7d.
	// Non-existent user returns 404 (even if code is valid or malformed) without consuming the code.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/usr_missing/redeem",
		map[string]any{"code": queueBatch.Codes[1]}, http.StatusNotFound)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/usr_missing/redeem",
		map[string]any{"code": "BAD"}, http.StatusNotFound)

	// Queue renewal -> scheduled immediately after the first subscription expires.
	renRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+prov.User.ID+"/redeem",
		map[string]any{"code": queueBatch.Codes[1]}, http.StatusOK)
	var ren domain.RedeemResult
	_ = json.Unmarshal(renRec.Body.Bytes(), &ren)
	if ren.SubscriptionStatus != "scheduled" || ren.PlanName != "5M Token Pack" ||
		ren.StartsAt == nil || !ren.StartsAt.Equal(*prov.Redeem.ExpiresAt) || ren.QuotaTotal == nil || *ren.QuotaTotal != 5_000_000 {
		t.Fatalf("queue renewal redeem mismatch: %+v (first expires=%v)", ren, prov.Redeem.ExpiresAt)
	}

	// Parallel booster -> active concurrently.
	parRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+prov.User.ID+"/redeem",
		map[string]any{"code": parallelBatch.Codes[0]}, http.StatusOK)
	var par domain.RedeemResult
	_ = json.Unmarshal(parRec.Body.Bytes(), &par)
	if par.SubscriptionStatus != "active" || par.PlanName != "2M Booster Pack" ||
		par.StackingMode != "parallel" || par.QuotaTotal == nil || *par.QuotaTotal != 2_000_000 {
		t.Fatalf("parallel redeem mismatch: %+v", par)
	}

	// Rolling 5h/7d plan -> populates quota_5h_micro & quota_7d_micro.
	rolRec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/users/"+wProv.User.ID+"/redeem",
		map[string]any{"code": rollingBatch.Codes[0]}, http.StatusOK)
	var rol domain.RedeemResult
	_ = json.Unmarshal(rolRec.Body.Bytes(), &rol)
	if rol.SubscriptionStatus != "active" || rol.Quota5hMicro == nil || *rol.Quota5hMicro != 1_000_000 ||
		rol.Quota7dMicro == nil || *rol.Quota7dMicro != 5_000_000 {
		t.Fatalf("rolling plan redeem mismatch: %+v", rol)
	}

	// Wallet code on existing user.
	walRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+prov.User.ID+"/redeem",
		map[string]any{"code": walletBatch.Codes[1]}, http.StatusOK)
	var wal domain.RedeemResult
	_ = json.Unmarshal(walRec.Body.Bytes(), &wal)
	if wal.Kind != "wallet" || wal.AmountMicro != 3_500_000 || wal.BalanceAfterMicro != 3_500_000 {
		t.Fatalf("wallet admin redeem mismatch: %+v", wal)
	}

	// Admin redeem is not blocked by browser-user 10/min rate limit.
	for i := 0; i < 12; i++ {
		doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+prov.User.ID+"/redeem",
			map[string]any{"code": "RMX-0000-0000-0000-0000"}, http.StatusBadRequest)
	}

	// White-label firewall check on enhanced RedeemResult (including portal redeem).
	portalUser, err := srv.AuthService().CreateUser(ctx, "portal-redeem@example.test", "StrongPass123!", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, pTok, pSess, err := srv.AuthService().Login(ctx, portalUser.Email, "StrongPass123!", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	pReq := httptest.NewRequest(http.MethodPost, "/api/v1/portal/redeem", strings.NewReader(`{"code":"`+queueBatch.Codes[2]+`"}`))
	pReq.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: pTok})
	pReq.Header.Set(auth.CSRFHeaderName, pSess.CSRFToken)
	pW := httptest.NewRecorder()
	srv.ServeHTTP(pW, pReq)
	if pW.Code != http.StatusOK {
		t.Fatalf("portal redeem status=%d body=%s", pW.Code, pW.Body.String())
	}
	var decoded any
	_ = json.Unmarshal(pW.Body.Bytes(), &decoded)
	walkJSONKeys(t, "POST /api/v1/portal/redeem", decoded, "$")

	// 6. Admin user entitlements snapshot works even when the customer's API key is disabled!
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/keys/"+prov.Key.ID+"/status",
		map[string]any{"status": "disabled"}, http.StatusOK)
	// Data-plane /v1/entitlements rejects disabled key with 401.
	doBearerJSON(t, srv, prov.Secret, http.MethodGet, "/v1/entitlements", nil, http.StatusUnauthorized)
	// Admin entitlements snapshot succeeds with isomorphic active & scheduled entitlements.
	entRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/users/"+prov.User.ID+"/entitlements", nil, http.StatusOK)
	if entRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin entitlements missing Cache-Control: no-store")
	}
	var entAny any
	_ = json.Unmarshal(entRec.Body.Bytes(), &entAny)
	walkJSONKeys(t, "GET /api/v1/admin/users/{id}/entitlements", entAny, "$")

	var ent struct {
		BaseCurrency          string                     `json:"base_currency"`
		UserID                string                     `json:"user_id"`
		UserStatus            string                     `json:"user_status"`
		Wallet                map[string]int64           `json:"wallet"`
		ActiveEntitlements    []entitlementSummaryView   `json:"active_entitlements"`
		ScheduledEntitlements []scheduledEntitlementView `json:"scheduled_entitlements"`
	}
	if err := json.Unmarshal(entRec.Body.Bytes(), &ent); err != nil {
		t.Fatal(err)
	}
	if ent.BaseCurrency != "USD" || ent.UserID != prov.User.ID || ent.UserStatus != "active" ||
		ent.Wallet["balance_micro"] != 3_500_000 ||
		len(ent.ActiveEntitlements) != 2 || len(ent.ScheduledEntitlements) != 1 {
		t.Fatalf("unexpected admin entitlements snapshot: %+v", ent)
	}
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/users/usr_missing/entitlements", nil, http.StatusNotFound)

	// 7. Audit log verification: all actions recorded, ZERO plaintext codes, hashes, or raw API keys leaked.
	logs, err := st.ListAuditLogs(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	allSecrets := append([]string{prov.Secret, wProv.Secret}, queueBatch.Codes...)
	allSecrets = append(allSecrets, parallelBatch.Codes...)
	allSecrets = append(allSecrets, walletBatch.Codes...)
	for _, entry := range logs {
		actions[entry.Action] = true
		blob := entry.Target + " " + string(entry.Detail)
		for _, secret := range allSecrets {
			if secret != "" && strings.Contains(blob, secret) {
				t.Fatalf("audit log %s leaked secret material %q", entry.Action, secret)
			}
		}
		if strings.Contains(blob, "code_hash") {
			t.Fatalf("audit log %s leaked code_hash: %s", entry.Action, blob)
		}
	}
	for _, wantAction := range []string{"redeem_code.provision", "user.redeem_code", "redeem_code.revoke"} {
		if !actions[wantAction] {
			t.Fatalf("missing audit action %q in %+v", wantAction, actions)
		}
	}
}

func TestHeadlessConcurrent20RedeemAndProvisionRace(t *testing.T) {
	srv, st := openHeadlessTestServer(t)

	var plan domain.SubscriptionPlan
	rec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name": "Race Pack", "price_micro": 1_000_000, "duration_days": 30,
		"quota_unit": "tokens", "quota_total": 1_000_000, "stacking_mode": "queue",
		"model_scope": []string{"*"}, "enabled": true,
	}, http.StatusCreated)
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)

	var batch domain.RedeemBatchCreated
	bRec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/redeem-batches",
		map[string]any{"kind": "plan", "plan_id": plan.ID, "code_count": 2}, http.StatusCreated)
	_ = json.Unmarshal(bRec.Body.Bytes(), &batch)

	// Race A: 20 goroutines calling /admin/redeem-codes/provision with the exact same code.
	usersBefore := countTableRows(t, st, "users")
	keysBefore := countTableRows(t, st, "api_keys")
	var provOK, provBad atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/redeem-codes/provision",
				strings.NewReader(`{"code":"`+batch.Codes[0]+`"}`))
			req.Header.Set("Authorization", "Bearer "+testHeadlessStorefrontToken)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			switch w.Code {
			case http.StatusCreated:
				provOK.Add(1)
			case http.StatusBadRequest:
				provBad.Add(1)
			default:
				t.Errorf("unexpected provision race status %d: %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if provOK.Load() != 1 || provBad.Load() != 19 {
		t.Fatalf("provision race want 1x201 + 19x400, got ok=%d bad=%d", provOK.Load(), provBad.Load())
	}
	if countTableRows(t, st, "users") != usersBefore+1 || countTableRows(t, st, "api_keys") != keysBefore+1 {
		t.Fatalf("provision race leaked orphan users/keys: users=%d->%d keys=%d->%d",
			usersBefore, countTableRows(t, st, "users"), keysBefore, countTableRows(t, st, "api_keys"))
	}

	// Race B: 20 goroutines calling /admin/users/{id}/redeem with the exact same code.
	target, err := srv.AuthService().CreateUser(t.Context(), "race-redeem@example.test", "StrongPass123!", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	var redOK, redBad atomic.Int32
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/users/"+target.ID+"/redeem",
				strings.NewReader(`{"code":"`+batch.Codes[1]+`"}`))
			req.Header.Set("Authorization", "Bearer "+testHeadlessStorefrontToken)
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			switch w.Code {
			case http.StatusOK:
				redOK.Add(1)
			case http.StatusBadRequest:
				redBad.Add(1)
			default:
				t.Errorf("unexpected admin redeem race status %d: %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if redOK.Load() != 1 || redBad.Load() != 19 {
		t.Fatalf("admin redeem race want 1x200 + 19x400, got ok=%d bad=%d", redOK.Load(), redBad.Load())
	}
}

func TestHeadlessCreateUserWithTierAndBatchProvision(t *testing.T) {
	srv, st := openHeadlessTestServer(t)
	ctx := t.Context()

	tier, err := st.CreateAccessTier(ctx, domain.AccessTier{
		ID: "tier_batch", Slug: "batch-tier", Name: "Batch Tier",
		AllowedModels: []string{"*"}, RPMLimit: 90, MaxConcurrency: 6, MaxAsyncTasks: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var plan domain.SubscriptionPlan
	pRec := doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/plans", map[string]any{
		"name": "Direct Key Pack", "price_micro": 4_000_000, "duration_days": 30,
		"quota_unit": "requests", "quota_total": 500, "stacking_mode": "queue",
		"model_scope": []string{"model-fast"}, "enabled": true,
	}, http.StatusCreated)
	_ = json.Unmarshal(pRec.Body.Bytes(), &plan)

	// Single-step POST /api/v1/admin/users with tier_id + auto_generate_password.
	uBefore := countTableRows(t, st, "users")
	doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"email": "bad-tier@example.test", "auto_generate_password": true, "tier_id": "tier_missing",
	}, http.StatusNotFound)
	if countTableRows(t, st, "users") != uBefore {
		t.Fatal("failed tier binding left orphan user")
	}
	doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"email": "both@example.test", "password": "Password123!", "auto_generate_password": true,
	}, http.StatusBadRequest)
	doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"email": "adm-auto@example.test", "role": "admin", "auto_generate_password": true,
	}, http.StatusBadRequest)

	uRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users", map[string]any{
		"email": "single-step@example.test", "auto_generate_password": true, "tier_id": tier.ID,
	}, http.StatusCreated)
	var createdUser domain.User
	_ = json.Unmarshal(uRec.Body.Bytes(), &createdUser)
	if eff, err := st.ResolveEffectiveUserLimits(ctx, createdUser.ID); err != nil || eff.TierID != tier.ID {
		t.Fatalf("expected tier %s bound at user creation, got %+v err=%v", tier.ID, eff, err)
	}

	// Batch provision bounds & error checks.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/subscriptions/batch-provision",
		map[string]any{"plan_id": plan.ID, "count": 0}, http.StatusBadRequest)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/subscriptions/batch-provision",
		map[string]any{"plan_id": plan.ID, "count": 101}, http.StatusBadRequest)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/subscriptions/batch-provision",
		map[string]any{"plan_id": "pln_missing", "count": 2}, http.StatusNotFound)

	// Valid batch of 20 isolated users + keys + subscriptions.
	bpRec := doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/subscriptions/batch-provision", map[string]any{
		"plan_id":           plan.ID,
		"tier_id":           tier.ID,
		"allowed_models":    []string{"model-fast"},
		"count":             20,
		"source_ref_prefix": "batch_20261229",
	}, http.StatusCreated)
	if bpRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("batch-provision missing Cache-Control: no-store")
	}
	var bp domain.BatchProvisionResult
	if err := json.Unmarshal(bpRec.Body.Bytes(), &bp); err != nil {
		t.Fatal(err)
	}
	if bp.PlanID != plan.ID || bp.PlanName != "Direct Key Pack" || bp.Count != 20 || len(bp.Items) != 20 {
		t.Fatalf("unexpected batch provision result: count=%d items=%d", bp.Count, len(bp.Items))
	}
	rows, err := csv.NewReader(strings.NewReader(bp.CSV)).ReadAll()
	if err != nil || len(rows) != 21 || rows[0][0] != "user_id" {
		t.Fatalf("unexpected batch CSV: err=%v len=%d", err, len(rows))
	}
	seenUsers := map[string]bool{}
	for _, it := range bp.Items {
		if seenUsers[it.UserID] || !strings.HasPrefix(it.Secret, "sk-rm-") || it.SubscriptionID == "" {
			t.Fatalf("invalid batch item: %+v", it)
		}
		seenUsers[it.UserID] = true
	}
	// Spot-check first minted key works live on GET /v1/entitlements and tier is bound.
	doBearerJSON(t, srv, bp.Items[0].Secret, http.MethodGet, "/v1/entitlements", nil, http.StatusOK)
	if eff, err := st.ResolveEffectiveUserLimits(ctx, bp.Items[0].UserID); err != nil || eff.TierID != tier.ID {
		t.Fatalf("batch item tier mismatch: %+v err=%v", eff, err)
	}

	// Re-submitting with the same source_ref_prefix must roll back with 409 Conflict and zero new users.
	usersAfterBatch := countTableRows(t, st, "users")
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/subscriptions/batch-provision", map[string]any{
		"plan_id":           plan.ID,
		"count":             20,
		"source_ref_prefix": "batch_20261229",
	}, http.StatusConflict)
	if countTableRows(t, st, "users") != usersAfterBatch {
		t.Fatal("duplicate batch-provision did not roll back users")
	}

	// Verify summary audit row exists and contains zero raw secrets.
	logs, err := st.ListAuditLogs(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := false
	for _, entry := range logs {
		if entry.Action == "subscription.batch_provision" {
			foundAudit = true
			if entry.ActorID != "system:storefront_token" {
				t.Fatalf("expected storefront actor, got %s", entry.ActorID)
			}
			for _, it := range bp.Items {
				if strings.Contains(string(entry.Detail), it.Secret) {
					t.Fatalf("batch audit leaked secret %s", it.Secret)
				}
			}
		}
	}
	if !foundAudit {
		t.Fatal("missing subscription.batch_provision audit entry")
	}
}

func TestStorefrontAPITokenScopeAndAntiEscalation(t *testing.T) {
	srv, _ := openHeadlessTestServer(t)
	ctx := t.Context()

	adminUser, err := srv.AuthService().CreateUser(ctx, "root-admin@example.test", "AdminPass123!", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	adminKey, _, err := srv.AuthService().CreateAPIKey(ctx, adminUser.ID, "adm-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	stdUser, err := srv.AuthService().CreateUser(ctx, "customer@example.test", "UserPass123!", domain.RoleUser, 0)
	if err != nil {
		t.Fatal(err)
	}
	stdKey, _, err := srv.AuthService().CreateAPIKey(ctx, stdUser.ID, "std-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Unknown Bearer token -> 401.
	doBearerJSON(t, srv, "totally-wrong-token-01234567890123456789", http.MethodGet, "/api/v1/admin/plans", nil, http.StatusUnauthorized)

	// Storefront token IS allowed on read-only plans/tiers & user-scoped key management.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/plans", nil, http.StatusOK)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/tiers", nil, http.StatusOK)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/keys?user_id="+stdUser.ID, nil, http.StatusOK)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/keys/"+stdKey.ID+"/status", map[string]any{"status": "disabled"}, http.StatusOK)

	// Storefront token MUST be blocked (403) from privileged admin surfaces.
	deniedRoutes := [][2]string{
		{http.MethodGet, "/api/v1/admin/providers"},
		{http.MethodGet, "/api/v1/admin/models"},
		{http.MethodGet, "/api/v1/admin/proxies"},
		{http.MethodGet, "/api/v1/admin/settings"},
		{http.MethodGet, "/api/v1/admin/audit-logs"},
		{http.MethodGet, "/api/v1/admin/analytics/margin"},
		{http.MethodGet, "/api/v1/admin/ops/backups"},
		{http.MethodGet, "/api/v1/admin/users"},
		{http.MethodGet, "/api/v1/admin/users/" + stdUser.ID},
		{http.MethodPost, "/api/v1/admin/users/" + stdUser.ID + "/adjust"},
		{http.MethodPost, "/api/v1/admin/users/" + stdUser.ID + "/reset-password"},
		{http.MethodPut, "/api/v1/admin/users/" + stdUser.ID + "/status"},
		{http.MethodPost, "/api/v1/admin/plans"},
		{http.MethodPost, "/api/v1/admin/tiers"},
		{http.MethodPost, "/api/v1/admin/redeem-batches"},
	}
	for _, rt := range deniedRoutes {
		doBearerJSON(t, srv, testHeadlessStorefrontToken, rt[0], rt[1], map[string]any{}, http.StatusForbidden)
	}

	// Anti-privilege-escalation checks on storefront-reachable routes.
	// 1) Cannot create admin user or mint initial wallet balance.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users",
		map[string]any{"email": "pwn@example.test", "password": "Password123!", "role": "admin"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users",
		map[string]any{"email": "free@example.test", "password": "Password123!", "balance_micro": 1000}, http.StatusForbidden)

	// 2) Cannot inspect, grant, redeem, or modify tier on admin users, or enable bypass_rate_limits.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/users/"+adminUser.ID+"/entitlements", nil, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+adminUser.ID+"/subscriptions",
		map[string]any{"plan_id": "pln_any"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/users/"+adminUser.ID+"/redeem",
		map[string]any{"code": "RMX-0000-0000-0000-0000"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/users/"+adminUser.ID+"/tier",
		map[string]any{"tier_id": "tier_default"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/users/"+stdUser.ID+"/tier",
		map[string]any{"tier_id": "tier_default", "bypass_rate_limits": true}, http.StatusForbidden)

	// 3) Cannot list all keys without user_id, or touch admin keys.
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/keys", nil, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodGet, "/api/v1/admin/keys?user_id="+adminUser.ID, nil, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPost, "/api/v1/admin/keys",
		map[string]any{"user_id": adminUser.ID, "name": "evil"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/keys/"+adminKey.ID,
		map[string]any{"name": "pwn"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodPut, "/api/v1/admin/keys/"+adminKey.ID+"/status",
		map[string]any{"status": "disabled"}, http.StatusForbidden)
	doBearerJSON(t, srv, testHeadlessStorefrontToken, http.MethodDelete, "/api/v1/admin/keys/"+adminKey.ID, nil, http.StatusForbidden)

	// Full admin token still works on privileged routes.
	doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodGet, "/api/v1/admin/providers", nil, http.StatusOK)
	doBearerJSON(t, srv, testHeadlessAdminToken, http.MethodGet, "/api/v1/admin/keys", nil, http.StatusOK)
}
