package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type m6TaskSeedFixture struct {
	st        *Store
	provider  domain.Provider
	modelID   string
	routeID   string
	userA     domain.User
	userB     domain.User
	keyA      domain.APIKey
	keyB      domain.APIKey
	requestNo int
}

func newM6TaskSeedFixture(t *testing.T) *m6TaskSeedFixture {
	t.Helper()
	ctx := context.Background()
	st, err := Open(ctx, Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "test-secret-key-m6-tasks"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	f := &m6TaskSeedFixture{st: st}
	f.userA, err = st.CreateUser(ctx, domain.User{Email: "m6-task-a@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active", BalanceMicro: 50_000_000})
	if err != nil {
		t.Fatalf("create user A: %v", err)
	}
	f.userB, err = st.CreateUser(ctx, domain.User{Email: "m6-task-b@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active", BalanceMicro: 50_000_000})
	if err != nil {
		t.Fatalf("create user B: %v", err)
	}
	f.keyA, err = st.CreateAPIKey(ctx, domain.APIKey{UserID: f.userA.ID, KeyHash: "m6-task-hash-a", KeyPrefix: "sk-m6-a", Name: "m6-a"})
	if err != nil {
		t.Fatalf("create key A: %v", err)
	}
	f.keyB, err = st.CreateAPIKey(ctx, domain.APIKey{UserID: f.userB.ID, KeyHash: "m6-task-hash-b", KeyPrefix: "sk-m6-b", Name: "m6-b"})
	if err != nil {
		t.Fatalf("create key B: %v", err)
	}
	f.provider, err = st.CreateProvider(ctx, domain.Provider{
		Name: "M6 Task Provider", ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL: "https://provider.example.test", APIKey: "sk-m6-task-provider", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	f.modelID = "m6-task-model"
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: f.modelID, DisplayName: "M6 Task Model", Modality: domain.ModalityImage,
		AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerCall,
		FixedMicro: 100_000, MinHoldMicro: 100_000, VisibleInStorefront: true, Enabled: true,
	}); err != nil {
		t.Fatalf("seed model: %v", err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID: f.modelID, ProviderID: f.provider.ID, UpstreamModel: "m6-upstream",
		Enabled: true, CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100000}]}]}`,
	})
	if err != nil {
		t.Fatalf("create route: %v", err)
	}
	f.routeID = route.ID
	return f
}

func (f *m6TaskSeedFixture) seed(t *testing.T, id string, user domain.User, key domain.APIKey, status domain.AsyncTaskStatus, created time.Time, completed *time.Time) {
	t.Helper()
	ctx := context.Background()
	f.requestNo++
	reqID := id + "_req"
	task, _, err := f.st.AdmitAsyncTask(ctx, AdmitTaskRequest{
		Task: domain.AsyncTask{
			ID: id, UserID: user.ID, APIKeyID: key.ID, ModelID: f.modelID,
			ProviderID: f.provider.ID, RouteID: f.routeID, Modality: domain.ModalityImage,
			Endpoint: "/v1/images/generations", RequestJSON: `{"prompt":"m6"}`,
			ResultJSON: `{"output":{"safe":"yes"}}`, TimeoutAt: created.Add(10 * time.Minute),
		},
		Hold: HoldRequest{
			RequestID: reqID, UserID: user.ID, APIKeyID: key.ID, ModelID: f.modelID,
			HoldMicro: 100_000, ForceWallet: true,
		},
		MaxAsyncTasks: 10,
	})
	if err != nil {
		t.Fatalf("admit task %s: %v", id, err)
	}
	var completedParam any
	if completed != nil {
		completedParam = f.st.nowParam(completed.UTC())
	}
	if _, err := f.st.db.ExecContext(ctx, f.st.rebind(`
		UPDATE async_tasks SET status = ?, error_code = ?, error_message = ?, result_json = ?,
		       created_at = ?, updated_at = ?, completed_at = ?
		WHERE id = ?
	`), string(status), "m6_test_code", "", task.ResultJSON,
		f.st.nowParam(created.UTC()), f.st.nowParam(created.UTC()), completedParam, task.ID); err != nil {
		t.Fatalf("update task times %s: %v", id, err)
	}
}

func TestM6TaskStoreFiltersDurationAndOwnership(t *testing.T) {
	ctx := context.Background()
	f := newM6TaskSeedFixture(t)

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	oldCreated := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	oldCompleted := oldCreated.Add(1250 * time.Millisecond)
	activeCreated := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	newCreated := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	newCompleted := newCreated.Add(2500 * time.Millisecond)
	skewCreated := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	skewCompleted := skewCreated.Add(-time.Second)

	f.seed(t, "tsk_m6_exact", f.userA, f.keyA, domain.TaskCompleted, oldCreated, &oldCompleted)
	f.seed(t, "tsk_m6_exact_extra", f.userB, f.keyB, domain.TaskCompleted, newCreated, &newCompleted)
	f.seed(t, "tsk_m6_active", f.userA, f.keyA, domain.TaskQueued, activeCreated, nil)
	f.seed(t, "tsk_m6_skew", f.userA, f.keyA, domain.TaskFailed, skewCreated, &skewCompleted)

	// Exact task_id match, all fields preserved, terminal duration from completed_at.
	exact, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{TaskID: " tsk_m6_exact "}, now)
	if err != nil {
		t.Fatalf("exact filter: %v", err)
	}
	if len(exact) != 1 {
		t.Fatalf("exact task_id returned %d rows, want 1: %+v", len(exact), exact)
	}
	if exact[0].ID != "tsk_m6_exact" || exact[0].UserID != f.userA.ID || exact[0].RequestID != "tsk_m6_exact_req" ||
		exact[0].ModelID != f.modelID || exact[0].ProviderID != f.provider.ID || exact[0].RouteID != f.routeID ||
		exact[0].Status != domain.TaskCompleted || exact[0].Modality != domain.ModalityImage ||
		exact[0].Endpoint != "/v1/images/generations" || exact[0].CreatedAt != oldCreated ||
		exact[0].CompletedAt == nil || !exact[0].CompletedAt.Equal(oldCompleted) ||
		exact[0].DurationMs != 1250 || exact[0].ResultJSON != `{"output":{"safe":"yes"}}` {
		t.Fatalf("exact task view mismatch: %+v", exact[0])
	}
	prefix, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{TaskID: "tsk_m6_ex", Limit: 50}, now)
	if err != nil || len(prefix) != 0 {
		t.Fatalf("task_id must be exact, got %+v err=%v", prefix, err)
	}

	// Active task duration uses now.
	active, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{TaskID: "tsk_m6_active"}, now)
	if err != nil || len(active) != 1 {
		t.Fatalf("active filter: %+v err=%v", active, err)
	}
	wantActiveMs := now.Sub(activeCreated).Milliseconds()
	if active[0].DurationMs != wantActiveMs || active[0].DurationMs <= 0 {
		t.Fatalf("active duration_ms=%d, want %d", active[0].DurationMs, wantActiveMs)
	}
	if active[0].CompletedAt != nil {
		t.Fatalf("active task should have nil completed_at: %+v", active[0])
	}

	// Clock-skew terminal task clamps to zero.
	skew, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{TaskID: "tsk_m6_skew"}, now)
	if err != nil || len(skew) != 1 || skew[0].DurationMs != 0 {
		t.Fatalf("skew duration mismatch: %+v err=%v", skew, err)
	}

	// UTC date range [2026-12-15, 2026-12-16) contains only the active task.
	dayStart := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	dayEnd := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	mid, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{Since: dayStart, Until: dayEnd}, now)
	if err != nil || len(mid) != 1 || mid[0].ID != "tsk_m6_active" {
		t.Fatalf("date range mismatch: %+v err=%v", mid, err)
	}
	inclusive, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{Since: activeCreated, Until: dayEnd}, now)
	if err != nil || len(inclusive) != 1 || inclusive[0].ID != "tsk_m6_active" {
		t.Fatalf("since must be inclusive: %+v err=%v", inclusive, err)
	}
	exclusive, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{Until: activeCreated}, now)
	if err != nil || len(exclusive) != 1 || exclusive[0].ID != "tsk_m6_exact" {
		t.Fatalf("until must be exclusive: %+v err=%v", exclusive, err)
	}

	// Combined user/status filters and owner-scoped portal listing.
	userA, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{UserID: f.userA.ID, Status: string(domain.TaskCompleted)}, now)
	if err != nil || len(userA) != 1 || userA[0].ID != "tsk_m6_exact" {
		t.Fatalf("admin user/status filter mismatch: %+v err=%v", userA, err)
	}
	if _, err := f.st.ListUserAsyncTasksFiltered(ctx, "", domain.AsyncTaskFilter{}, now); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("empty portal owner must fail closed, got %v", err)
	}
	crossOwner, err := f.st.ListUserAsyncTasksFiltered(ctx, f.userA.ID, domain.AsyncTaskFilter{TaskID: "tsk_m6_exact_extra"}, now)
	if err != nil || len(crossOwner) != 0 {
		t.Fatalf("portal task_id crossed ownership: %+v err=%v", crossOwner, err)
	}
	owned, err := f.st.ListUserAsyncTasksFiltered(ctx, f.userA.ID, domain.AsyncTaskFilter{TaskID: "tsk_m6_active", UserID: f.userB.ID}, now)
	if err != nil || len(owned) != 1 || owned[0].ID != "tsk_m6_active" {
		t.Fatalf("portal owner override must win: %+v err=%v", owned, err)
	}
	limited, err := f.st.ListAsyncTasksFiltered(ctx, domain.AsyncTaskFilter{Limit: 2}, now)
	if err != nil || len(limited) != 2 || limited[0].ID != "tsk_m6_exact_extra" {
		t.Fatalf("limit/order mismatch: %+v err=%v", limited, err)
	}
}
