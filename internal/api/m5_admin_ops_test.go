package api

import (
	"crypto/rand"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func m5Call(t *testing.T, srv *Server, method, path, body, token, csrf string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func m5Decode(t *testing.T, raw string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		t.Fatalf("decode json: %v body=%s", err, raw)
	}
}

func m5ReadWindows(t *testing.T, st *store.Store, subID string) map[string][2]int64 {
	t.Helper()
	rows, err := st.SQLDB().QueryContext(t.Context(),
		`SELECT window_kind, used_micro, held_micro FROM subscription_window_usage WHERE user_subscription_id = ?`, subID)
	if err != nil {
		t.Fatalf("query window usage: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][2]int64{}
	for rows.Next() {
		var kind string
		var used, held int64
		if err := rows.Scan(&kind, &used, &held); err != nil {
			t.Fatalf("scan window usage: %v", err)
		}
		out[kind] = [2]int64{used, held}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate window usage: %v", err)
	}
	return out
}

func TestM5ResetQuotaNeverTouchesHeldMicro(t *testing.T) {
	ctx := t.Context()
	srv, st, admin := m5NewAdminCaller(t)

	user, err := srv.AuthService().CreateUser(ctx, "m5-reset@example.test", rand.Text()+"U1!", domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	key, _, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "reset-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	var plan domain.SubscriptionPlan
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/plans", m5JSON(t, map[string]any{
		"name":           "M5 Reset Plan",
		"price_micro":    0,
		"duration_days":  30,
		"quota_5h_micro": 10_000_000,
		"quota_7d_micro": 50_000_000,
		"model_scope":    []string{"*"},
	}), http.StatusCreated), &plan)

	var sub domain.UserSubscription
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/users/"+user.ID+"/subscriptions",
		m5JSON(t, map[string]any{"plan_id": plan.ID}), http.StatusCreated), &sub)

	// Create an in-flight subscription hold (held_micro > 0) and settled usage (used_micro > 0).
	if _, err := st.HoldBalance(ctx, store.HoldRequest{
		RequestID: "req_m5_reset_hold", UserID: user.ID, APIKeyID: key.ID, ModelID: "m5-reset-model", HoldMicro: 1_000_000,
	}); err != nil {
		t.Fatalf("hold in-flight: %v", err)
	}
	if _, err := st.HoldBalance(ctx, store.HoldRequest{
		RequestID: "req_m5_reset_used", UserID: user.ID, APIKeyID: key.ID, ModelID: "m5-reset-model", HoldMicro: 1_000_000,
	}); err != nil {
		t.Fatalf("hold settled seed: %v", err)
	}
	if _, err := st.SettleHold(ctx, "req_m5_reset_used", 750_000, "seed settled usage"); err != nil {
		t.Fatalf("settle seed usage: %v", err)
	}
	windows := m5ReadWindows(t, st, sub.ID)
	for _, kind := range []string{"5h", "7d"} {
		if windows[kind] != [2]int64{750_000, 1_000_000} {
			t.Fatalf("initial %s window = %+v, want used=750000 held=1000000", kind, windows[kind])
		}
	}

	var resetResp struct {
		OK           bool  `json:"ok"`
		RowsAffected int64 `json:"rows_affected"`
	}
	raw := admin.do(http.MethodPost, "/api/v1/admin/subscriptions/"+sub.ID+"/reset-quota", "", http.StatusOK)
	m5Decode(t, raw, &resetResp)
	if !resetResp.OK || resetResp.RowsAffected != 2 {
		t.Fatalf("reset response = %+v, want ok=true rows_affected=2", resetResp)
	}
	windows = m5ReadWindows(t, st, sub.ID)
	for _, kind := range []string{"5h", "7d"} {
		if windows[kind] != [2]int64{0, 1_000_000} {
			t.Fatalf("after reset %s window = %+v, want used=0 held=1000000 unchanged", kind, windows[kind])
		}
	}
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "subscription.reset_quota", Limit: 10})
	if err != nil || total != 1 || len(logs) != 1 || logs[0].Target != sub.ID {
		t.Fatalf("reset audit mismatch: total=%d logs=%+v err=%v", total, logs, err)
	}

	// Settling the in-flight hold after reset must apply cleanly to held_micro and used_micro.
	if _, err := st.SettleHold(ctx, "req_m5_reset_hold", 400_000, "settle after reset"); err != nil {
		t.Fatalf("settle in-flight hold after reset: %v", err)
	}
	windows = m5ReadWindows(t, st, sub.ID)
	for _, kind := range []string{"5h", "7d"} {
		if windows[kind] != [2]int64{400_000, 0} {
			t.Fatalf("after post-reset settle %s window = %+v, want used=400000 held=0", kind, windows[kind])
		}
	}

	// Fresh subscription with no window usage rows: reset must be an idempotent 0-row success.
	freshUser, err := srv.AuthService().CreateUser(ctx, "m5-reset-fresh@example.test", rand.Text()+"U1!", domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create fresh user: %v", err)
	}
	var freshSub domain.UserSubscription
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/users/"+freshUser.ID+"/subscriptions",
		m5JSON(t, map[string]any{"plan_id": plan.ID}), http.StatusCreated), &freshSub)
	resetResp = struct {
		OK           bool  `json:"ok"`
		RowsAffected int64 `json:"rows_affected"`
	}{}
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/subscriptions/"+freshSub.ID+"/reset-quota", "", http.StatusOK), &resetResp)
	if !resetResp.OK || resetResp.RowsAffected != 0 {
		t.Fatalf("fresh subscription reset = %+v, want ok=true rows_affected=0", resetResp)
	}
}

func TestM5DisableUserRejectsSelfAndPurgesSessionsAtomically(t *testing.T) {
	ctx := t.Context()
	srv, st, admin := m5NewAdminCaller(t)
	adminUser, err := st.GetUserByEmail(ctx, "m5-admin@example.test")
	if err != nil {
		t.Fatalf("load admin: %v", err)
	}

	admin.do(http.MethodPut, "/api/v1/admin/users/"+adminUser.ID+"/status", `{"status":"disabled"}`, http.StatusBadRequest)
	admin.do(http.MethodGet, "/api/v1/auth/me", "", http.StatusOK)

	pass := rand.Text() + "U2!"
	user, err := srv.AuthService().CreateUser(ctx, "m5-disable@example.test", pass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create target user: %v", err)
	}
	_, tok1, _, err := srv.AuthService().Login(ctx, user.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login user session 1: %v", err)
	}
	_, tok2, _, err := srv.AuthService().Login(ctx, user.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login user session 2: %v", err)
	}
	_, rawKey, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "disable-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create user key: %v", err)
	}
	keyReq := httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	keyReq.Header.Set("Authorization", "Bearer "+rawKey)
	keyRec := httptest.NewRecorder()
	srv.ServeHTTP(keyRec, keyReq)
	if keyRec.Code != http.StatusOK {
		t.Fatalf("API key auth before disable status=%d body=%s", keyRec.Code, keyRec.Body.String())
	}

	var statusResp struct {
		User            domain.User `json:"user"`
		RevokedSessions int64       `json:"revoked_sessions"`
	}
	m5Decode(t, admin.do(http.MethodPut, "/api/v1/admin/users/"+user.ID+"/status", `{"status":"disabled"}`, http.StatusOK), &statusResp)
	if statusResp.RevokedSessions != 2 || statusResp.User.Status != "disabled" {
		t.Fatalf("disable response = %+v, want revoked_sessions=2 status=disabled", statusResp)
	}
	for _, tok := range []string{tok1, tok2} {
		m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", tok, "", http.StatusUnauthorized)
	}
	keyReq = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
	keyReq.Header.Set("Authorization", "Bearer "+rawKey)
	keyRec = httptest.NewRecorder()
	srv.ServeHTTP(keyRec, keyReq)
	if keyRec.Code == http.StatusOK || (keyRec.Code != http.StatusForbidden && keyRec.Code != http.StatusUnauthorized) {
		t.Fatalf("API key auth after disable status=%d body=%s, want 401/403", keyRec.Code, keyRec.Body.String())
	}
	var sessCount int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE user_id = ?`, user.ID).Scan(&sessCount); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessCount != 0 {
		t.Fatalf("sessions remaining = %d, want 0", sessCount)
	}
	logs, total, err := st.ListAuditLogsFiltered(ctx, domain.AuditLogFilter{Action: "user.status.update", Limit: 10})
	if err != nil || total < 1 {
		t.Fatalf("audit lookup failed: total=%d err=%v", total, err)
	}
	found := false
	for _, entry := range logs {
		if entry.Target != user.ID {
			continue
		}
		var detail map[string]any
		m5Decode(t, string(entry.Detail), &detail)
		if detail["status"] == "disabled" && detail["revoked_sessions"] == float64(2) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing user.status.update audit with revoked_sessions=2: %+v", logs)
	}
}

func TestM5AdminChangePasswordPurgesSiblingSessions(t *testing.T) {
	ctx := t.Context()
	srv, st := openM1TestServer(t)
	const oldPass = "OldPassword123!"
	admin, err := srv.AuthService().CreateUser(ctx, "m5-pass-admin@example.test", oldPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	_, tokenA, sessA, err := srv.AuthService().Login(ctx, admin.Email, oldPass, "127.0.0.1", "test-a")
	if err != nil {
		t.Fatalf("login A: %v", err)
	}
	_, tokenB, _, err := srv.AuthService().Login(ctx, admin.Email, oldPass, "127.0.0.1", "test-b")
	if err != nil {
		t.Fatalf("login B: %v", err)
	}
	const passwordPath = "/api/v1/admin/auth/password"
	m5Call(t, srv, http.MethodPut, passwordPath,
		`{"current_password":"OldPassword123!","new_password":"short"}`, tokenA, sessA.CSRFToken, http.StatusBadRequest)
	m5Call(t, srv, http.MethodPut, passwordPath,
		`{"current_password":"WrongPassword123!","new_password":"NewStrongPass123!"}`, tokenA, sessA.CSRFToken, http.StatusUnauthorized)
	var pwResp struct {
		OK              bool  `json:"ok"`
		RevokedSessions int64 `json:"revoked_sessions"`
	}
	m5Decode(t, m5Call(t, srv, http.MethodPut, passwordPath,
		`{"current_password":"OldPassword123!","new_password":"NewStrongPass123!"}`, tokenA, sessA.CSRFToken, http.StatusOK).Body.String(), &pwResp)
	if !pwResp.OK || pwResp.RevokedSessions != 1 {
		t.Fatalf("password response = %+v, want ok=true revoked_sessions=1", pwResp)
	}
	m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", tokenA, "", http.StatusOK)
	m5Call(t, srv, http.MethodGet, "/api/v1/auth/me", "", tokenB, "", http.StatusUnauthorized)
	var sessCount int
	if err := st.SQLDB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE user_id = ?`, admin.ID).Scan(&sessCount); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessCount != 1 {
		t.Fatalf("sessions remaining = %d, want 1 (current session only)", sessCount)
	}
	if _, _, _, err := srv.AuthService().Login(ctx, admin.Email, oldPass, "127.0.0.1", "test"); err == nil {
		t.Fatal("old password login unexpectedly succeeded")
	}
	if _, _, _, err := srv.AuthService().Login(ctx, admin.Email, "NewStrongPass123!", "127.0.0.1", "test"); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}
}

func TestM5ProxyTestRejectsUserURLAndScrubsCredentials(t *testing.T) {
	ctx := t.Context()
	var probeHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			probeHits.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxySrv.Close()
	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyHost, proxyPortStr, err := net.SplitHostPort(proxyURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	proxyPort, _ := strconv.Atoi(proxyPortStr)

	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-key-m5-proxy"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, fstest.MapFS{}, "0.2.0-m5-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}),
		WithProxyProbeURLForTest("http://probe.example.test/generate_204"),
	)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	pass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "m5-proxy-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, sess, err := srv.AuthService().Login(ctx, admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	callAdmin := func(method, path, body string, want int) *httptest.ResponseRecorder {
		return m5Call(t, srv, method, path, body, token, sess.CSRFToken, want)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	var secretProxy domain.EgressProxy
	m5Decode(t, callAdmin(http.MethodPost, "/api/v1/admin/proxies", m5JSON(t, map[string]any{
		"name": "secret-unreachable", "protocol": "http", "host": "127.0.0.1", "port": closedPort,
		"username": "proxy-secret-user", "password": "super-secret-proxy-pass", "enabled": true,
	}), http.StatusCreated).Body.String(), &secretProxy)
	var localProxy domain.EgressProxy
	m5Decode(t, callAdmin(http.MethodPost, "/api/v1/admin/proxies", m5JSON(t, map[string]any{
		"name": "local-http-proxy", "protocol": "http", "host": proxyHost, "port": proxyPort,
		"password": "local-secret-pass", "enabled": true,
	}), http.StatusCreated).Body.String(), &localProxy)

	callAdmin(http.MethodPost, "/api/v1/admin/proxies/"+secretProxy.ID+"/test",
		`{"url":"http://169.254.169.254/latest"}`, http.StatusBadRequest)
	callAdmin(http.MethodPost, "/api/v1/admin/proxies/"+secretProxy.ID+"/test",
		`{"target":"http://169.254.169.254/latest"}`, http.StatusBadRequest)

	failRec := callAdmin(http.MethodPost, "/api/v1/admin/proxies/"+secretProxy.ID+"/test", "", http.StatusOK)
	if strings.Contains(failRec.Body.String(), "super-secret-proxy-pass") ||
		strings.Contains(failRec.Body.String(), "proxy-secret-user") {
		t.Fatalf("proxy test response leaked credentials: %s", failRec.Body.String())
	}
	var failResult domain.ProxyTestResult
	m5Decode(t, failRec.Body.String(), &failResult)
	if failResult.OK || failResult.Error == "" || failResult.StatusCode != 0 {
		t.Fatalf("unreachable proxy result = %+v, want ok=false status=0 with scrubbed error", failResult)
	}

	okRec := callAdmin(http.MethodPost, "/api/v1/admin/proxies/"+localProxy.ID+"/test", "{}", http.StatusOK)
	var okResult domain.ProxyTestResult
	m5Decode(t, okRec.Body.String(), &okResult)
	if !okResult.OK || okResult.StatusCode != http.StatusNoContent {
		t.Fatalf("local proxy result = %+v, want ok=true status=204", okResult)
	}
	if probeHits.Load() != 1 {
		t.Fatalf("probe HEAD hits = %d, want 1", probeHits.Load())
	}
}

func TestM5DashboardUsageUserDetailOrdersAnnouncementsAudit(t *testing.T) {
	ctx := t.Context()
	srv, st, admin := m5NewAdminCaller(t)
	adminUser, err := st.GetUserByEmail(ctx, "m5-admin@example.test")
	if err != nil {
		t.Fatalf("load admin: %v", err)
	}
	admin.do(http.MethodPut, "/api/v1/admin/settings",
		`{"revision":0,"base_currency":"CNY","margin_floor_bps":150,"sync_fx":false}`, http.StatusOK)

	p1, err := st.CreateProvider(ctx, domain.Provider{
		Name: "M5 Provider Alpha", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://alpha.example.test", APIKey: "sk-alpha", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.CreateProvider(ctx, domain.Provider{
		Name: "M5 Provider Beta", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://beta.example.test", APIKey: "sk-beta", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	circuitUntil := time.Now().UTC().Add(time.Hour)
	if err := st.RecordProviderHealth(ctx, p1.ID, "open", "circuit test", &circuitUntil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "m5-alert-model", DisplayName: "M5 Alert Model", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, RoutingStrategy: domain.RoutingFailover,
		BillingMode: domain.BillingPerCall, FixedMicro: 1_000_000, MinHoldMicro: 1_000_000, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "m5-alert-model", ProviderID: p2.ID, UpstreamModel: "alert-up",
		Priority: 10, Weight: 100, Enabled: true,
		CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":2000000}]}]}`,
	}); err != nil {
		t.Fatal(err)
	}

	customer, err := srv.AuthService().CreateUser(ctx, "m5-customer@example.test", rand.Text()+"U1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	apiKey, _, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "m5-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const reqID = "req_m5_usage_1"
	if _, err := st.HoldBalance(ctx, store.HoldRequest{
		RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: "m5-alert-model",
		HoldMicro: 1_000_000, ForceWallet: true,
	}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []domain.SupplierAttempt{
		{RequestID: reqID, Attempt: 1, RouteID: "route-m5-a", ProviderID: p1.ID, Revision: 1, Currency: domain.CNY, Snapshot: "{}"},
		{RequestID: reqID, Attempt: 2, RouteID: "route-m5-b", ProviderID: p2.ID, Revision: 1, Currency: domain.CNY, Snapshot: "{}"},
	} {
		if err := st.StartAttempt(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	rec := domain.UsageRecord{
		RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: "m5-alert-model",
		ProviderID: p2.ID, RouteID: "route-m5-b", UpstreamModel: "alert-up",
		Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
		InputTokens: 100, OutputTokens: 50, ChargeMicro: 1_200_000, StatusCode: 200,
		EstimatedFields: []string{},
	}
	if err := st.FinalizePurchase(ctx, rec, false, &domain.SupplierCost{
		Attempt: 2, OriginalMicro: 500_000, CostMicro: 500_000,
	}); err != nil {
		t.Fatalf("finalize usage: %v", err)
	}

	var usageResp struct {
		Data    []domain.AdminUsageItem `json:"data"`
		Summary domain.UsageSummary     `json:"summary"`
		Total   int64                   `json:"total"`
		Limit   int                     `json:"limit"`
		Offset  int                     `json:"offset"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/usage?days=7&limit=10&offset=0&model_id=m5-alert-model&status=ok", "", http.StatusOK), &usageResp)
	if usageResp.Total != 1 || len(usageResp.Data) != 1 || usageResp.Data[0].RequestID != reqID ||
		usageResp.Data[0].SettledCostMicro != 500_000 || usageResp.Data[0].ProfitMicro != 700_000 {
		t.Fatalf("usage list mismatch: %+v", usageResp)
	}
	if usageResp.Summary.Requests != 1 || usageResp.Summary.Errors != 0 || usageResp.Summary.InputTokens != 100 ||
		usageResp.Summary.OutputTokens != 50 || usageResp.Summary.ChargeMicro != 1_200_000 {
		t.Fatalf("usage summary mismatch: %+v", usageResp.Summary)
	}

	var detailResp struct {
		Record           domain.AdminUsageItem             `json:"record"`
		Attempts         []domain.AdminSupplierAttemptView `json:"attempts"`
		RevenueMicro     int64                             `json:"revenue_micro"`
		SettledCostMicro int64                             `json:"settled_cost_micro"`
		ProfitMicro      int64                             `json:"profit_micro"`
		MarginBPS        int64                             `json:"margin_bps"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/usage/"+reqID, "", http.StatusOK), &detailResp)
	if detailResp.Record.RequestID != reqID || detailResp.Record.SettledCostMicro != 500_000 || detailResp.Record.ProfitMicro != 700_000 {
		t.Fatalf("usage detail record mismatch: %+v", detailResp.Record)
	}
	if len(detailResp.Attempts) != 2 {
		t.Fatalf("attempts = %+v, want 2", detailResp.Attempts)
	}
	a1, a2 := detailResp.Attempts[0], detailResp.Attempts[1]
	if a1.Attempt != 1 || a1.Status != "unknown" || a1.ProviderName != p1.Name || a1.RouteID != "route-m5-a" {
		t.Fatalf("attempt 1 mismatch: %+v", a1)
	}
	if a2.Attempt != 2 || a2.Status != "settled" || a2.ProviderName != p2.Name || a2.RouteID != "route-m5-b" ||
		a2.CostMicro != 500_000 || a2.OriginalMicro != 500_000 || a2.Currency != domain.CNY {
		t.Fatalf("attempt 2 mismatch: %+v", a2)
	}
	if detailResp.RevenueMicro != 1_200_000 || detailResp.SettledCostMicro != 500_000 ||
		detailResp.ProfitMicro != 700_000 || detailResp.MarginBPS != 5833 {
		t.Fatalf("usage detail margin mismatch: %+v", detailResp)
	}

	type userDetailPayload struct {
		User    domain.User `json:"user"`
		Balance struct {
			BalanceMicro int64 `json:"balance_micro"`
			HeldMicro    int64 `json:"held_micro"`
			DebtMicro    int64 `json:"debt_micro"`
		} `json:"balance"`
		ExplicitOverride *domain.UserTierOverride      `json:"explicit_override"`
		EffectiveTier    domain.AccessTier             `json:"effective_tier"`
		EffectiveLimits  domain.EffectiveUserLimits    `json:"effective_limits"`
		Keys             []domain.APIKey               `json:"keys"`
		Subscriptions    []domain.AdminSubscriptionRow `json:"subscriptions"`
		RecentLedger     []domain.LedgerEntryView      `json:"recent_ledger"`
		RecentUsage      []domain.AdminUsageItem       `json:"recent_usage"`
	}
	var uDetail userDetailPayload
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/users/"+customer.ID, "", http.StatusOK), &uDetail)
	if uDetail.User.ID != customer.ID || uDetail.ExplicitOverride != nil || uDetail.EffectiveTier.ID == "" ||
		uDetail.EffectiveLimits.TierID != uDetail.EffectiveTier.ID || len(uDetail.Keys) < 1 ||
		len(uDetail.RecentLedger) < 1 || len(uDetail.RecentUsage) != 1 || uDetail.RecentUsage[0].RequestID != reqID {
		t.Fatalf("user detail before override mismatch: %+v", uDetail)
	}
	admin.do(http.MethodPut, "/api/v1/admin/users/"+customer.ID+"/tier",
		m5JSON(t, map[string]any{"tier_id": uDetail.EffectiveTier.ID, "rpm_limit_override": 999}), http.StatusOK)
	uDetail = userDetailPayload{}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/users/"+customer.ID, "", http.StatusOK), &uDetail)
	if uDetail.ExplicitOverride == nil || uDetail.ExplicitOverride.RPMLimitOverride == nil ||
		*uDetail.ExplicitOverride.RPMLimitOverride != 999 || uDetail.EffectiveLimits.RPMLimit != 999 ||
		uDetail.EffectiveTier.ID == "" {
		t.Fatalf("user detail after override mismatch: %+v", uDetail)
	}

	// Announcements CRUD.
	var annList struct {
		Data []domain.Announcement `json:"data"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/announcements", "", http.StatusOK), &annList)
	if len(annList.Data) != 0 {
		t.Fatalf("expected empty announcements, got %+v", annList.Data)
	}
	var ann domain.Announcement
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/announcements", m5JSON(t, map[string]any{
		"title": "Scheduled maintenance", "body": "Brief restart", "level": "warning",
		"pinned": true, "enabled": true,
		"starts_at": "2026-01-01T00:00:00Z", "ends_at": "2027-01-01T00:00:00Z",
	}), http.StatusCreated), &ann)
	if ann.ID == "" || ann.CreatedBy == "" || ann.Level != "warning" || !ann.Pinned || !ann.Enabled ||
		ann.StartsAt == nil || ann.EndsAt == nil {
		t.Fatalf("created announcement mismatch: %+v", ann)
	}
	annList = struct {
		Data []domain.Announcement `json:"data"`
	}{}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/announcements", "", http.StatusOK), &annList)
	if len(annList.Data) != 1 || annList.Data[0].ID != ann.ID {
		t.Fatalf("announcement list mismatch: %+v", annList.Data)
	}
	var updatedAnn domain.Announcement
	m5Decode(t, admin.do(http.MethodPut, "/api/v1/admin/announcements/"+ann.ID, m5JSON(t, map[string]any{
		"title": "Maintenance complete", "body": "All clear", "level": "critical",
		"pinned": false, "enabled": false,
	}), http.StatusOK), &updatedAnn)
	if updatedAnn.ID != ann.ID || updatedAnn.Title != "Maintenance complete" || updatedAnn.Level != "critical" ||
		updatedAnn.Pinned || updatedAnn.Enabled || updatedAnn.CreatedBy != ann.CreatedBy {
		t.Fatalf("updated announcement mismatch: %+v", updatedAnn)
	}
	admin.do(http.MethodDelete, "/api/v1/admin/announcements/"+ann.ID, "", http.StatusOK)
	annList = struct {
		Data []domain.Announcement `json:"data"`
	}{}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/announcements", "", http.StatusOK), &annList)
	if len(annList.Data) != 0 {
		t.Fatalf("announcement not deleted: %+v", annList.Data)
	}

	// Billing: plan, subscription list/extend/revoke, and orders.
	var plan domain.SubscriptionPlan
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/plans", m5JSON(t, map[string]any{
		"name": "M5 Billing Plan", "price_micro": 10_000_000, "duration_days": 30,
		"quota_5h_micro": 5_000_000, "quota_7d_micro": 20_000_000, "model_scope": []string{"*"},
	}), http.StatusCreated), &plan)
	var sub domain.UserSubscription
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/users/"+customer.ID+"/subscriptions",
		m5JSON(t, map[string]any{"plan_id": plan.ID}), http.StatusCreated), &sub)
	var subList struct {
		Data   []domain.AdminSubscriptionRow `json:"data"`
		Total  int64                         `json:"total"`
		Limit  int                           `json:"limit"`
		Offset int                           `json:"offset"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/subscriptions?user_id="+customer.ID+"&status=active&limit=10&offset=0", "", http.StatusOK), &subList)
	if subList.Total != 1 || len(subList.Data) != 1 || subList.Data[0].ID != sub.ID ||
		subList.Data[0].UserEmail != customer.Email || subList.Data[0].PlanName != "M5 Billing Plan" ||
		subList.Data[0].Window5h == nil || subList.Data[0].Window5h.LimitMicro != 5_000_000 ||
		subList.Data[0].Window7d == nil || subList.Data[0].Window7d.LimitMicro != 20_000_000 {
		t.Fatalf("subscription list mismatch: %+v", subList)
	}
	prevExpires := subList.Data[0].ExpiresAt
	var extended domain.UserSubscription
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/subscriptions/"+sub.ID+"/extend",
		`{"extend_days":5}`, http.StatusOK), &extended)
	diff := extended.ExpiresAt.Sub(prevExpires)
	if diff < 5*24*time.Hour-time.Second || diff > 5*24*time.Hour+time.Second {
		t.Fatalf("extended expires diff = %v, want 120h", diff)
	}
	var revoked domain.UserSubscription
	m5Decode(t, admin.do(http.MethodPost, "/api/v1/admin/subscriptions/"+sub.ID+"/revoke",
		`{"reason":"m5 test revoke"}`, http.StatusOK), &revoked)
	if revoked.Status != "cancelled" {
		t.Fatalf("revoked status = %q, want cancelled", revoked.Status)
	}
	admin.do(http.MethodPost, "/api/v1/admin/subscriptions/"+sub.ID+"/extend", `{"extend_days":1}`, http.StatusConflict)
	subList = struct {
		Data   []domain.AdminSubscriptionRow `json:"data"`
		Total  int64                         `json:"total"`
		Limit  int                           `json:"limit"`
		Offset int                           `json:"offset"`
	}{}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/subscriptions?status=cancelled", "", http.StatusOK), &subList)
	if subList.Total < 1 || len(subList.Data) < 1 || subList.Data[0].ID != sub.ID {
		t.Fatalf("cancelled subscription list mismatch: %+v", subList)
	}

	order, err := st.CreatePaymentOrder(ctx, domain.PaymentOrder{
		UserID: customer.ID, Kind: "topup", AmountMicro: 5_000_000, Currency: domain.CNY,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetPaymentOrderCheckout(ctx, order.ID, "pmx_ref_m5", "https://pay.example.test/checkout/1"); err != nil {
		t.Fatal(err)
	}
	var orderList struct {
		Data   []domain.AdminOrderRow `json:"data"`
		Total  int64                  `json:"total"`
		Limit  int                    `json:"limit"`
		Offset int                    `json:"offset"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/orders?user_id="+customer.ID+"&status=pending&kind=topup&limit=5&offset=0", "", http.StatusOK), &orderList)
	if orderList.Total != 1 || len(orderList.Data) != 1 || orderList.Data[0].ID != order.ID ||
		orderList.Data[0].UserEmail != customer.Email || orderList.Data[0].PaymuxOrderID != "pmx_ref_m5" ||
		orderList.Data[0].CheckoutURL != "https://pay.example.test/checkout/1" ||
		orderList.Data[0].AmountMicro != 5_000_000 || orderList.Data[0].Currency != domain.CNY ||
		orderList.Data[0].PlanID != nil || orderList.Data[0].PaidAt != nil {
		t.Fatalf("order list mismatch: %+v", orderList)
	}

	// Filtered audit logs.
	var auditResp struct {
		Total  int64               `json:"total"`
		Limit  int                 `json:"limit"`
		Offset int                 `json:"offset"`
		Data   []domain.AuditEntry `json:"data"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/audit-logs?action=announcement.create&actor="+adminUser.ID+"&limit=10&offset=0", "", http.StatusOK), &auditResp)
	if auditResp.Total < 1 || auditResp.Limit != 10 || auditResp.Offset != 0 || len(auditResp.Data) < 1 ||
		auditResp.Data[0].Action != "announcement.create" || auditResp.Data[0].ActorID != adminUser.ID {
		t.Fatalf("audit log filter mismatch: %+v", auditResp)
	}
	auditResp = struct {
		Total  int64               `json:"total"`
		Limit  int                 `json:"limit"`
		Offset int                 `json:"offset"`
		Data   []domain.AuditEntry `json:"data"`
	}{}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/audit-logs?action=announcement.create&actor="+customer.ID, "", http.StatusOK), &auditResp)
	if auditResp.Total != 0 || len(auditResp.Data) != 0 {
		t.Fatalf("audit actor filter leaked rows: %+v", auditResp)
	}

	// Dashboard aggregation and live alerts.
	var dash struct {
		Health struct {
			Status   string `json:"status"`
			Database string `json:"database"`
		} `json:"health"`
		BaseCurrency             domain.Currency           `json:"base_currency"`
		Last24h                  domain.DashboardWindow    `json:"last_24h"`
		Last7d                   domain.DashboardWindow    `json:"last_7d"`
		OpenCircuits             []domain.OpenCircuitView  `json:"open_circuits"`
		MarginGuardBlocks24h     int64                     `json:"margin_guard_blocks_24h"`
		MarginAlertsCount        int                       `json:"margin_alerts_count"`
		ActiveAsyncTasks         int64                     `json:"active_async_tasks"`
		ActiveUsersCount         int64                     `json:"active_users_count"`
		ActiveSubscriptionsCount int64                     `json:"active_subscriptions_count"`
		RecentAlerts             []domain.MarginRouteAlert `json:"recent_alerts"`
	}
	m5Decode(t, admin.do(http.MethodGet, "/api/v1/admin/dashboard", "", http.StatusOK), &dash)
	if dash.Health.Status != "ok" || dash.Health.Database != "sqlite" || dash.BaseCurrency != domain.CNY {
		t.Fatalf("dashboard health/currency mismatch: %+v", dash)
	}
	if dash.Last24h.Requests != 1 || dash.Last24h.Errors != 0 || dash.Last24h.RevenueMicro != 1_200_000 ||
		dash.Last24h.CostMicro != 500_000 || dash.Last24h.SettledCostMicro != 500_000 ||
		dash.Last24h.ProfitMicro != 700_000 || dash.Last24h.MarginBPS != 5833 {
		t.Fatalf("dashboard 24h stats mismatch: %+v", dash.Last24h)
	}
	if dash.Last7d.Requests != 1 || dash.Last7d.CostMicro != 500_000 || dash.Last7d.SettledCostMicro != 500_000 {
		t.Fatalf("dashboard 7d stats mismatch: %+v", dash.Last7d)
	}
	if len(dash.OpenCircuits) != 1 || dash.OpenCircuits[0].ProviderID != p1.ID ||
		dash.OpenCircuits[0].ProviderName != p1.Name || dash.MarginGuardBlocks24h != 0 || dash.ActiveAsyncTasks != 0 ||
		dash.ActiveUsersCount < 2 || dash.ActiveSubscriptionsCount != 0 {
		t.Fatalf("dashboard counters mismatch: %+v", dash)
	}
	if dash.MarginAlertsCount < 1 || len(dash.RecentAlerts) < 1 {
		t.Fatalf("dashboard alerts missing: %+v", dash)
	}
	foundAlert := false
	for _, alert := range dash.RecentAlerts {
		if alert.ModelID == "m5-alert-model" && alert.Status == "margin_inversion" {
			foundAlert = true
		}
	}
	if !foundAlert {
		t.Fatalf("dashboard recent_alerts missing margin_inversion alert: %+v", dash.RecentAlerts)
	}
}

func TestM5AdminUsageDateRangeFilter(t *testing.T) {
	ctx := t.Context()
	srv, st, admin := m5NewAdminCaller(t)
	user, err := srv.AuthService().CreateUser(ctx, "m5-date-admin@example.test", rand.Text()+"U1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	apiKey, _, err := srv.AuthService().CreateAPIKey(ctx, user.ID, "m5-date-admin-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	todayUTC := time.Now().UTC().Truncate(24 * time.Hour)
	midAt := todayUTC.AddDate(0, 0, -4).Add(12*time.Hour + 123456789*time.Nanosecond)
	seed := func(reqID string, at time.Time, input, charge int64) {
		t.Helper()
		if _, err := st.HoldBalance(ctx, store.HoldRequest{
			RequestID: reqID, UserID: user.ID, APIKeyID: apiKey.ID, ModelID: "m5-date-model",
			HoldMicro: 1_000_000, ForceWallet: true,
		}); err != nil {
			t.Fatalf("hold %s: %v", reqID, err)
		}
		rec := domain.UsageRecord{
			RequestID: reqID, UserID: user.ID, APIKeyID: apiKey.ID, ModelID: "m5-date-model",
			Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
			InputTokens: input, OutputTokens: 5, ChargeMicro: charge, StatusCode: 200,
			EstimatedFields: []string{}, CreatedAt: at,
		}
		if err := st.FinalizeUsage(ctx, rec, false); err != nil {
			t.Fatalf("finalize %s: %v", reqID, err)
		}
	}
	seed("req_m5_date_old", todayUTC.AddDate(0, 0, -10).Add(8*time.Hour), 10, 100_000)
	seed("req_m5_date_mid", midAt, 20, 200_000)
	seed("req_m5_date_today", todayUTC.Add(time.Hour+654321*time.Nanosecond), 30, 300_000)

	type usageResp struct {
		Data    []domain.AdminUsageItem `json:"data"`
		Summary domain.UsageSummary     `json:"summary"`
		Total   int64                   `json:"total"`
		Days    int                     `json:"days"`
		From    string                  `json:"from"`
		To      string                  `json:"to"`
	}
	load := func(query string, want int) usageResp {
		t.Helper()
		raw := admin.do(http.MethodGet, "/api/v1/admin/usage?"+query, "", want)
		if want != http.StatusOK {
			return usageResp{}
		}
		var resp usageResp
		m5Decode(t, raw, &resp)
		return resp
	}
	midDay := midAt.Format(time.DateOnly)

	single := load("from="+midDay+"&to="+midDay, http.StatusOK)
	if single.Total != 1 || len(single.Data) != 1 || single.Data[0].RequestID != "req_m5_date_mid" ||
		single.Summary.Requests != 1 || single.Summary.InputTokens != 20 || single.Summary.ChargeMicro != 200_000 ||
		single.From != midDay || single.To != midDay {
		t.Fatalf("admin from/to single-day filter mismatch: %+v", single)
	}
	upto := load("to="+midDay, http.StatusOK)
	if upto.Total != 2 || len(upto.Data) != 2 || upto.Summary.Requests != 2 || upto.Summary.ChargeMicro != 300_000 {
		t.Fatalf("admin to-only filter mismatch: %+v", upto)
	}
	for _, item := range upto.Data {
		if item.RequestID == "req_m5_date_today" {
			t.Fatalf("admin to-only filter included newer row: %+v", upto.Data)
		}
	}
	sinceOnly := load("from="+midDay, http.StatusOK)
	if sinceOnly.Total != 2 || len(sinceOnly.Data) != 2 || sinceOnly.Summary.ChargeMicro != 500_000 {
		t.Fatalf("admin from-only filter mismatch: %+v", sinceOnly)
	}
	exact := load("from="+midAt.Format(time.RFC3339Nano)+"&to="+midAt.Format(time.RFC3339Nano), http.StatusOK)
	if exact.Total != 1 || len(exact.Data) != 1 || exact.Data[0].RequestID != "req_m5_date_mid" {
		t.Fatalf("admin RFC3339 exact filter mismatch: %+v", exact)
	}
	for _, query := range []string{"from=not-a-date", "to=not-a-date"} {
		load(query, http.StatusBadRequest)
	}
	load("from=2026-12-17&to=2026-12-10", http.StatusBadRequest)
	load("from=2026-12-10&to=2026-12-10&days=0", http.StatusBadRequest)
}
