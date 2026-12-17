package api

import (
	"crypto/rand"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func m6APIInsertUsage(t *testing.T, st *store.Store, rec domain.UsageRecord) {
	t.Helper()
	if rec.APIKeyID == "" {
		rec.APIKeyID = "key_m6_api"
	}
	q := `INSERT INTO usage_records (
		request_id, user_id, api_key_id, model_id,
		input_tokens, output_tokens, cached_input_tokens, cache_write_tokens, reasoning_tokens,
		charge_micro, ttft_ms, duration_ms, status_code, error_code, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := st.SQLDB().ExecContext(t.Context(), q,
		rec.RequestID, rec.UserID, rec.APIKeyID, rec.ModelID,
		rec.InputTokens, rec.OutputTokens, rec.CachedInputTokens, rec.CacheWriteTokens, rec.ReasoningTokens,
		rec.ChargeMicro, rec.TTFTMs, rec.DurationMs, rec.StatusCode, rec.ErrorCode,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	); err != nil {
		t.Fatalf("insert usage %s: %v", rec.RequestID, err)
	}
}

func m6APIModel(t *testing.T, st *store.Store, id string, input, output, read, write int64) {
	t.Helper()
	if _, err := st.UpsertModel(t.Context(), domain.Model{
		ID: id, BillingMode: domain.BillingPerToken,
		InputMicroPer1M: input, OutputMicroPer1M: output,
		CacheReadMicroPer1M: read, CacheWriteMicroPer1M: write,
		VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("upsert model %s: %v", id, err)
	}
}

func m6APIGet(t *testing.T, srv *Server, path, token string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("GET %s status=%d want=%d body=%s", path, rec.Code, want, rec.Body.String())
	}
	return rec
}

func m6APIDo(t *testing.T, srv *Server, method, path, body, token, csrf string, want int) *httptest.ResponseRecorder {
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

func m6AssertKeys(t *testing.T, label string, m map[string]any, want ...string) {
	t.Helper()
	if len(m) != len(want) {
		t.Fatalf("%s keys = %v, want %v", label, m, want)
	}
	for _, k := range want {
		if _, ok := m[k]; !ok {
			t.Fatalf("%s missing key %q (got %v)", label, k, m)
		}
	}
}

func TestM6AdminAnalyticsModelsTelemetryAndDateRange(t *testing.T) {
	srv, st, admin := m5NewAdminCaller(t)
	ctx := t.Context()
	pass := rand.Text() + "A1!"
	user1, err := srv.AuthService().CreateUser(ctx, "m6-admin-u1@example.test", pass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create user1: %v", err)
	}
	user2, err := srv.AuthService().CreateUser(ctx, "m6-admin-u2@example.test", pass, domain.RoleUser, 0)
	if err != nil {
		t.Fatalf("create user2: %v", err)
	}
	_, user1Tok, _, err := srv.AuthService().Login(ctx, user1.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login user1: %v", err)
	}
	m6APIModel(t, st, "m6_api_m1", 10_000_000, 20_000_000, 2_000_000, 12_500_000)
	m6APIModel(t, st, "m6_api_m2", 4_000_000, 8_000_000, 1_000_000, 5_000_000)

	today := time.Now().UTC().Truncate(24 * time.Hour)
	mid := today.AddDate(0, 0, -4).Add(12*time.Hour + 123456789*time.Nanosecond)
	midDay := mid.Format(time.DateOnly)
	old := today.AddDate(0, 0, -10).Add(8 * time.Hour)
	oldDay := old.Format(time.DateOnly)
	todayDay := today.Format(time.DateOnly)
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_api_r1", UserID: user1.ID, ModelID: "m6_api_m1", CreatedAt: mid,
		InputTokens: 100, CachedInputTokens: 50, CacheWriteTokens: 20, OutputTokens: 30, ReasoningTokens: 10,
		ChargeMicro: 300_000, TTFTMs: 100, DurationMs: 1000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_api_r2", UserID: user1.ID, ModelID: "m6_api_m1", CreatedAt: mid.Add(time.Hour),
		InputTokens: 10, OutputTokens: 5, ChargeMicro: 50_000, TTFTMs: 0, DurationMs: 3000,
		StatusCode: 503, ErrorCode: "upstream_error",
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_api_r3", UserID: user2.ID, ModelID: "m6_api_m2", CreatedAt: today.Add(time.Hour),
		InputTokens: 200, CachedInputTokens: 100, OutputTokens: 100, ReasoningTokens: 50,
		ChargeMicro: 400_000, TTFTMs: 300, DurationMs: 2000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_api_old", UserID: user1.ID, ModelID: "m6_api_m1", CreatedAt: old,
		InputTokens: 999, OutputTokens: 1, ChargeMicro: 9_000_000, TTFTMs: 500, DurationMs: 5000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_api_too_old", UserID: user1.ID, ModelID: "m6_api_m1", CreatedAt: today.AddDate(0, 0, -15).Add(9 * time.Hour),
		InputTokens: 777, OutputTokens: 3, ChargeMicro: 7_000_000, TTFTMs: 400, DurationMs: 4000, StatusCode: 200,
	})

	// Access control and direct JSON contract.
	m6APIGet(t, srv, "/api/v1/admin/analytics/models", "", http.StatusUnauthorized)
	m6APIGet(t, srv, "/api/v1/admin/analytics/models", user1Tok, http.StatusForbidden)
	rec := m6APIGet(t, srv, "/api/v1/admin/analytics/models", admin.token, http.StatusOK)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("admin analytics Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode admin analytics: %v", err)
	}
	m6AssertKeys(t, "admin telemetry", raw,
		"total_requests", "success_rate_bps", "total_tokens", "cache_read_tokens", "cache_write_tokens",
		"cache_hit_bps", "avg_rpm", "avg_tpm", "avg_latency_ms", "avg_ttft_ms", "avg_tps",
		"daily", "top_models", "top_users",
	)
	if v, ok := raw["avg_rpm"].(float64); !ok || v <= 0 {
		t.Fatalf("avg_rpm must be a positive fractional JSON number, got %#v", raw["avg_rpm"])
	}
	dailyAny, list := raw["daily"].([]any)
	if !list || len(dailyAny) != 7 {
		t.Fatalf("default daily buckets = %#v, want 7 items", raw["daily"])
	}
	m6AssertKeys(t, "daily row", dailyAny[0].(map[string]any),
		"day", "requests", "tokens", "charge_micro", "success_rate_bps", "avg_latency_ms", "avg_ttft_ms")
	topModelsAny, okModels := raw["top_models"].([]any)
	if !okModels || len(topModelsAny) != 2 {
		t.Fatalf("top_models = %#v, want 2 items", raw["top_models"])
	}
	m6AssertKeys(t, "top model", topModelsAny[0].(map[string]any),
		"model_id", "requests", "tokens", "charge_micro", "success_rate_bps", "avg_latency_ms")
	topUsersAny, okUsers := raw["top_users"].([]any)
	if !okUsers || len(topUsersAny) != 2 {
		t.Fatalf("top_users = %#v, want 2 items", raw["top_users"])
	}
	m6AssertKeys(t, "top user", topUsersAny[0].(map[string]any),
		"user_id", "email", "requests", "tokens", "charge_micro")

	var tel domain.ModelTelemetry
	if err := json.Unmarshal(rec.Body.Bytes(), &tel); err != nil {
		t.Fatalf("decode ModelTelemetry: %v", err)
	}
	wantDefaultRPM := float64(3*60) / float64(7*86400)
	wantDefaultTPM := float64(675*60) / float64(7*86400)
	if tel.TotalRequests != 3 || tel.SuccessRateBPS != 6666 || tel.TotalTokens != 675 ||
		tel.CacheReadTokens != 150 || tel.CacheWriteTokens != 20 || tel.CacheHitBPS != 3125 ||
		tel.AvgLatencyMs != 2000 || tel.AvgTTFTMs != 200 || math.Abs(tel.AvgTPS-112.5) > 1e-12 ||
		math.Abs(tel.AvgRPM-wantDefaultRPM) > 1e-12 || math.Abs(tel.AvgTPM-wantDefaultTPM) > 1e-12 {
		t.Fatalf("default admin telemetry mismatch: %+v", tel)
	}
	findDay := func(day string) domain.ModelTelemetryDaily {
		t.Helper()
		for _, d := range tel.Daily {
			if d.Day == day {
				return d
			}
		}
		t.Fatalf("daily day %q missing: %+v", day, tel.Daily)
		return domain.ModelTelemetryDaily{}
	}
	wantMid := domain.ModelTelemetryDaily{
		Day: midDay, Requests: 2, Tokens: 225, ChargeMicro: 350_000,
		SuccessRateBPS: 5000, AvgLatencyMs: 2000, AvgTTFTMs: 100,
	}
	if got := findDay(midDay); got != wantMid {
		t.Fatalf("mid daily bucket = %+v, want %+v", got, wantMid)
	}
	wantToday := domain.ModelTelemetryDaily{
		Day: todayDay, Requests: 1, Tokens: 450, ChargeMicro: 400_000,
		SuccessRateBPS: 10000, AvgLatencyMs: 2000, AvgTTFTMs: 300,
	}
	if got := findDay(todayDay); got != wantToday {
		t.Fatalf("today daily bucket = %+v, want %+v", got, wantToday)
	}
	if tel.Daily[0].Day != today.AddDate(0, 0, -6).Format(time.DateOnly) || tel.Daily[0].Requests != 0 {
		t.Fatalf("daily skeleton start mismatch: %+v", tel.Daily)
	}
	if tel.TopModels[0].ModelID != "m6_api_m1" || tel.TopModels[0].Requests != 2 ||
		tel.TopModels[0].Tokens != 225 || tel.TopModels[0].ChargeMicro != 350_000 ||
		tel.TopModels[0].SuccessRateBPS != 5000 || tel.TopModels[0].AvgLatencyMs != 2000 {
		t.Fatalf("top model[0] mismatch: %+v", tel.TopModels[0])
	}
	if tel.TopModels[1].ModelID != "m6_api_m2" || tel.TopModels[1].Requests != 1 ||
		tel.TopModels[1].Tokens != 450 || tel.TopModels[1].SuccessRateBPS != 10000 {
		t.Fatalf("top model[1] mismatch: %+v", tel.TopModels[1])
	}
	if tel.TopUsers[0].UserID != user1.ID || tel.TopUsers[0].Email != user1.Email ||
		tel.TopUsers[0].Requests != 2 || tel.TopUsers[0].Tokens != 225 || tel.TopUsers[0].ChargeMicro != 350_000 {
		t.Fatalf("top user[0] mismatch: %+v", tel.TopUsers[0])
	}
	if tel.TopUsers[1].UserID != user2.ID || tel.TopUsers[1].Email != user2.Email ||
		tel.TopUsers[1].Requests != 1 || tel.TopUsers[1].Tokens != 450 || tel.TopUsers[1].ChargeMicro != 400_000 {
		t.Fatalf("top user[1] mismatch: %+v", tel.TopUsers[1])
	}

	// Explicit from/to single UTC day includes the failed call and excludes outside rows.
	singleRec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?from="+midDay+"&to="+midDay, admin.token, http.StatusOK)
	var single domain.ModelTelemetry
	if err := json.Unmarshal(singleRec.Body.Bytes(), &single); err != nil {
		t.Fatalf("decode single-day telemetry: %v", err)
	}
	if single.TotalRequests != 2 || single.SuccessRateBPS != 5000 || single.TotalTokens != 225 ||
		single.CacheReadTokens != 50 || single.CacheWriteTokens != 20 ||
		single.CacheHitBPS != 2777 || single.AvgLatencyMs != 2000 || single.AvgTTFTMs != 100 || math.Abs(single.AvgTPS-56.25) > 1e-12 {
		t.Fatalf("single-day telemetry mismatch: %+v", single)
	}
	if len(single.Daily) != 1 || single.Daily[0].Day != midDay || single.Daily[0].Requests != 2 ||
		single.Daily[0].Tokens != 225 || single.Daily[0].ChargeMicro != 350_000 ||
		single.Daily[0].SuccessRateBPS != 5000 || single.Daily[0].AvgLatencyMs != 2000 || single.Daily[0].AvgTTFTMs != 100 {
		t.Fatalf("single-day daily mismatch: %+v", single.Daily)
	}
	if len(single.TopModels) != 1 || single.TopModels[0].ModelID != "m6_api_m1" || single.TopModels[0].Requests != 2 ||
		len(single.TopUsers) != 1 || single.TopUsers[0].UserID != user1.ID || single.TopUsers[0].Requests != 2 {
		t.Fatalf("single-day top lists mismatch: models=%+v users=%+v", single.TopModels, single.TopUsers)
	}

	// from-only and to-only follow repo logs date semantics.
	fromOnly := m6APIGet(t, srv, "/api/v1/admin/analytics/models?from="+midDay, admin.token, http.StatusOK)
	var fromResp domain.ModelTelemetry
	if err := json.Unmarshal(fromOnly.Body.Bytes(), &fromResp); err != nil {
		t.Fatalf("decode from-only telemetry: %v", err)
	}
	if fromResp.TotalRequests != 3 || len(fromResp.Daily) != 5 || fromResp.Daily[0].Day != midDay || fromResp.Daily[4].Day != todayDay {
		t.Fatalf("from-only telemetry mismatch: %+v", fromResp)
	}
	toOnly := m6APIGet(t, srv, "/api/v1/admin/analytics/models?to="+midDay, admin.token, http.StatusOK)
	var toResp domain.ModelTelemetry
	if err := json.Unmarshal(toOnly.Body.Bytes(), &toResp); err != nil {
		t.Fatalf("decode to-only telemetry: %v", err)
	}
	wantToRPM := float64(3*60) / float64(7*86400)
	wantToTPM := float64(1225*60) / float64(7*86400)
	if toResp.TotalRequests != 3 || toResp.TotalTokens != 1225 || len(toResp.Daily) != 7 ||
		toResp.Daily[0].Day != oldDay || toResp.Daily[6].Day != midDay ||
		math.Abs(toResp.AvgRPM-wantToRPM) > 1e-12 || math.Abs(toResp.AvgTPM-wantToTPM) > 1e-12 {
		t.Fatalf("to-only telemetry mismatch: %+v", toResp)
	}
	exact := m6APIGet(t, srv, "/api/v1/admin/analytics/models?from="+mid.Format(time.RFC3339Nano)+"&to="+mid.Format(time.RFC3339Nano), admin.token, http.StatusOK)
	var exactResp domain.ModelTelemetry
	if err := json.Unmarshal(exact.Body.Bytes(), &exactResp); err != nil {
		t.Fatalf("decode exact telemetry: %v", err)
	}
	if exactResp.TotalRequests != 1 || exactResp.TotalTokens != 210 || len(exactResp.Daily) != 1 || exactResp.Daily[0].Day != midDay {
		t.Fatalf("RFC3339 exact telemetry mismatch: %+v", exactResp)
	}
	// to-only RFC3339 keeps the exact inclusive end instant while deriving the same UTC-day lower bound.
	toInstant := m6APIGet(t, srv, "/api/v1/admin/analytics/models?to="+mid.Format(time.RFC3339Nano), admin.token, http.StatusOK)
	var toInstantResp domain.ModelTelemetry
	if err := json.Unmarshal(toInstant.Body.Bytes(), &toInstantResp); err != nil {
		t.Fatalf("decode RFC3339 to-only telemetry: %v", err)
	}
	toStart := today.AddDate(0, 0, -10)
	toEnd := mid.Add(time.Nanosecond)
	toWindow := int64(toEnd.Sub(toStart) / time.Second)
	if toInstantResp.TotalRequests != 2 || toInstantResp.TotalTokens != 1210 || len(toInstantResp.Daily) != 7 ||
		toInstantResp.Daily[0].Day != oldDay || toInstantResp.Daily[0].Requests != 1 ||
		toInstantResp.Daily[6].Day != midDay || toInstantResp.Daily[6].Requests != 1 ||
		math.Abs(toInstantResp.AvgRPM-float64(2*60)/float64(toWindow)) > 1e-12 ||
		math.Abs(toInstantResp.AvgTPM-float64(1210*60)/float64(toWindow)) > 1e-12 {
		t.Fatalf("RFC3339 to-only telemetry mismatch: %+v", toInstantResp)
	}

	for _, query := range []string{
		"days=0", "days=400", "from=not-a-date", "to=not-a-date",
		"from=2026-12-17&to=2026-12-10", "from=2020-01-01&to=2026-12-17",
	} {
		m6APIGet(t, srv, "/api/v1/admin/analytics/models?"+query, admin.token, http.StatusBadRequest)
	}

	emptyRec := m6APIGet(t, srv, "/api/v1/admin/analytics/models?from=2020-01-01&to=2020-01-02", admin.token, http.StatusOK)
	var empty domain.ModelTelemetry
	if err := json.Unmarshal(emptyRec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode empty telemetry: %v", err)
	}
	if empty.TotalRequests != 0 || len(empty.Daily) != 2 || empty.TopModels == nil || len(empty.TopModels) != 0 ||
		empty.TopUsers == nil || len(empty.TopUsers) != 0 {
		t.Fatalf("empty admin telemetry mismatch: %+v", empty)
	}
	if !strings.Contains(emptyRec.Body.String(), `"top_models":[]`) || !strings.Contains(emptyRec.Body.String(), `"top_users":[]`) {
		t.Fatalf("empty admin telemetry arrays must serialize as []: %s", emptyRec.Body.String())
	}
}

func TestM6PortalAnalyticsModelsSharePrivacyAndAccess(t *testing.T) {
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	passA := rand.Text() + "A1!"
	passB := rand.Text() + "B1!"
	passC := rand.Text() + "C1!"
	userA, err := srv.AuthService().CreateUser(ctx, "m6-portal-a@example.test", passA, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	userB, err := srv.AuthService().CreateUser(ctx, "m6-portal-b@example.test", passB, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}
	userC, err := srv.AuthService().CreateUser(ctx, "m6-portal-c@example.test", passC, domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatalf("create user C: %v", err)
	}
	_, tokA, _, err := srv.AuthService().Login(ctx, userA.Email, passA, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login A: %v", err)
	}
	_, tokB, _, err := srv.AuthService().Login(ctx, userB.Email, passB, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login B: %v", err)
	}
	_, tokC, _, err := srv.AuthService().Login(ctx, userC.Email, passC, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login C: %v", err)
	}
	adminPass := rand.Text() + "X1!"
	adminUser, err := srv.AuthService().CreateUser(ctx, "m6-portal-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, adminUser.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("login admin: %v", err)
	}

	m6APIModel(t, st, "m6_portal_m1", 10_000_000, 20_000_000, 2_500_000, 12_500_000)
	m6APIModel(t, st, "m6_portal_m2", 4_000_000, 8_000_000, 1_000_000, 6_000_000)
	m6APIModel(t, st, "m6_portal_m3", 3_000_000, 6_000_000, 500_000, 3_000_000)

	today := time.Now().UTC().Truncate(24 * time.Hour)
	todayDay := today.Format(time.DateOnly)
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_portal_a1", UserID: userA.ID, ModelID: "m6_portal_m1", CreatedAt: today.Add(time.Hour),
		InputTokens: 1000, CachedInputTokens: 2_000_000, CacheWriteTokens: 1_000_000,
		OutputTokens: 500, ReasoningTokens: 500, ChargeMicro: 8_000_000, TTFTMs: 100, DurationMs: 2000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_portal_a2", UserID: userA.ID, ModelID: "m6_portal_m2", CreatedAt: today.AddDate(0, 0, -1).Add(time.Hour),
		InputTokens: 200_000, CachedInputTokens: 500_000, CacheWriteTokens: 100_000,
		OutputTokens: 100_000, ChargeMicro: 2_000_000, TTFTMs: 200, DurationMs: 1000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_portal_afail", UserID: userA.ID, ModelID: "m6_portal_m2", CreatedAt: today.Add(2 * time.Hour),
		InputTokens: 10, OutputTokens: 5, ChargeMicro: 100_000, TTFTMs: 0, DurationMs: 500,
		StatusCode: 500, ErrorCode: "upstream_error",
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_portal_aold", UserID: userA.ID, ModelID: "m6_portal_m1", CreatedAt: today.AddDate(0, 0, -10),
		CachedInputTokens: 5_000_000, ChargeMicro: 99_000_000, StatusCode: 200,
	})
	m6APIInsertUsage(t, st, domain.UsageRecord{
		RequestID: "m6_portal_b1", UserID: userB.ID, ModelID: "m6_portal_m3", CreatedAt: today.Add(time.Hour),
		CachedInputTokens: 9_000_000, ChargeMicro: 777_000_000, StatusCode: 200,
	})

	// Auth, overview module gate, and input validation.
	m6APIGet(t, srv, "/api/v1/portal/analytics/models", "", http.StatusUnauthorized)
	m6APIDo(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"portal_modules":{"overview":false}}}`, adminTok, adminSess.CSRFToken, http.StatusOK)
	disabledRec := m6APIGet(t, srv, "/api/v1/portal/analytics/models", tokA, http.StatusForbidden)
	if !strings.Contains(disabledRec.Body.String(), "module_disabled") {
		t.Fatalf("disabled overview should return module_disabled: %s", disabledRec.Body.String())
	}
	m6APIDo(t, srv, http.MethodPut, "/api/v1/admin/settings",
		`{"console_config":{"portal_modules":{"overview":true}}}`, adminTok, adminSess.CSRFToken, http.StatusOK)
	m6APIGet(t, srv, "/api/v1/portal/analytics/models?days=0", tokA, http.StatusBadRequest)
	m6APIGet(t, srv, "/api/v1/portal/analytics/models?from=not-a-date", tokA, http.StatusBadRequest)

	// Owner-scoped shares, signed cache savings, and strict DTO key set.
	recA := m6APIGet(t, srv, "/api/v1/portal/analytics/models", tokA, http.StatusOK)
	if recA.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("portal analytics Cache-Control = %q", recA.Header().Get("Cache-Control"))
	}
	var raw map[string]any
	if err := json.Unmarshal(recA.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode portal analytics: %v", err)
	}
	assertPortalFirewall(t, "GET /api/v1/portal/analytics/models", raw)
	m6AssertKeys(t, "portal payload", raw, "items", "cache_savings_micro")
	itemsAny := raw["items"].([]any)
	if len(itemsAny) != 2 {
		t.Fatalf("portal A items = %#v, want 2", raw["items"])
	}
	m6AssertKeys(t, "portal item", itemsAny[0].(map[string]any),
		"model_id", "requests", "tokens", "charge_micro",
		"request_share_bps", "token_share_bps", "spend_share_bps",
		"cache_read_tokens", "cache_write_tokens", "cache_savings_micro")

	var analyticsA domain.PortalModelAnalytics
	if err := json.Unmarshal(recA.Body.Bytes(), &analyticsA); err != nil {
		t.Fatalf("decode PortalModelAnalytics A: %v", err)
	}
	if analyticsA.CacheSavingsMicro != 13_800_000 || len(analyticsA.Items) != 2 {
		t.Fatalf("portal A totals mismatch: %+v", analyticsA)
	}
	m2 := analyticsA.Items[0]
	m1 := analyticsA.Items[1]
	if m2.ModelID != "m6_portal_m2" || m2.Requests != 2 || m2.Tokens != 900_015 || m2.ChargeMicro != 2_100_000 ||
		m2.RequestShareBPS != 6666 || m2.TokenShareBPS != 2306 || m2.SpendShareBPS != 2079 ||
		m2.CacheReadTokens != 500_000 || m2.CacheWriteTokens != 100_000 || m2.CacheSavingsMicro != 1_300_000 {
		t.Fatalf("portal A m2 item mismatch: %+v", m2)
	}
	if m1.ModelID != "m6_portal_m1" || m1.Requests != 1 || m1.Tokens != 3_002_000 || m1.ChargeMicro != 8_000_000 ||
		m1.RequestShareBPS != 3333 || m1.TokenShareBPS != 7693 || m1.SpendShareBPS != 7920 ||
		m1.CacheReadTokens != 2_000_000 || m1.CacheWriteTokens != 1_000_000 || m1.CacheSavingsMicro != 12_500_000 {
		t.Fatalf("portal A m1 item mismatch: %+v", m1)
	}
	bodyA := recA.Body.String()
	for _, leaked := range []string{"m6_portal_m3", "777000000", userB.Email, `"user_id"`, `"provider"`, `"upstream`, `"cost`, `"route`, `"margin`} {
		if strings.Contains(bodyA, leaked) {
			t.Fatalf("portal A response leaked %q: %s", leaked, bodyA)
		}
	}

	// Attempting to override owner scope via query string must be ignored.
	overrideRec := m6APIGet(t, srv, "/api/v1/portal/analytics/models?user_id="+userB.ID, tokA, http.StatusOK)
	var overridden domain.PortalModelAnalytics
	if err := json.Unmarshal(overrideRec.Body.Bytes(), &overridden); err != nil {
		t.Fatalf("decode override response: %v", err)
	}
	if len(overridden.Items) != 2 || overridden.CacheSavingsMicro != analyticsA.CacheSavingsMicro || overridden.Items[0].ModelID != "m6_portal_m2" {
		t.Fatalf("portal owner override was not ignored: %+v", overridden)
	}

	// Date filter keeps today's success + failed call and excludes yesterday/old rows.
	dayRec := m6APIGet(t, srv, "/api/v1/portal/analytics/models?from="+todayDay+"&to="+todayDay, tokA, http.StatusOK)
	var dayResp domain.PortalModelAnalytics
	if err := json.Unmarshal(dayRec.Body.Bytes(), &dayResp); err != nil {
		t.Fatalf("decode day response: %v", err)
	}
	if len(dayResp.Items) != 2 || dayResp.Items[0].ModelID != "m6_portal_m1" || dayResp.Items[1].ModelID != "m6_portal_m2" {
		t.Fatalf("portal day items mismatch: %+v", dayResp.Items)
	}
	if dayResp.Items[0].Requests != 1 || dayResp.Items[0].Tokens != 3_002_000 || dayResp.Items[0].ChargeMicro != 8_000_000 ||
		dayResp.Items[0].RequestShareBPS != 5000 || dayResp.Items[0].TokenShareBPS != 9999 || dayResp.Items[0].SpendShareBPS != 9876 ||
		dayResp.Items[1].Requests != 1 || dayResp.Items[1].Tokens != 15 || dayResp.Items[1].ChargeMicro != 100_000 ||
		dayResp.Items[1].RequestShareBPS != 5000 || dayResp.Items[1].TokenShareBPS != 0 ||
		dayResp.Items[1].SpendShareBPS != 123 || dayResp.Items[1].CacheSavingsMicro != 0 || dayResp.CacheSavingsMicro != 12_500_000 {
		t.Fatalf("portal day share mismatch: %+v", dayResp)
	}

	// User B sees only their own model, never A's rows.
	recB := m6APIGet(t, srv, "/api/v1/portal/analytics/models", tokB, http.StatusOK)
	var analyticsB domain.PortalModelAnalytics
	if err := json.Unmarshal(recB.Body.Bytes(), &analyticsB); err != nil {
		t.Fatalf("decode PortalModelAnalytics B: %v", err)
	}
	if len(analyticsB.Items) != 1 || analyticsB.Items[0].ModelID != "m6_portal_m3" ||
		analyticsB.Items[0].Requests != 1 || analyticsB.Items[0].Tokens != 9_000_000 ||
		analyticsB.Items[0].ChargeMicro != 777_000_000 || analyticsB.Items[0].RequestShareBPS != 10000 ||
		analyticsB.Items[0].TokenShareBPS != 10000 || analyticsB.Items[0].SpendShareBPS != 10000 ||
		analyticsB.Items[0].CacheSavingsMicro != 22_500_000 || analyticsB.CacheSavingsMicro != 22_500_000 {
		t.Fatalf("portal B analytics mismatch: %+v", analyticsB)
	}

	// User C has no usage: empty non-nil items array and zero savings.
	recC := m6APIGet(t, srv, "/api/v1/portal/analytics/models", tokC, http.StatusOK)
	var analyticsC domain.PortalModelAnalytics
	if err := json.Unmarshal(recC.Body.Bytes(), &analyticsC); err != nil {
		t.Fatalf("decode PortalModelAnalytics C: %v", err)
	}
	if analyticsC.Items == nil || len(analyticsC.Items) != 0 || analyticsC.CacheSavingsMicro != 0 ||
		!strings.Contains(recC.Body.String(), `"items":[]`) {
		t.Fatalf("empty portal analytics mismatch: %s", recC.Body.String())
	}
	var rawC map[string]any
	if err := json.Unmarshal(recC.Body.Bytes(), &rawC); err != nil {
		t.Fatalf("decode empty portal raw: %v", err)
	}
	assertPortalFirewall(t, "GET /api/v1/portal/analytics/models?empty", rawC)
}
