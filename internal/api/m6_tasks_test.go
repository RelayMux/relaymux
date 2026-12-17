package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func m6TasksTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.Context(), store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-m6-tasks-api",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv, err := NewServer(st, fstest.MapFS{}, "0.6.0-m6-test", nil,
		WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}}))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, st
}

func m6TasksTestLogin(t *testing.T, srv *Server, email, pass string) string {
	t.Helper()
	_, token, _, err := srv.AuthService().Login(t.Context(), email, pass, "127.0.0.1", "m6-task-test")
	if err != nil {
		t.Fatalf("login %s: %v", email, err)
	}
	return token
}

func m6TasksTestGet(t *testing.T, srv *Server, path, token string, want int) *httptest.ResponseRecorder {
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

type m6TasksFixture struct {
	srv      *Server
	st       *store.Store
	userA    domain.User
	userB    domain.User
	tokenA   string
	adminTok string
	provider domain.Provider
	modelID  string
	routeID  string
	keyA     domain.APIKey
	keyB     domain.APIKey
}

func newM6TasksFixture(t *testing.T) *m6TasksFixture {
	t.Helper()
	ctx := context.Background()
	srv, st := m6TasksTestServer(t)
	f := &m6TasksFixture{srv: srv, st: st}
	const pass = "Password123!"
	var err error
	f.userA, err = srv.AuthService().CreateUser(ctx, "m6-tasks-a@example.test", pass, domain.RoleUser, 50_000_000)
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	f.userB, err = srv.AuthService().CreateUser(ctx, "m6-tasks-b@example.test", pass, domain.RoleUser, 50_000_000)
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}
	admin, err := srv.AuthService().CreateUser(ctx, "m6-tasks-admin@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	f.tokenA = m6TasksTestLogin(t, srv, f.userA.Email, pass)
	_ = m6TasksTestLogin(t, srv, f.userB.Email, pass)
	f.adminTok = m6TasksTestLogin(t, srv, admin.Email, pass)

	f.keyA, _, err = srv.AuthService().CreateAPIKey(ctx, f.userA.ID, "m6-task-key-a", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key A: %v", err)
	}
	f.keyB, _, err = srv.AuthService().CreateAPIKey(ctx, f.userB.ID, "m6-task-key-b", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatalf("create key B: %v", err)
	}
	f.provider, err = st.CreateProvider(ctx, domain.Provider{
		Name: "M6 Task API Provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://provider.example.test", APIKey: "sk-m6-task-api-provider", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	f.modelID = "m6-task-api-model"
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: f.modelID, DisplayName: "M6 Task API Model", Modality: domain.ModalityImage,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall,
		FixedMicro: 100_000, MinHoldMicro: 100_000, VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("seed model: %v", err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: f.modelID, ProviderID: f.provider.ID, UpstreamModel: "m6-api-upstream",
		Enabled: true, CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100000}]}]}`,
	})
	if err != nil {
		t.Fatalf("create route: %v", err)
	}
	f.routeID = route.ID
	return f
}

func (f *m6TasksFixture) seedTask(t *testing.T, id string, user domain.User, key domain.APIKey, status domain.AsyncTaskStatus, created time.Time, completed *time.Time) {
	t.Helper()
	ctx := context.Background()
	task, _, err := f.st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{
			ID: id, UserID: user.ID, APIKeyID: key.ID, ModelID: f.modelID,
			ProviderID: f.provider.ID, RouteID: f.routeID, Modality: domain.ModalityImage,
			Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"` + id + `"}`,
			ResultJSON: `{"output":{"note":"ok"}}`, TimeoutAt: created.Add(10 * time.Minute),
		},
		Hold: store.HoldRequest{
			RequestID: id + "_req", UserID: user.ID, APIKeyID: key.ID, ModelID: f.modelID,
			HoldMicro: 100_000, ForceWallet: true,
		},
		MaxAsyncTasks: 10,
	})
	if err != nil {
		t.Fatalf("admit task %s: %v", id, err)
	}
	var completedParam any
	if completed != nil {
		completedParam = completed.UTC().Format(time.RFC3339Nano)
	}
	if _, err := f.st.SQLDB().ExecContext(ctx, `
		UPDATE async_tasks SET status = ?, error_code = ?, error_message = ?, result_json = ?,
		       created_at = ?, updated_at = ?, completed_at = ?
		WHERE id = ?
	`, string(status), "m6_api_code", "m6 api error", task.ResultJSON,
		created.UTC().Format(time.RFC3339Nano), created.UTC().Format(time.RFC3339Nano), completedParam, task.ID); err != nil {
		t.Fatalf("update task times %s: %v", id, err)
	}
}

func TestM6TaskAdminAndPortalFiltersDuration(t *testing.T) {
	f := newM6TasksFixture(t)
	now := time.Now().UTC()
	todayUTC := now.Truncate(24 * time.Hour)
	doneCreated := todayUTC.AddDate(0, 0, -3).Add(10 * time.Hour)
	doneCompleted := doneCreated.Add(1500 * time.Millisecond)
	otherCreated := todayUTC.AddDate(0, 0, -2).Add(9 * time.Hour)
	otherCompleted := otherCreated.Add(500 * time.Millisecond)
	activeCreated := now.Add(-2 * time.Hour)
	activeBaseMs := now.Sub(activeCreated).Milliseconds()

	f.seedTask(t, "tsk_m6_api_done", f.userA, f.keyA, domain.TaskCompleted, doneCreated, &doneCompleted)
	f.seedTask(t, "tsk_m6_api_active", f.userA, f.keyA, domain.TaskInProgress, activeCreated, nil)
	f.seedTask(t, "tsk_m6_api_other", f.userB, f.keyB, domain.TaskCancelled, otherCreated, &otherCompleted)

	decode := func(rec *httptest.ResponseRecorder, dst any) {
		t.Helper()
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
		}
	}

	// Portal scope: own tasks only, filters, exact task_id, duration_ms.
	type portalResp struct {
		Data []portalTaskView `json:"data"`
	}
	portalList := func(query string, want int) portalResp {
		t.Helper()
		rec := m6TasksTestGet(t, f.srv, "/api/v1/portal/tasks"+query, f.tokenA, want)
		if want != http.StatusOK {
			return portalResp{}
		}
		var raw map[string]any
		decode(rec, &raw)
		items, _ := raw["data"].([]any)
		for _, item := range items {
			m, _ := item.(map[string]any)
			if _, ok := m["duration_ms"]; !ok {
				t.Fatalf("portal task missing duration_ms: %s", rec.Body.String())
			}
			if v, ok := m["duration_ms"].(float64); !ok || v != float64(int64(v)) {
				t.Fatalf("portal duration_ms is not an integer: %v", m["duration_ms"])
			}
		}
		var resp portalResp
		decode(rec, &resp)
		return resp
	}

	allPortal := portalList("?limit=50", http.StatusOK)
	if len(allPortal.Data) != 2 {
		t.Fatalf("portal list should contain only user A tasks: %+v", allPortal.Data)
	}
	byID := map[string]portalTaskView{}
	for _, item := range allPortal.Data {
		byID[item.ID] = item
	}
	doneView, ok := byID["tsk_m6_api_done"]
	if !ok {
		t.Fatalf("portal list missing own completed task: %+v", allPortal.Data)
	}
	if doneView.Status != domain.TaskCompleted || doneView.Model != f.modelID || doneView.Modality != domain.ModalityImage ||
		!doneView.CreatedAt.Equal(doneCreated) || doneView.CompletedAt == nil || !doneView.CompletedAt.Equal(doneCompleted) ||
		doneView.DurationMs != 1500 || doneView.Media == nil {
		t.Fatalf("portal completed task view mismatch: %+v", doneView)
	}
	activeView, ok := byID["tsk_m6_api_active"]
	if !ok || activeView.Status != domain.TaskInProgress || activeView.CompletedAt != nil ||
		activeView.DurationMs < activeBaseMs-1000 || activeView.DurationMs > activeBaseMs+10_000 {
		t.Fatalf("portal active task duration mismatch: base=%d view=%+v", activeBaseMs, activeView)
	}

	ownExact := portalList("?task_id=tsk_m6_api_done", http.StatusOK)
	if len(ownExact.Data) != 1 || ownExact.Data[0].ID != "tsk_m6_api_done" || ownExact.Data[0].DurationMs != 1500 {
		t.Fatalf("portal task_id filter mismatch: %+v", ownExact.Data)
	}
	prefixPortal := portalList("?task_id=tsk_m6_api_don", http.StatusOK)
	if len(prefixPortal.Data) != 0 {
		t.Fatalf("portal task_id must be exact: %+v", prefixPortal.Data)
	}
	crossPortal := portalList("?task_id=tsk_m6_api_other", http.StatusOK)
	if len(crossPortal.Data) != 0 {
		t.Fatalf("portal task_id leaked another user's task: %+v", crossPortal.Data)
	}
	if body := m6TasksTestGet(t, f.srv, "/api/v1/portal/tasks?task_id=tsk_m6_api_other", f.tokenA, http.StatusOK).Body.String(); strings.Contains(body, "tsk_m6_api_other") {
		t.Fatalf("portal cross-owner response leaked task: %s", body)
	}
	statusExact := portalList("?task_id=tsk_m6_api_done&status=completed", http.StatusOK)
	if len(statusExact.Data) != 1 {
		t.Fatalf("portal status+task_id mismatch: %+v", statusExact.Data)
	}

	doneDay := doneCreated.Format(time.DateOnly)
	dayPortal := portalList("?from="+doneDay+"&to="+doneDay, http.StatusOK)
	if len(dayPortal.Data) != 1 || dayPortal.Data[0].ID != "tsk_m6_api_done" {
		t.Fatalf("portal from/to UTC date mismatch: %+v", dayPortal.Data)
	}
	fromOnly := portalList("?from="+otherCreated.Format(time.DateOnly), http.StatusOK)
	if len(fromOnly.Data) != 1 || fromOnly.Data[0].ID != "tsk_m6_api_active" {
		t.Fatalf("portal from-only mismatch: %+v", fromOnly.Data)
	}
	for _, query := range []string{"?from=not-a-date", "?to=not-a-date", "?from=2026-12-17&to=2026-12-10"} {
		portalList(query, http.StatusBadRequest)
	}

	// Admin scope: both users, task_id/user_id/date filters, all existing fields preserved.
	type adminResp struct {
		Data []domain.AsyncTaskView `json:"data"`
	}
	adminList := func(query string, want int) adminResp {
		t.Helper()
		rec := m6TasksTestGet(t, f.srv, "/api/v1/admin/tasks"+query, f.adminTok, want)
		if want != http.StatusOK {
			return adminResp{}
		}
		var raw struct {
			Data []map[string]any `json:"data"`
		}
		decode(rec, &raw)
		for _, item := range raw.Data {
			if _, ok := item["duration_ms"]; !ok {
				t.Fatalf("admin task missing duration_ms: %s", rec.Body.String())
			}
			for _, key := range []string{"id", "request_id", "user_id", "api_key_id", "model_id", "provider_id", "route_id", "modality", "status", "timeout_at", "created_at", "updated_at"} {
				if _, ok := item[key]; !ok {
					t.Fatalf("admin task response missing existing field %q: %s", key, rec.Body.String())
				}
			}
		}
		var resp adminResp
		decode(rec, &resp)
		return resp
	}

	allAdmin := adminList("?limit=50", http.StatusOK)
	if len(allAdmin.Data) != 3 {
		t.Fatalf("admin list should contain all users' tasks: %+v", allAdmin.Data)
	}
	adminByID := map[string]domain.AsyncTaskView{}
	for _, item := range allAdmin.Data {
		adminByID[item.ID] = item
	}
	adminDone := adminByID["tsk_m6_api_done"]
	if adminDone.DurationMs != 1500 || adminDone.UserID != f.userA.ID || adminDone.ProviderID != f.provider.ID ||
		adminDone.RouteID != f.routeID || adminDone.RequestID != "tsk_m6_api_done_req" ||
		adminDone.RequestJSON != `{"prompt":"tsk_m6_api_done"}` || !adminDone.CreatedAt.Equal(doneCreated) {
		t.Fatalf("admin completed task view mismatch: %+v", adminDone)
	}
	adminOther := adminByID["tsk_m6_api_other"]
	if adminOther.DurationMs != 500 || adminOther.UserID != f.userB.ID || adminOther.Status != domain.TaskCancelled {
		t.Fatalf("admin other task mismatch: %+v", adminOther)
	}
	adminActive := adminByID["tsk_m6_api_active"]
	if adminActive.DurationMs < activeBaseMs-1000 || adminActive.DurationMs > activeBaseMs+10_000 {
		t.Fatalf("admin active duration mismatch: base=%d view=%+v", activeBaseMs, adminActive)
	}

	adminExact := adminList("?task_id=tsk_m6_api_other", http.StatusOK)
	if len(adminExact.Data) != 1 || adminExact.Data[0].ID != "tsk_m6_api_other" || adminExact.Data[0].DurationMs != 500 {
		t.Fatalf("admin task_id filter mismatch: %+v", adminExact.Data)
	}
	adminPrefix := adminList("?task_id=tsk_m6_api_othe", http.StatusOK)
	if len(adminPrefix.Data) != 0 {
		t.Fatalf("admin task_id must be exact: %+v", adminPrefix.Data)
	}
	adminUser := adminList("?user_id="+f.userA.ID, http.StatusOK)
	if len(adminUser.Data) != 2 {
		t.Fatalf("admin user_id filter mismatch: %+v", adminUser.Data)
	}
	otherDay := otherCreated.Format(time.DateOnly)
	adminDay := adminList("?from="+otherDay+"&to="+otherDay, http.StatusOK)
	if len(adminDay.Data) != 1 || adminDay.Data[0].ID != "tsk_m6_api_other" {
		t.Fatalf("admin from/to UTC date mismatch: %+v", adminDay.Data)
	}
	for _, query := range []string{"?from=not-a-date", "?to=not-a-date", "?from=2026-12-17&to=2026-12-10"} {
		adminList(query, http.StatusBadRequest)
	}

	// Portal detail and cancel responses also carry duration_ms.
	detail := m6TasksTestGet(t, f.srv, "/api/v1/portal/tasks/tsk_m6_api_done", f.tokenA, http.StatusOK)
	var detailView portalTaskView
	decode(detail, &detailView)
	if detailView.DurationMs != 1500 {
		t.Fatalf("portal detail duration_ms=%d want 1500", detailView.DurationMs)
	}
}

func TestM6TaskPortalSanitizesNestedSecrets(t *testing.T) {
	payload := map[string]any{
		"safe":       "keep",
		"token_hash": "tok-secret",
		"csrf_token": "csrf-secret",
		"code_hash":  "code-secret",
		"supplier":   "supplier-secret",
		"nested": map[string]any{
			"keep": "nested-keep",
			"list": []any{
				map[string]any{"ok": 1, "TOKEN_HASH": "nested-tok"},
				map[string]any{"supplier_id": "nested-sup", "code_hash": "nested-code", "value": "list-keep"},
			},
			"deep": map[string]any{
				"csrf_token": "deep-csrf",
				"inner": []any{
					map[string]any{"supplier_name": "nested-name", "name": "inner-keep"},
					map[string]any{"code_hash": "inner-code", "keep": true},
				},
			},
		},
	}
	sanitized, ok := sanitizePortalResult(payload).(map[string]any)
	if !ok {
		t.Fatalf("sanitizePortalResult did not return a map: %T", sanitizePortalResult(payload))
	}
	raw, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("marshal sanitized payload: %v", err)
	}
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{
		"token_hash", "csrf_token", "code_hash", "supplier",
		"tok-secret", "csrf-secret", "code-secret", "supplier-secret",
		"nested-tok", "nested-sup", "nested-code", "deep-csrf", "nested-name", "inner-code",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("sanitized payload leaked forbidden %q: %s", forbidden, raw)
		}
	}
	if sanitized["safe"] != "keep" {
		t.Fatalf("top-level safe field dropped: %+v", sanitized)
	}
	nested, _ := sanitized["nested"].(map[string]any)
	if nested == nil || nested["keep"] != "nested-keep" {
		t.Fatalf("nested safe field dropped: %+v", sanitized)
	}
	list, _ := nested["list"].([]any)
	if len(list) != 2 {
		t.Fatalf("nested list shape changed: %+v", nested["list"])
	}
	first, _ := list[0].(map[string]any)
	if len(first) != 1 || first["ok"] != 1 {
		t.Fatalf("first nested list map not sanitized: %+v", first)
	}
	second, _ := list[1].(map[string]any)
	if len(second) != 1 || second["value"] != "list-keep" {
		t.Fatalf("second nested list map not sanitized: %+v", second)
	}
	deep, _ := nested["deep"].(map[string]any)
	if deep == nil {
		t.Fatalf("deep map missing: %+v", nested)
	}
	if _, exists := deep["csrf_token"]; exists {
		t.Fatalf("deep csrf_token survived sanitization: %+v", deep)
	}
	inner, _ := deep["inner"].([]any)
	if len(inner) != 2 {
		t.Fatalf("deep inner slice shape changed: %+v", deep["inner"])
	}
	innerFirst, _ := inner[0].(map[string]any)
	if len(innerFirst) != 1 || innerFirst["name"] != "inner-keep" {
		t.Fatalf("deep inner map not sanitized: %+v", innerFirst)
	}
	innerSecond, _ := inner[1].(map[string]any)
	if len(innerSecond) != 1 || innerSecond["keep"] != true {
		t.Fatalf("deep inner map second not sanitized: %+v", innerSecond)
	}
}
