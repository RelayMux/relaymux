package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/store"
)

func openM5PortalTestServer(t *testing.T, opts ...Option) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-m5-portal",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	allOpts := []Option{WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})}
	allOpts = append(allOpts, opts...)
	srv, err := NewServer(st, fstest.MapFS{}, "0.5.0-m5-test", nil, allOpts...)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func m5PortalRequest(t *testing.T, srv *Server, method, path, body, token, csrf, remoteAddr string, headers map[string]string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	if csrf != "" {
		req.Header.Set(auth.CSRFHeaderName, csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s status=%d want=%d body=%s", method, path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func m5PortalLogin(t *testing.T, srv *Server, email, pass string) (string, string) {
	t.Helper()
	_, token, sess, err := srv.AuthService().Login(t.Context(), email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return token, sess.CSRFToken
}

func m5PortalAdmin(t *testing.T, srv *Server) (string, string) {
	t.Helper()
	pass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(t.Context(), "m5-portal-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	return m5PortalLogin(t, srv, admin.Email, pass)
}

func m5PortalSessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	return nil
}

func assertPortalFirewall(t *testing.T, endpoint string, v any) {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			if portalForbiddenKeyRe.MatchString(k) {
				t.Errorf("%s leaked forbidden JSON key %q", endpoint, k)
			}
			assertPortalFirewall(t, endpoint, child)
		}
	case []any:
		for _, child := range x {
			assertPortalFirewall(t, endpoint, child)
		}
	}
}

func TestM5SelfRegistrationDisabledByDefaultAndPerIPLimited(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t, WithRegisterRateLimitForTest(4, time.Minute))
	adminTok, adminCSRF := m5PortalAdmin(t, srv)
	const regIP = "203.0.113.10:51000"

	// 1) Disabled by default.
	rec := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"first@b.test","password":"Password123!"}`, "", "", regIP, nil, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), "registration_disabled") {
		t.Fatalf("default registration response missing registration_disabled: %s", rec.Body.String())
	}

	// 2) Enable via atomic settings endpoint and verify public config reflects it.
	m5PortalRequest(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"registration_enabled":true}}`, adminTok, adminCSRF, "", nil, http.StatusOK)
	cfgRec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/public/console-config", "", "", "", "", nil, http.StatusOK)
	if cfgRec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(cfgRec.Body.String(), `"registration_enabled":true`) {
		t.Fatalf("public console-config mismatch: headers=%v body=%s", cfgRec.Header(), cfgRec.Body.String())
	}

	// 3) Unknown fields (role/balance escalation) rejected with strict JSON decoding.
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"a@b.test","password":"Password123!","role":"admin"}`, "", "", regIP, nil, http.StatusBadRequest)
	// 4) Short password rejected with >=8 policy without touching HashPassword's min 6.
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"short@b.test","password":"short77"}`, "", "", regIP, nil, http.StatusBadRequest)

	// 5) Valid registration mints RoleUser + zero balance + HttpOnly session cookie.
	regRec := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"reg-user@b.test","password":"Password123!"}`, "", "", regIP, nil, http.StatusCreated)
	var regResp struct {
		User      domain.User `json:"user"`
		CSRFToken string      `json:"csrf_token"`
		ExpiresAt time.Time   `json:"expires_at"`
	}
	m5Decode(t, regRec.Body.String(), &regResp)
	if regResp.User.ID == "" || regResp.User.Email != "reg-user@b.test" || regResp.User.Role != domain.RoleUser ||
		regResp.User.BalanceMicro != 0 || regResp.CSRFToken == "" || regResp.ExpiresAt.IsZero() {
		t.Fatalf("registration response mismatch: %+v", regResp)
	}
	cookie := m5PortalSessionCookie(regRec)
	if cookie == nil || cookie.Value == "" || !cookie.HttpOnly {
		t.Fatalf("registration did not set HttpOnly session cookie: %+v", cookie)
	}
	sessRec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/auth/session", "", cookie.Value, "", regIP, nil, http.StatusOK)
	var sessResp struct {
		Authenticated bool        `json:"authenticated"`
		User          domain.User `json:"user"`
	}
	m5Decode(t, sessRec.Body.String(), &sessResp)
	if !sessResp.Authenticated || sessResp.User.Email != "reg-user@b.test" || sessResp.User.Role != domain.RoleUser {
		t.Fatalf("registered session cookie did not authenticate: %+v", sessResp)
	}
	stored, err := st.GetUserByEmail(ctx, "reg-user@b.test")
	if err != nil || stored.Role != domain.RoleUser || stored.BalanceMicro != 0 {
		t.Fatalf("stored registered user mismatch: %+v err=%v", stored, err)
	}

	// 6) Exceeding the per-IP limit returns 429 even with spoofed forwarded headers.
	//    A different transport RemoteAddr still has an independent bucket.
	denyRec := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"over@b.test","password":"Password123!"}`, "", "", regIP,
		map[string]string{"X-Forwarded-For": "198.51.100.77", "X-Real-IP": "198.51.100.88"}, http.StatusTooManyRequests)
	if !strings.Contains(denyRec.Body.String(), "rate_limit_exceeded") {
		t.Fatalf("rate limit response missing rate_limit_exceeded: %s", denyRec.Body.String())
	}
	retryAfter, err := strconv.Atoi(denyRec.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 {
		t.Fatalf("Retry-After = %q, want >= 1 second", denyRec.Header().Get("Retry-After"))
	}
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/register",
		`{"email":"other-ip@b.test","password":"Password123!"}`, "", "", "203.0.113.11:51000", nil, http.StatusCreated)
}

func TestM5PortalPasswordAndTOTPRoundTrip(t *testing.T) {
	ctx := t.Context()
	srv, _ := openM5PortalTestServer(t)
	now := time.Now().UTC().Truncate(30 * time.Second)
	srv.auth.SetClockForTest(func() time.Time { return now })
	const (
		email   = "m5-portal-totp@example.test"
		oldPass = "OldPassword123!"
		newPass = "NewStrongPass123!"
	)
	customer, err := srv.AuthService().CreateUser(ctx, email, oldPass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create customer: %v", err)
	}
	_, tokA, sessA, err := srv.AuthService().Login(ctx, email, oldPass, "127.0.0.1", "test-a")
	if err != nil {
		t.Fatalf("login A: %v", err)
	}
	_, tokB, _, err := srv.AuthService().Login(ctx, email, oldPass, "127.0.0.1", "test-b")
	if err != nil {
		t.Fatalf("login B: %v", err)
	}

	const pwPath = "/api/v1/portal/auth/password"
	m5PortalRequest(t, srv, http.MethodPut, pwPath,
		`{"current_password":"WrongPassword123!","new_password":"NewStrongPass123!"}`, tokA, sessA.CSRFToken, "", nil, http.StatusUnauthorized)
	m5PortalRequest(t, srv, http.MethodPut, pwPath,
		`{"current_password":"OldPassword123!","new_password":"short77"}`, tokA, sessA.CSRFToken, "", nil, http.StatusBadRequest)
	pwRec := m5PortalRequest(t, srv, http.MethodPut, pwPath,
		`{"current_password":"OldPassword123!","new_password":"NewStrongPass123!"}`, tokA, sessA.CSRFToken, "", nil, http.StatusOK)
	var pwResp struct {
		OK              bool  `json:"ok"`
		RevokedSessions int64 `json:"revoked_sessions"`
	}
	m5Decode(t, pwRec.Body.String(), &pwResp)
	if !pwResp.OK || pwResp.RevokedSessions != 1 {
		t.Fatalf("password response = %+v, want ok=true revoked_sessions=1", pwResp)
	}
	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/auth/me", "", tokB, "", "", nil, http.StatusUnauthorized)
	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/auth/me", "", tokA, "", "", nil, http.StatusOK)

	// TOTP setup -> enable -> login enforcement -> disable round trip.
	var setup struct {
		Secret     string `json:"secret"`
		OTPAuthURI string `json:"otpauth_uri"`
	}
	setupRec := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/auth/totp/setup", "", tokA, sessA.CSRFToken, "", nil, http.StatusOK)
	m5Decode(t, setupRec.Body.String(), &setup)
	if setup.Secret == "" || !strings.HasPrefix(setup.OTPAuthURI, "otpauth://totp/") {
		t.Fatalf("invalid TOTP setup response: %+v", setup)
	}
	code, err := auth.GenerateTOTPCode(setup.Secret, now)
	if err != nil {
		t.Fatalf("generate TOTP code: %v", err)
	}
	wrongCode := "xxxxxx"
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/auth/totp/enable", `{"code":"`+wrongCode+`"}`,
		tokA, sessA.CSRFToken, "", nil, http.StatusUnauthorized)
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/auth/totp/enable", `{"code":"`+code+`"}`,
		tokA, sessA.CSRFToken, "", nil, http.StatusOK)

	noTOTP := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/login",
		m5JSON(t, map[string]any{"email": email, "password": newPass}), "", "", "", nil, http.StatusUnauthorized)
	if !strings.Contains(noTOTP.Body.String(), "totp_required") {
		t.Fatalf("login without TOTP = %s, want totp_required", noTOTP.Body.String())
	}
	now = now.Add(time.Minute)
	code2, err := auth.GenerateTOTPCode(setup.Secret, now)
	if err != nil {
		t.Fatalf("generate TOTP code 2: %v", err)
	}
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/login",
		m5JSON(t, map[string]any{"email": email, "password": newPass, "totp_code": code2}), "", "", "", nil, http.StatusOK)

	now = now.Add(time.Minute)
	code3, err := auth.GenerateTOTPCode(setup.Secret, now)
	if err != nil {
		t.Fatalf("generate TOTP code 3: %v", err)
	}
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/auth/totp/disable", `{"code":"`+code3+`"}`,
		tokA, sessA.CSRFToken, "", nil, http.StatusOK)
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/auth/login",
		m5JSON(t, map[string]any{"email": customer.Email, "password": newPass}), "", "", "", nil, http.StatusOK)
}

func TestM5PortalModuleFlagsEnforcedServerSide(t *testing.T) {
	ctx := t.Context()
	srv, _ := openM5PortalTestServer(t)
	adminTok, adminCSRF := m5PortalAdmin(t, srv)
	const (
		email = "m5-module-user@example.test"
		pass  = "OldPassword123!"
	)
	if _, err := srv.AuthService().CreateUser(ctx, email, pass, domain.RoleUser, 0); err != nil {
		t.Fatalf("create user: %v", err)
	}
	userTok, userCSRF := m5PortalLogin(t, srv, email, pass)

	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/tasks", "", userTok, "", "", nil, http.StatusOK)
	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/models", "", userTok, "", "", nil, http.StatusOK)

	setRec := m5PortalRequest(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"portal_modules":{"tasks":false,"models":false}}}`, adminTok, adminCSRF, "", nil, http.StatusOK)
	var snap struct {
		ConsoleConfig domain.ConsoleConfig `json:"console_config"`
	}
	m5Decode(t, setRec.Body.String(), &snap)
	pm := snap.ConsoleConfig.PortalModules
	if pm.Tasks || pm.Models || !pm.Overview || !pm.Keys || !pm.Usage || !pm.Billing || !pm.Playground {
		t.Fatalf("portal module flags patch mismatch: %+v", pm)
	}
	for _, path := range []string{"/api/v1/portal/tasks", "/api/v1/portal/models"} {
		rec := m5PortalRequest(t, srv, http.MethodGet, path, "", userTok, "", "", nil, http.StatusForbidden)
		if !strings.Contains(rec.Body.String(), "module_disabled") {
			t.Fatalf("%s response missing module_disabled: %s", path, rec.Body.String())
		}
	}
	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/overview", "", userTok, "", "", nil, http.StatusOK)
	m5PortalRequest(t, srv, http.MethodPut, "/api/v1/portal/auth/password",
		`{"current_password":"OldPassword123!","new_password":"NewStrongPass123!"}`, userTok, userCSRF, "", nil, http.StatusOK)
}

func TestM5PortalModelsEligibilityAndUsageFilter(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t)
	adminTok, adminCSRF := m5PortalAdmin(t, srv)
	m5PortalRequest(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"revision":0,"base_currency":"CNY","margin_floor_bps":0,"sync_fx":false}`, adminTok, adminCSRF, "", nil, http.StatusOK)

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "public-model", DisplayName: "Public Model", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: 100, OutputMicroPer1M: 200, VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("seed public model: %v", err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "wl-only-model", DisplayName: "Whitelist Model", Modality: domain.ModalityLLM,
		AccessMode: domain.AccessWhitelistOnly, VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("seed whitelist model: %v", err)
	}

	const pass = "Password123!"
	customer, err := srv.AuthService().CreateUser(ctx, "m5-models-user@example.test", pass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create customer: %v", err)
	}
	userTok, _ := m5PortalLogin(t, srv, customer.Email, pass)

	type portalModelsResp struct {
		BaseCurrency domain.Currency   `json:"base_currency"`
		TierName     string            `json:"tier_name"`
		Data         []portalModelView `json:"data"`
	}
	loadModels := func() portalModelsResp {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/models", "", userTok, "", "", nil, http.StatusOK)
		var resp portalModelsResp
		m5Decode(t, rec.Body.String(), &resp)
		var raw any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode portal models raw: %v", err)
		}
		assertPortalFirewall(t, "GET /api/v1/portal/models", raw)
		byID := map[string]portalModelView{}
		for _, m := range resp.Data {
			byID[m.ID] = m
		}
		wantPublic, wantWL := true, false
		if _, ok := byID["public-model"]; !ok {
			t.Fatalf("portal models missing public-model: %+v", resp.Data)
		}
		if _, ok := byID["wl-only-model"]; !ok {
			t.Fatalf("portal models missing wl-only-model: %+v", resp.Data)
		}
		if resp.TierName == "Whitelist Explicit" {
			wantWL = true
		}
		if resp.BaseCurrency != domain.CNY || byID["public-model"].Available != wantPublic || byID["wl-only-model"].Available != wantWL {
			t.Fatalf("portal models eligibility mismatch: %+v", resp)
		}
		return resp
	}
	before := loadModels()
	if before.TierName != "Standard" {
		t.Fatalf("default tier_name = %q, want Standard", before.TierName)
	}
	tier, err := st.CreateAccessTier(ctx, domain.AccessTier{
		Slug: "wl-explicit", Name: "Whitelist Explicit", AllowedModels: []string{"*", "wl-only-model"},
		RPMLimit: 60, MaxConcurrency: 5, MaxAsyncTasks: 5,
	})
	if err != nil {
		t.Fatalf("create tier: %v", err)
	}
	if _, err := st.UpsertUserTierOverride(ctx, domain.UserTierOverride{UserID: customer.ID, TierID: tier.ID, UpdatedBy: "test"}); err != nil {
		t.Fatalf("assign tier: %v", err)
	}
	after := loadModels()
	if after.TierName != "Whitelist Explicit" {
		t.Fatalf("overridden tier_name = %q, want Whitelist Explicit", after.TierName)
	}

	// Public status uses EXISTS(route+provider) without exposing routes/providers.
	statusRec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/public/status", "", "", "", "", nil, http.StatusOK)
	var statusResp struct {
		Status    string                     `json:"status"`
		Version   string                     `json:"version"`
		CheckedAt time.Time                  `json:"checked_at"`
		Models    []domain.PublicModelStatus `json:"models"`
	}
	m5Decode(t, statusRec.Body.String(), &statusResp)
	if statusResp.Status != "ok" || statusResp.Version == "" || statusResp.CheckedAt.IsZero() || len(statusResp.Models) != 2 {
		t.Fatalf("public status mismatch: %+v", statusResp)
	}
	for _, m := range statusResp.Models {
		if m.Available {
			t.Fatalf("model %s should be unavailable without routes", m.ID)
		}
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "M5 Status Provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://status.example.test", APIKey: "sk-status", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "public-model", ProviderID: prov.ID, UpstreamModel: "status-up", Enabled: true,
	}); err != nil {
		t.Fatalf("create route: %v", err)
	}
	statusRec = m5PortalRequest(t, srv, http.MethodGet, "/api/v1/public/status", "", "", "", "", nil, http.StatusOK)
	statusResp.Models = nil
	m5Decode(t, statusRec.Body.String(), &statusResp)
	availability := map[string]bool{}
	for _, m := range statusResp.Models {
		availability[m.ID] = m.Available
	}
	if !availability["public-model"] || availability["wl-only-model"] {
		t.Fatalf("public status availability mismatch: %+v", availability)
	}
	if strings.Contains(statusRec.Body.String(), prov.ID) || strings.Contains(strings.ToLower(statusRec.Body.String()), "route") {
		t.Fatalf("public status leaked internal identifiers: %s", statusRec.Body.String())
	}

	// Seed three usage records for filtering/summary/pagination assertions.
	apiKey, _, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "m5-usage-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	now := time.Now().UTC()
	seedUsage := func(reqID, modelID string, status int, errCode string, input, output, charge int64, release bool) {
		t.Helper()
		holdMicro := int64(1_000_000)
		if release {
			holdMicro = 100_000
		}
		if _, err := st.HoldBalance(ctx, store.HoldRequest{
			RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: modelID,
			HoldMicro: holdMicro, ForceWallet: true,
		}); err != nil {
			t.Fatalf("hold %s: %v", reqID, err)
		}
		rec := domain.UsageRecord{
			RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: modelID,
			Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
			InputTokens: input, OutputTokens: output, ChargeMicro: charge,
			StatusCode: status, ErrorCode: errCode, EstimatedFields: []string{}, CreatedAt: now,
		}
		if err := st.FinalizeUsage(ctx, rec, release); err != nil {
			t.Fatalf("finalize %s: %v", reqID, err)
		}
	}
	seedUsage("req_m5_p1", "public-model", 200, "", 100, 50, 600_000, false)
	seedUsage("req_m5_p2", "public-model", 504, "timeout", 20, 0, 0, true)
	seedUsage("req_m5_p3", "wl-only-model", 200, "", 40, 10, 300_000, false)

	type usageResp struct {
		Days    int                       `json:"days"`
		Total   int64                     `json:"total"`
		Limit   int                       `json:"limit"`
		Offset  int                       `json:"offset"`
		Summary domain.PortalUsageSummary `json:"summary"`
		Data    []portalUsageView         `json:"data"`
	}
	loadUsage := func(query string, want int) usageResp {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/usage?"+query, "", userTok, "", "", nil, want)
		if want != http.StatusOK {
			return usageResp{}
		}
		var resp usageResp
		m5Decode(t, rec.Body.String(), &resp)
		var raw any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode usage raw: %v", err)
		}
		assertPortalFirewall(t, "GET /api/v1/portal/usage?"+query, raw)
		return resp
	}

	all := loadUsage("days=30", http.StatusOK)
	if all.Total != 3 || len(all.Data) != 3 || all.Summary.Requests != 3 || all.Summary.Errors != 1 ||
		all.Summary.InputTokens != 160 || all.Summary.OutputTokens != 60 || all.Summary.ChargeMicro != 900_000 {
		t.Fatalf("unfiltered usage mismatch: %+v", all)
	}
	filtered := loadUsage("days=30&model=public-model&status=ok", http.StatusOK)
	if filtered.Total != 1 || len(filtered.Data) != 1 || filtered.Data[0].RequestID != "req_m5_p1" ||
		filtered.Summary.Requests != 1 || filtered.Summary.Errors != 0 || filtered.Summary.ChargeMicro != 600_000 {
		t.Fatalf("filtered ok usage mismatch: %+v", filtered)
	}
	errs := loadUsage("days=30&status=error", http.StatusOK)
	if errs.Total != 1 || len(errs.Data) != 1 || errs.Summary.Errors != 1 || errs.Data[0].ErrorCode != "timeout" {
		t.Fatalf("error filter usage mismatch: %+v", errs)
	}
	byModel := loadUsage("days=30&model=wl-only-model", http.StatusOK)
	if byModel.Total != 1 || byModel.Summary.ChargeMicro != 300_000 || len(byModel.Data) != 1 {
		t.Fatalf("model filter usage mismatch: %+v", byModel)
	}
	paged := loadUsage("days=30&status=ok&limit=1&offset=1", http.StatusOK)
	if paged.Total != 2 || paged.Limit != 1 || paged.Offset != 1 || len(paged.Data) != 1 {
		t.Fatalf("paged usage mismatch: %+v", paged)
	}
	byKey := loadUsage("days=30&api_key_id="+apiKey.ID, http.StatusOK)
	if byKey.Total != 3 || len(byKey.Data) != 3 {
		t.Fatalf("api_key_id filter mismatch: %+v", byKey)
	}
	none := loadUsage("days=30&api_key_id=key_missing", http.StatusOK)
	if none.Total != 0 || len(none.Data) != 0 || none.Summary.Requests != 0 {
		t.Fatalf("missing key filter mismatch: %+v", none)
	}
	loadUsage("days=30&status=bogus", http.StatusBadRequest)
}

func TestM5PortalTasksMediaFreshSignedURLAndNoStorageKeyLeak(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t)
	const pass = "Password123!"
	userA, err := srv.AuthService().CreateUser(ctx, "m5-task-a@example.test", pass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	userB, err := srv.AuthService().CreateUser(ctx, "m5-task-b@example.test", pass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}
	keyA, _, err := srv.AuthService().CreateAPIKey(ctx, userA.ID, "task-key-a", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key A: %v", err)
	}
	keyB, _, err := srv.AuthService().CreateAPIKey(ctx, userB.ID, "task-key-b", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key B: %v", err)
	}
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name: "M5 Task Provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://provider.example.test", APIKey: "sk-task", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "task-model", DisplayName: "Task Model", Modality: domain.ModalityImage,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall,
		FixedMicro: 100_000, MinHoldMicro: 100_000, VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("seed task model: %v", err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: "task-model", ProviderID: prov.ID, UpstreamModel: "internal-upstream-model",
		Enabled: true, CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100000}]}]}`,
	})
	if err != nil {
		t.Fatalf("create route: %v", err)
	}
	admit := func(taskID, reqID string, user domain.User, key domain.APIKey) domain.AsyncTask {
		t.Helper()
		task, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
			Task: domain.AsyncTask{
				ID: taskID, UserID: user.ID, APIKeyID: key.ID, ModelID: "task-model",
				ProviderID: prov.ID, RouteID: route.ID, Modality: domain.ModalityImage,
				Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"x"}`, ResultJSON: "{}",
				TimeoutAt: time.Now().UTC().Add(10 * time.Minute),
			},
			Hold: store.HoldRequest{
				RequestID: reqID, UserID: user.ID, APIKeyID: key.ID, ModelID: "task-model",
				HoldMicro: 100_000, ForceWallet: true,
			},
			MaxAsyncTasks: 5,
		})
		if err != nil {
			t.Fatalf("admit task %s: %v", taskID, err)
		}
		return task
	}
	taskA := admit("tsk_portal_a", "req_portal_task_a", userA, keyA)
	taskB := admit("tsk_portal_b", "req_portal_task_b", userB, keyB)
	taskCancel := admit("tsk_portal_cancel_a", "req_portal_cancel_a", userA, keyA)

	now := time.Now().UTC()
	secretResult := m5JSON(t, map[string]any{
		"storage_key":    "secret-bucket-prefix/internal-key.png",
		"webhook_url":    "https://hooks.example.test/secret",
		"webhook_secret": "whsec_internal",
		"provider_id":    "prv_secret",
		"upstream":       "internal-upstream-node",
		"cost_micro":     123,
		"route_id":       "rte_secret",
		"proxy":          "secret-proxy",
		"margin_bps":     999,
		"output": map[string]any{
			"storage_key": "secret-bucket-prefix/nested.png",
			"url":         "/v1/media/med_portal_expired_1?exp=1&sig=old",
			"safe_note":   "keep-me",
		},
	})
	if _, err := st.SQLDB().ExecContext(ctx,
		`UPDATE async_tasks SET status = 'completed', result_json = ?, updated_at = ?, completed_at = ? WHERE id = ?`,
		secretResult, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), taskA.ID); err != nil {
		t.Fatalf("complete task A: %v", err)
	}
	createAsset := func(id, taskID, userID, storageKey string, status domain.MediaAssetStatus, expiresAt time.Time) domain.MediaAsset {
		t.Helper()
		asset, err := st.CreateMediaAsset(ctx, domain.MediaAsset{
			ID: id, TaskID: &taskID, UserID: userID, StorageKey: storageKey,
			ContentType: "image/png", SizeBytes: 2048, Status: status, ExpiresAt: expiresAt,
		})
		if err != nil {
			t.Fatalf("create asset %s: %v", id, err)
		}
		return asset
	}
	readyAsset := createAsset("med_portal_ready_1", taskA.ID, userA.ID, "secret-bucket-prefix/internal-key.png", domain.MediaReady, now.Add(2*time.Hour))
	_ = createAsset("med_portal_expired_1", taskA.ID, userA.ID, "secret-bucket-prefix/expired-key.png", domain.MediaReady, now.Add(-time.Hour))
	_ = createAsset("med_portal_staging_1", taskA.ID, userA.ID, "secret-bucket-prefix/staging-key.png", domain.MediaStaging, now.Add(2*time.Hour))
	_ = createAsset("med_portal_cross_1", taskA.ID, userB.ID, "secret-bucket-prefix/cross-user.png", domain.MediaReady, now.Add(2*time.Hour))

	tokA, csrfA := m5PortalLogin(t, srv, userA.Email, pass)
	checkBodyClean := func(label, raw string) {
		t.Helper()
		lower := strings.ToLower(raw)
		for _, forbidden := range []string{
			`"storage_key"`, "secret-bucket-prefix", `"webhook_url"`, `"webhook_secret"`,
			`"provider"`, `"upstream"`, `"cost`, `"route`, `"proxy"`, `"margin`,
			"med_portal_expired_1", "med_portal_staging_1", "med_portal_cross_1",
		} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("%s leaked forbidden content %q: %s", label, forbidden, raw)
			}
		}
	}
	checkTaskView := func(label string, view portalTaskView) {
		t.Helper()
		if view.ID != taskA.ID || view.Status != domain.TaskCompleted || view.Model != "task-model" || view.Modality != domain.ModalityImage {
			t.Fatalf("%s base task mismatch: %+v", label, view)
		}
		if len(view.Media) != 1 {
			t.Fatalf("%s media = %+v, want exactly 1 ready unexpired owner asset", label, view.Media)
		}
		item := view.Media[0]
		if item.ID != readyAsset.ID || item.ContentType != "image/png" || item.SizeBytes != 2048 ||
			!item.ExpiresAt.After(now) || !strings.HasPrefix(item.URL, "/v1/media/"+readyAsset.ID+"?") {
			t.Fatalf("%s media item mismatch: %+v", label, item)
		}
		u, err := url.Parse(item.URL)
		if err != nil || u.Path != "/v1/media/"+readyAsset.ID {
			t.Fatalf("%s signed URL unparseable: %q err=%v", label, item.URL, err)
		}
		exp, err := media.ParseExpiry(u.Query().Get("exp"))
		if err != nil {
			t.Fatalf("%s signed URL exp invalid: %v", label, err)
		}
		if err := srv.media.VerifySignature(readyAsset.ID, exp, u.Query().Get("sig")); err != nil {
			t.Fatalf("%s fresh signed URL failed verification: %v", label, err)
		}
		if view.Result == nil {
			t.Fatalf("%s expected sanitized non-empty result, got nil", label)
		}
		var rawAny any
		_ = json.Unmarshal([]byte(m5JSON(t, view.Result)), &rawAny)
		assertPortalFirewall(t, label+".result", rawAny)
		out, _ := view.Result["output"].(map[string]any)
		if out == nil || out["safe_note"] != "keep-me" || len(out) != 1 {
			t.Fatalf("%s sanitized result output mismatch: %+v", label, view.Result)
		}
	}

	listRec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/tasks?limit=50", "", tokA, "", "", nil, http.StatusOK)
	checkBodyClean("GET /api/v1/portal/tasks", listRec.Body.String())
	var listResp struct {
		Data []portalTaskView `json:"data"`
	}
	m5Decode(t, listRec.Body.String(), &listResp)
	byID := map[string]portalTaskView{}
	for _, view := range listResp.Data {
		byID[view.ID] = view
	}
	if _, ok := byID[taskB.ID]; ok {
		t.Fatalf("portal task list leaked another user's task: %+v", listResp.Data)
	}
	if _, ok := byID[taskA.ID]; !ok {
		t.Fatalf("portal task list missing own task A: %+v", listResp.Data)
	}
	if _, ok := byID[taskCancel.ID]; !ok {
		t.Fatalf("portal task list missing own cancel task: %+v", listResp.Data)
	}
	checkTaskView("list task A", byID[taskA.ID])

	detailRec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/tasks/"+taskA.ID, "", tokA, "", "", nil, http.StatusOK)
	checkBodyClean("GET /api/v1/portal/tasks/{id}", detailRec.Body.String())
	var detailView portalTaskView
	m5Decode(t, detailRec.Body.String(), &detailView)
	checkTaskView("detail task A", detailView)

	m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/tasks/"+taskB.ID, "", tokA, "", "", nil, http.StatusNotFound)
	m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/tasks/"+taskB.ID+"/cancel", "", tokA, csrfA, "", nil, http.StatusNotFound)

	cancelRec := m5PortalRequest(t, srv, http.MethodPost, "/api/v1/portal/tasks/"+taskCancel.ID+"/cancel", "", tokA, csrfA, "", nil, http.StatusOK)
	checkBodyClean("POST /api/v1/portal/tasks/{id}/cancel", cancelRec.Body.String())
	var cancelled portalTaskView
	m5Decode(t, cancelRec.Body.String(), &cancelled)
	if cancelled.ID != taskCancel.ID || cancelled.Status != domain.TaskCancelled {
		t.Fatalf("cancel response mismatch: %+v", cancelled)
	}
	persisted, err := st.GetAsyncTask(ctx, taskCancel.ID, false)
	if err != nil || persisted.Status != domain.TaskCancelled {
		t.Fatalf("cancelled task not persisted: %+v err=%v", persisted, err)
	}
}

func TestM5PortalUsageDateRangeFilter(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t)
	const pass = "Password123!"
	customer, err := srv.AuthService().CreateUser(ctx, "m5-portal-date@example.test", pass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create customer: %v", err)
	}
	userTok, _ := m5PortalLogin(t, srv, customer.Email, pass)
	apiKey, _, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "m5-portal-date-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	todayUTC := time.Now().UTC().Truncate(24 * time.Hour)
	midAt := todayUTC.AddDate(0, 0, -4).Add(12*time.Hour + 123456789*time.Nanosecond)
	seed := func(reqID string, at time.Time, input, charge int64) {
		t.Helper()
		if _, err := st.HoldBalance(ctx, store.HoldRequest{
			RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: "portal-date-model",
			HoldMicro: 1_000_000, ForceWallet: true,
		}); err != nil {
			t.Fatalf("hold %s: %v", reqID, err)
		}
		rec := domain.UsageRecord{
			RequestID: reqID, UserID: customer.ID, APIKeyID: apiKey.ID, ModelID: "portal-date-model",
			Protocol: domain.ProtocolOpenAIChat, Endpoint: "/v1/chat/completions",
			InputTokens: input, OutputTokens: 4, ChargeMicro: charge, StatusCode: 200,
			EstimatedFields: []string{}, CreatedAt: at,
		}
		if err := st.FinalizeUsage(ctx, rec, false); err != nil {
			t.Fatalf("finalize %s: %v", reqID, err)
		}
	}
	seed("req_m5_pdate_old", todayUTC.AddDate(0, 0, -10).Add(8*time.Hour), 11, 110_000)
	seed("req_m5_pdate_mid", midAt, 22, 220_000)
	seed("req_m5_pdate_today", todayUTC.Add(time.Hour+654321*time.Nanosecond), 33, 330_000)

	type usageResp struct {
		Days    int                       `json:"days"`
		Total   int64                     `json:"total"`
		From    string                    `json:"from"`
		To      string                    `json:"to"`
		Summary domain.PortalUsageSummary `json:"summary"`
		Data    []portalUsageView         `json:"data"`
	}
	load := func(query string, want int) usageResp {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/usage?"+query, "", userTok, "", "", nil, want)
		if want != http.StatusOK {
			return usageResp{}
		}
		var resp usageResp
		m5Decode(t, rec.Body.String(), &resp)
		var raw any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode usage raw: %v", err)
		}
		assertPortalFirewall(t, "GET /api/v1/portal/usage?"+query, raw)
		return resp
	}
	midDay := midAt.Format(time.DateOnly)

	single := load("from="+midDay+"&to="+midDay, http.StatusOK)
	if single.Total != 1 || len(single.Data) != 1 || single.Data[0].RequestID != "req_m5_pdate_mid" ||
		single.Summary.Requests != 1 || single.Summary.InputTokens != 22 || single.Summary.ChargeMicro != 220_000 ||
		single.From != midDay || single.To != midDay {
		t.Fatalf("portal from/to single-day filter mismatch: %+v", single)
	}
	upto := load("to="+midDay, http.StatusOK)
	if upto.Total != 2 || len(upto.Data) != 2 || upto.Summary.Requests != 2 || upto.Summary.ChargeMicro != 330_000 {
		t.Fatalf("portal to-only filter mismatch: %+v", upto)
	}
	for _, item := range upto.Data {
		if item.RequestID == "req_m5_pdate_today" {
			t.Fatalf("portal to-only filter included newer row: %+v", upto.Data)
		}
	}
	sinceOnly := load("from="+midDay, http.StatusOK)
	if sinceOnly.Total != 2 || len(sinceOnly.Data) != 2 || sinceOnly.Summary.ChargeMicro != 550_000 {
		t.Fatalf("portal from-only filter mismatch: %+v", sinceOnly)
	}
	exact := load("from="+midAt.Format(time.RFC3339Nano)+"&to="+midAt.Format(time.RFC3339Nano), http.StatusOK)
	if exact.Total != 1 || len(exact.Data) != 1 || exact.Data[0].RequestID != "req_m5_pdate_mid" {
		t.Fatalf("portal RFC3339 exact filter mismatch: %+v", exact)
	}
	for _, query := range []string{"from=not-a-date", "to=not-a-date"} {
		load(query, http.StatusBadRequest)
	}
	load("from=2026-12-17&to=2026-12-10", http.StatusBadRequest)
	load("from=2026-12-10&to=2026-12-10&days=0", http.StatusBadRequest)
}

func TestPortalModelsAuthorizedHiddenWhitelistVisibility(t *testing.T) {
	ctx := t.Context()
	srv, st := openM5PortalTestServer(t)
	adminTok, adminCSRF := m5PortalAdmin(t, srv)
	m5PortalRequest(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"revision":0,"base_currency":"USD","margin_floor_bps":0,"sync_fx":false}`, adminTok, adminCSRF, "", nil, http.StatusOK)

	for _, m := range []domain.Model{
		{
			ID: "storefront-pub", DisplayName: "Storefront Public", Modality: domain.ModalityLLM,
			AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1000,
			VisibleInStorefront: true, Enabled: true,
		},
		{
			ID: "hidden-cv-wl", DisplayName: "Hidden CV Whitelist", Modality: domain.ModalityImage,
			AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingPerCall, FixedMicro: 2000,
			VisibleInStorefront: false, Enabled: true,
		},
		{
			ID: "hidden-pub", DisplayName: "Hidden Public", Modality: domain.ModalityLLM,
			AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall, FixedMicro: 1000,
			VisibleInStorefront: false, Enabled: true,
		},
	} {
		if _, err := st.UpsertModel(ctx, m); err != nil {
			t.Fatalf("seed model %s: %v", m.ID, err)
		}
	}

	const pass = "Password123!"
	customer, err := srv.AuthService().CreateUser(ctx, "hidden-wl-user@example.test", pass, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	userTok, _ := m5PortalLogin(t, srv, customer.Email, pass)

	// Unauthenticated storefront /api/v1/public/models must NEVER expose hidden models.
	checkPublic := func() {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/public/models", "", "", "", "", nil, http.StatusOK)
		if strings.Contains(rec.Body.String(), "hidden-cv-wl") || strings.Contains(rec.Body.String(), "hidden-pub") {
			t.Fatalf("/api/v1/public/models leaked hidden model: %s", rec.Body.String())
		}
	}
	checkPublic()

	loadPortal := func() map[string]portalModelView {
		t.Helper()
		rec := m5PortalRequest(t, srv, http.MethodGet, "/api/v1/portal/models", "", userTok, "", "", nil, http.StatusOK)
		var resp struct {
			Data []portalModelView `json:"data"`
		}
		m5Decode(t, rec.Body.String(), &resp)
		var raw any
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode raw: %v", err)
		}
		assertPortalFirewall(t, "GET /api/v1/portal/models", raw)
		out := make(map[string]portalModelView, len(resp.Data))
		for _, m := range resp.Data {
			out[m.ID] = m
		}
		return out
	}

	// Standard wildcard ("*") user must NOT see hidden whitelist or hidden public models.
	before := loadPortal()
	if _, ok := before["storefront-pub"]; !ok {
		t.Fatalf("expected storefront-pub in portal models: %+v", before)
	}
	if _, ok := before["hidden-cv-wl"]; ok {
		t.Fatalf("standard user leaked hidden whitelist model: %+v", before)
	}
	if _, ok := before["hidden-pub"]; ok {
		t.Fatalf("standard user leaked hidden public model: %+v", before)
	}

	// Once user's tier explicitly grants hidden-cv-wl, /api/v1/portal/models exposes it as available,
	// while hidden-pub stays hidden and /api/v1/public/models remains leak-free.
	tier, err := st.CreateAccessTier(ctx, domain.AccessTier{
		Slug: "internal-cv", Name: "Internal CV", AllowedModels: []string{"*", "hidden-cv-wl"},
		RPMLimit: 60, MaxConcurrency: 5, MaxAsyncTasks: 5,
	})
	if err != nil {
		t.Fatalf("create tier: %v", err)
	}
	if _, err := st.UpsertUserTierOverride(ctx, domain.UserTierOverride{
		UserID: customer.ID, TierID: tier.ID, UpdatedBy: "test",
	}); err != nil {
		t.Fatalf("assign tier: %v", err)
	}

	after := loadPortal()
	wl, ok := after["hidden-cv-wl"]
	if !ok || !wl.Available || wl.AccessMode != domain.AccessWhitelistOnly {
		t.Fatalf("expected authorized hidden-cv-wl available in portal models, got ok=%v view=%+v", ok, wl)
	}
	if _, ok := after["hidden-pub"]; ok {
		t.Fatalf("hidden-pub must stay hidden even for elevated tier: %+v", after)
	}
	checkPublic()
}
