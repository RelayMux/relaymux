package compute

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/catalog"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ledger"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

func setupComputeTestEnv(t *testing.T, fake *FakeDriver) (*store.Store, *egress.Pool, *Service, domain.ComputeConnection, domain.ComputeArtifact) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-secret-key-for-m8-compute-32bytes",
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pool := egress.NewPool(egress.Options{
		SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
	})
	cat := catalog.NewService(st, pool)
	svc := NewService(st, pool, cat, nil,
		WithEnabled(true),
		WithDrivers(fake),
		WithDrainTiming(2*time.Second, 20*time.Millisecond),
	)
	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{
		BaseCurrency:   domain.Currency("USD"),
		MarginFloorBPS: 0,
	}); err != nil {
		t.Fatalf("init commerce settings: %v", err)
	}

	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name:           "fake-conn",
		Driver:         domain.ComputeDriverFake,
		CredentialJSON: `{"token_id":"ak-secret-12345","token_secret":"as-super-secret-67890"}`,
		EgressMode:     domain.EgressDirect,
		Enabled:        true,
	})
	if err != nil {
		t.Fatalf("create conn: %v", err)
	}
	art, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID:               "art-fake-music-v1",
		Name:             "fake-music",
		Version:          "1.0.0",
		Driver:           domain.ComputeDriverFake,
		Modality:         domain.ModalityAudio,
		ProtocolPluginID: "fake-async-music",
		RuntimeSpecJSON:  `{"gpu":"L4","timeout_sec":240}`,
		ArtifactSHA256:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Enabled:          true,
	})
	if err != nil {
		t.Fatalf("upsert artifact: %v", err)
	}
	return st, pool, svc, conn, art
}

func TestFakeDriverContractCapabilitiesIdempotencyAndReconcile(t *testing.T) {
	ctx := context.Background()
	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" && r.Header.Get("Authorization") == "Bearer wk-fake.ws-secret" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"ok","gpu_awakened":false}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer healthSrv.Close()

	fake := NewFakeDriver(healthSrv.URL, "wk-fake.ws-secret")
	st, _, svc, conn, art := setupComputeTestEnv(t, fake)

	// 1. Capability probing & credential verification with log redaction.
	caps := svc.Capabilities()
	if len(caps) != 1 || caps[0].Driver != domain.ComputeDriverFake || !caps[0].Deploy || !caps[0].Stop {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	verifyJob, err := svc.VerifyConnection(ctx, actor, conn.ID, "verify-idem-1")
	if err != nil || verifyJob.Status != domain.ComputeJobSucceeded {
		t.Fatalf("VerifyConnection failed: job=%+v err=%v", verifyJob, err)
	}
	if strings.Contains(verifyJob.SanitizedLog, "ak-secret-12345") || strings.Contains(verifyJob.SanitizedLog, "as-super-secret-67890") {
		t.Fatalf("verify job log leaked deployment credential: %s", verifyJob.SanitizedLog)
	}

	// 2. Unconfirmed remote outcome -> refuse blind retry -> Reconcile recovers remote running app cleanly.
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug:         "music-uncertain",
		ConnectionID: conn.ID,
		ArtifactID:   art.ID,
		Driver:       domain.ComputeDriverFake,
		AppName:      "rm-music-uncertain",
	})
	if err != nil {
		t.Fatalf("create deployment: %v", err)
	}

	fake.DeployUncertain = true
	fake.DeployCreateOnly = true // Remote app actually came up despite timeout/crash.
	uncertainJob, _, err := svc.Deploy(ctx, actor, dep.ID, "deploy-uncertain-1")
	if !errors.Is(err, ErrUncertainOutcome) {
		t.Fatalf("expected ErrUncertainOutcome, got %v", err)
	}
	if uncertainJob.Status != domain.ComputeJobNeedsReconcile {
		t.Fatalf("expected needs_reconcile, got %s", uncertainJob.Status)
	}
	if strings.Contains(uncertainJob.SanitizedLog, "ak-secret-12345") {
		t.Fatalf("uncertain deploy log leaked credential: %s", uncertainJob.SanitizedLog)
	}

	// Blind retry with a new idempotency key MUST be refused until reconciled.
	_, _, retryErr := svc.Deploy(ctx, actor, dep.ID, "deploy-blind-retry-2")
	if !errors.Is(retryErr, domain.ErrReconcileRequired) {
		t.Fatalf("expected ErrReconcileRequired on blind retry, got %v", retryErr)
	}
	if fake.DeployCalls != 1 {
		t.Fatalf("blind retry should not have called driver.Deploy again; calls=%d", fake.DeployCalls)
	}

	// Reconcile queries remote Observe and converges without a second deploy.
	recJob, recDep, err := svc.Reconcile(ctx, actor, dep.ID, "reconcile-1")
	if err != nil || recJob.Status != domain.ComputeJobSucceeded {
		t.Fatalf("Reconcile failed: job=%+v err=%v", recJob, err)
	}
	if recDep.LifecycleState != domain.ComputeStateDeployed || recDep.BaseURL != healthSrv.URL {
		t.Fatalf("expected reconciled state=deployed base_url=%s, got %+v", healthSrv.URL, recDep)
	}
	resolved, err := st.GetComputeJob(ctx, uncertainJob.ID)
	if err != nil || resolved.Status != domain.ComputeJobSucceeded {
		t.Fatalf("original deployment job not resolved: %s err=%v", resolved.Status, err)
	}
	// Verify remote deploy NEVER auto-published or auto-created a customer model.
	if recDep.PublishedModelID != nil || recDep.PublishedRouteID != nil {
		t.Fatalf("deploy must never auto-publish: %+v", recDep)
	}

	// 3. Duplicate submission idempotency on a fresh deployment.
	fake.DeployUncertain = false
	dep2, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug:         "music-idem",
		ConnectionID: conn.ID,
		ArtifactID:   art.ID,
		Driver:       domain.ComputeDriverFake,
		AppName:      "rm-music-idem",
	})
	if err != nil {
		t.Fatal(err)
	}
	j1, d1, err := svc.Deploy(ctx, actor, dep2.ID, "deploy-idem-key")
	if err != nil || j1.Status != domain.ComputeJobSucceeded || d1.LifecycleState != domain.ComputeStateDeployed {
		t.Fatalf("first deploy failed: job=%+v dep=%+v err=%v", j1, d1, err)
	}
	if strings.Contains(j1.SanitizedLog, "wk-fake.ws-secret") || strings.Contains(j1.SanitizedLog, "ak-secret-12345") {
		t.Fatalf("deploy log leaked secret: %s", j1.SanitizedLog)
	}
	callsAfterFirst := fake.DeployCalls
	j2, _, err := svc.Deploy(ctx, actor, dep2.ID, "deploy-idem-key")
	if err != nil || j2.ID != j1.ID || fake.DeployCalls != callsAfterFirst {
		t.Fatalf("duplicate deploy was not idempotent: j1=%s j2=%s calls=%d/%d err=%v", j1.ID, j2.ID, callsAfterFirst, fake.DeployCalls, err)
	}

	// 4. Restart recovery marks in-flight running jobs as needs_reconcile.
	depID := dep2.ID
	inFlight, _, err := st.CreateOrGetComputeJob(ctx, domain.ComputeJob{
		DeploymentID:   &depID,
		ConnectionID:   conn.ID,
		Revision:       1,
		Action:         domain.ComputeActionDeploy,
		IdempotencyKey: "crash-in-flight",
		Status:         domain.ComputeJobQueued,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = st.StartComputeJob(ctx, inFlight.ID, time.Now().UTC().Add(time.Minute))
	recovered, err := svc.RecoverOnBoot(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverOnBoot expected 1, got %d err=%v", recovered, err)
	}
	afterBoot, _ := st.GetComputeJob(ctx, inFlight.ID)
	if afterBoot.Status != domain.ComputeJobNeedsReconcile {
		t.Fatalf("expected crashed job to become needs_reconcile, got %s", afterBoot.Status)
	}

	// 5. Unsupported action returns typed domain.ErrUnsupportedAction cleanly.
	fake.StopUnsupported = true
	_, _, stopErr := svc.DrainAndStop(ctx, actor, dep.ID, "stop-unsupported-1")
	if !errors.Is(stopErr, domain.ErrUnsupportedAction) {
		t.Fatalf("expected ErrUnsupportedAction, got %v", stopErr)
	}
}

func TestPublishProtectionNeverAutoSellsNeverOverwritesHumanConfig(t *testing.T) {
	ctx := context.Background()
	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}

	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" && r.Header.Get("Authorization") == "Bearer wk-pub.ws-pub" {
			_, _ = io.WriteString(w, `{"status":"ok"}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer healthSrv.Close()

	fake := NewFakeDriver(healthSrv.URL, "wk-pub.ws-pub")
	st, _, svc, conn, art := setupComputeTestEnv(t, fake)

	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "music-pub", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: domain.ComputeDriverFake, AppName: "rm-music-pub",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, dep, err = svc.Deploy(ctx, actor, dep.ID, "pub-deploy-1")
	if err != nil {
		t.Fatal(err)
	}

	// Publish BEFORE health check must fail with ErrDeploymentNotHealthy.
	_, err = svc.Publish(ctx, actor, dep.ID, PublishRequest{
		ModelID:      "ace-step-1.5",
		BillingMode:  domain.BillingPerCall,
		FixedMicro:   1_000_000,
		CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":200000}]}]}`,
	})
	if !errors.Is(err, domain.ErrDeploymentNotHealthy) {
		t.Fatalf("expected ErrDeploymentNotHealthy before health check, got %v", err)
	}

	// Run CPU-only health verification.
	dep, err = svc.HealthCheck(ctx, actor, dep.ID)
	if err != nil || dep.LifecycleState != domain.ComputeStateHealthy {
		t.Fatalf("HealthCheck failed: dep=%+v err=%v", dep, err)
	}

	// Publish with negative margin (cost > retail) MUST fail and leave NO model exposed.
	_, err = svc.Publish(ctx, actor, dep.ID, PublishRequest{
		ModelID:             "ace-lossy",
		DisplayName:         "Lossy Model",
		BillingMode:         domain.BillingPerCall,
		FixedMicro:          100_000,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":500000}]}]}`,
		VisibleInStorefront: true,
	})
	if !errors.Is(err, domain.ErrMarginInversion) {
		t.Fatalf("expected ErrMarginInversion, got %v", err)
	}
	if _, getErr := st.GetModel(ctx, "ace-lossy"); !errors.Is(getErr, domain.ErrNotFound) {
		t.Fatalf("failed publish must not leave model exposed, got err=%v", getErr)
	}

	// Pre-seed a human-maintained model and publish a managed route onto it:
	// human display name, retail price, access_mode, and storefront visibility MUST remain untouched.
	humanModel, err := st.UpsertModel(ctx, domain.Model{
		ID:                  "ace-human-owned",
		DisplayName:         "Human Curated Music Pro",
		Modality:            domain.ModalityAudio,
		AccessMode:          domain.AccessWhitelistOnly,
		BillingMode:         domain.BillingPerCall,
		FixedMicro:          2_500_000,
		VisibleInStorefront: false,
		Enabled:             true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pubRes, err := svc.Publish(ctx, actor, dep.ID, PublishRequest{
		ModelID:             humanModel.ID,
		DisplayName:         "SHOULD NOT OVERWRITE",
		AccessMode:          domain.AccessPublic,
		BillingMode:         domain.BillingPerCall,
		FixedMicro:          999_999,
		VisibleInStorefront: true,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":200000}]}]}`,
	})
	if err != nil {
		t.Fatalf("publish onto human model failed: %v", err)
	}
	afterModel, err := st.GetModel(ctx, humanModel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterModel.DisplayName != "Human Curated Music Pro" || afterModel.FixedMicro != 2_500_000 ||
		afterModel.AccessMode != domain.AccessWhitelistOnly || afterModel.VisibleInStorefront {
		t.Fatalf("publish overwrote human-maintained model config: %+v", afterModel)
	}
	if pubRes.Route.PluginID != art.ProtocolPluginID || !pubRes.Route.Enabled {
		t.Fatalf("unexpected published route: %+v", pubRes.Route)
	}
}

func TestSelectDrainAdmitRaceAndInFlightOldVersionZeroInterruption(t *testing.T) {
	ctx := context.Background()
	actor := domain.Actor{UserID: "usr_admin", IP: "127.0.0.1"}

	// Mock upstream worker that tracks bearer auth on submit & poll.
	var (
		pollReady atomic.Bool
		authSeen  atomic.Int32
	)
	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer wk-race.ws-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		authSeen.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/health":
			_, _ = io.WriteString(w, `{"status":"ok","gpu_awakened":false}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/music":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"up_job_1","status":"queued"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/music/up_job_1":
			if !pollReady.Load() {
				_, _ = io.WriteString(w, `{"id":"up_job_1","status":"running"}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"up_job_1","status":"completed","audio_format":"mp3","duration_seconds":15}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer workerSrv.Close()

	fake := NewFakeDriver(workerSrv.URL, "wk-race.ws-secret")
	st, pool, svc, conn, art := setupComputeTestEnv(t, fake)

	// Install a minimal async Goja plugin matching art.ProtocolPluginID.
	const fakePluginJS = `
function manifest() {
  return { id: "fake-async-music", version: "1.0.0", modality: "audio", endpoints: ["/v1/audio/music"], async: true, poll_interval_ms: 50, timeout_sec: 120 };
}
function submit(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var r = host.http.request({ method: "POST", url: base + "/v1/audio/music", headers: { "Authorization": "Bearer " + ctx.provider.api_key, "Content-Type": "application/json" }, body: JSON.stringify(ctx.request || {}) });
  if (r.status !== 202) return { status: "failed", error_code: "http_" + r.status, error_message: "submit failed" };
  var d = JSON.parse(r.body);
  return { status: "in_progress", upstream_task_id: d.id, poll_after_ms: 20 };
}
function poll(ctx) {
  var base = String(ctx.provider.base_url || "").replace(/\/+$/, "");
  var r = host.http.request({ method: "GET", url: base + "/v1/audio/music/" + ctx.upstream_task_id, headers: { "Authorization": "Bearer " + ctx.provider.api_key } });
  var d = JSON.parse(r.body || "{}");
  if (d.status === "completed") return { status: "completed", result: { audio_format: d.audio_format, duration_seconds: d.duration_seconds }, usage: { calls: 1 } };
  return { status: "in_progress", poll_after_ms: 20 };
}
function cancel() { return { cancelled: true }; }
function normalizeUsage() { return { calls: 1 }; }
module.exports = { manifest: manifest, submit: submit, poll: poll, cancel: cancel, normalizeUsage: normalizeUsage };
`
	_, err := st.UpsertPlugin(ctx, actor, domain.PluginBundle{
		ID: art.ProtocolPluginID, Version: "1.0.0", Modality: domain.ModalityAudio,
		ManifestJSON: `{"id":"fake-async-music"}`, SourceJS: fakePluginJS, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Deploy -> Health -> Publish.
	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug: "music-race", ConnectionID: conn.ID, ArtifactID: art.ID, Driver: domain.ComputeDriverFake, AppName: "rm-music-race",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, dep, err = svc.Deploy(ctx, actor, dep.ID, "race-deploy-1")
	if err != nil {
		t.Fatal(err)
	}
	dep, err = svc.HealthCheck(ctx, actor, dep.ID)
	if err != nil {
		t.Fatal(err)
	}
	pubRes, err := svc.Publish(ctx, actor, dep.ID, PublishRequest{
		ModelID:             "ace-race",
		DisplayName:         "ACE Race",
		BillingMode:         domain.BillingPerCall,
		FixedMicro:          1_000_000,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":200000}]}]}`,
		VisibleInStorefront: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed customer + API key.
	authSvc := auth.NewService(st)
	cust, err := authSvc.CreateUser(ctx, "race-user@example.test", "StrongPass1!", domain.RoleUser, 10_000_000)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := authSvc.CreateAPIKey(ctx, cust.ID, "k1", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	authCtx := auth.AuthContext{
		User:   cust,
		Key:    key,
		Limits: domain.EffectiveUserLimits{AllowedModels: []string{"*"}, MaxAsyncTasks: 10},
	}

	cat := catalog.NewService(st, pool)
	rt := router.New(st)
	ldg := ledger.NewService(st, ledger.DefaultHoldConfig())
	med := media.NewService(st, pool)
	plugRt := pluginrt.NewRuntime(pool)

	// Part A: Admit an existing in-flight task BEFORE drain starts.
	mmBase := multimodal.NewService(st, pool, cat, rt, ldg, med, plugRt, nil)
	inFlightResp, err := mmBase.Submit(ctx, multimodal.SubmitRequest{
		RequestID: "req_inflight_1", Auth: authCtx, Model: pubRes.Model,
		Endpoint: "/v1/audio/music", Payload: map[string]any{"prompt": "lo-fi"}, PreferAsync: true,
	})
	if err != nil || !inFlightResp.Async {
		t.Fatalf("submit in-flight task failed: %+v err=%v", inFlightResp, err)
	}
	// Drive queued -> in_progress.
	if err := mmBase.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Part B: Race a second request: SelectCandidates succeeds, then DrainAndStop executes BEFORE AdmitAsyncTask!
	var (
		drainStarted = make(chan struct{})
		drainDone    = make(chan error, 1)
		stopCalledAt atomic.Int64
		statusAtStop atomic.Value
		once         sync.Once
	)
	fake.OnStop = func(_ domain.ComputeDeployment) {
		if task, err := st.GetAsyncTask(ctx, inFlightResp.Task.ID, false); err == nil {
			statusAtStop.Store(task.Status)
		}
		stopCalledAt.Store(time.Now().UnixNano())
	}

	mmRaced := multimodal.NewService(st, pool, cat, rt, ldg, med, plugRt, nil,
		multimodal.WithBeforeAdmitHook(func(_ context.Context, _ string) {
			once.Do(func() {
				go func() {
					_, _, dErr := svc.DrainAndStop(ctx, actor, dep.ID, "drain-race-1")
					drainDone <- dErr
				}()
				// Wait until BeginRouteDrain flips route.drain_state to 'draining'.
				for range 100 {
					r, _ := st.GetRoute(ctx, pubRes.Route.ID)
					if r.DrainState == domain.RouteDrainDraining {
						close(drainStarted)
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			})
			<-drainStarted
		}),
	)

	_, raceErr := mmRaced.Submit(ctx, multimodal.SubmitRequest{
		RequestID: "req_raced_after_drain", Auth: authCtx, Model: pubRes.Model,
		Endpoint: "/v1/audio/music", Payload: map[string]any{"prompt": "should be rejected"}, PreferAsync: true,
	})
	if !errors.Is(raceErr, domain.ErrRouteDraining) {
		t.Fatalf("expected pre-selected request racing drain to fail with ErrRouteDraining, got %v", raceErr)
	}

	// Confirm remote Stop has NOT been invoked yet because req_inflight_1 is still active!
	if stopCalledAt.Load() != 0 {
		t.Fatal("driver.Stop was called prematurely while an in-flight task was still active")
	}

	// Complete the in-flight task while route is draining: Poller MUST still have old provider & credentials!
	pollReady.Store(true)
	// Force next_poll_at due immediately so ProcessOnce polls right away.
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), inFlightResp.Task.ID)
	if err := mmBase.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller failed during drain: %v", err)
	}

	finishedTask, err := st.GetAsyncTask(ctx, inFlightResp.Task.ID, false)
	if err != nil || finishedTask.Status != domain.TaskCompleted {
		t.Fatalf("expected old in-flight task to complete cleanly during drain, got %+v err=%v", finishedTask, err)
	}

	// Now DrainAndStop should observe 0 active tasks and invoke remote Stop cleanly.
	if err := <-drainDone; err != nil {
		t.Fatalf("DrainAndStop failed: %v", err)
	}
	if stopCalledAt.Load() == 0 {
		t.Fatal("expected driver.Stop to be called after old task completion")
	}
	if gotStatus := statusAtStop.Load(); gotStatus != domain.TaskCompleted {
		t.Fatalf("expected old task status to be completed when driver.Stop ran, got %v", gotStatus)
	}

	// Verify exact int64 billing settlement occurred on the completed task (1_000_000 charged, 0 held).
	custAfter, _ := st.GetUserByID(ctx, cust.ID)
	if custAfter.BalanceMicro != 9_000_000 || custAfter.HeldMicro != 0 {
		t.Fatalf("expected exact int64 settlement balance=9000000 held=0, got balance=%d held=%d", custAfter.BalanceMicro, custAfter.HeldMicro)
	}

	// A post-stop audit must be idempotent, including when the cloud has evicted the app.
	for _, state := range []RemoteState{RemoteStateStopped, RemoteStateNotFound} {
		if state == RemoteStateNotFound {
			fake.mu.Lock()
			delete(fake.apps, dep.AppName)
			fake.mu.Unlock()
		}
		_, audited, err := svc.Reconcile(ctx, actor, dep.ID, "audit-"+string(state))
		if err != nil || audited.LifecycleState != domain.ComputeStateStopped {
			t.Fatalf("post-stop reconciliation (%s) returned %s, err=%v", state, audited.LifecycleState, err)
		}
	}

	// Verify serialized deployment JSON never leaks InferenceSecret.
	depFinal, _ := st.GetComputeDeployment(ctx, dep.ID, false)
	rawDep, _ := json.Marshal(depFinal)
	if strings.Contains(string(rawDep), "wk-race.ws-secret") {
		t.Fatalf("ComputeDeployment JSON leaked inference secret: %s", string(rawDep))
	}
	if depFinal.LifecycleState != domain.ComputeStateStopped || authSeen.Load() < 3 {
		t.Fatalf("expected stopped state and bearer auth on health/submit/poll, state=%s authSeen=%d", depFinal.LifecycleState, authSeen.Load())
	}
}
