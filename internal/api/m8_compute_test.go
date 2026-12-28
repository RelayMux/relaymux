package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM8ComputeDisabledNoRunnerStartsAndServesCleanly(t *testing.T) {
	// Default server with ZERO compute options, ZERO Runner binary, ZERO Modal CLI, ZERO credentials.
	srv, _ := openM1TestServer(t)
	ctx := t.Context()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "norunner-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}

	// 1. /health and /api/v1/public/models respond 200 cleanly.
	for _, path := range []string{"/health", "/api/v1/public/models"} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, body=%s", path, w.Code, w.Body.String())
		}
	}

	// 2. Admin compute status reports enabled=false cleanly.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/compute/status", nil)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET compute/status = %d body=%s", w.Code, w.Body.String())
	}
	var stResp struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &stResp)
	if stResp.Enabled {
		t.Fatal("expected compute enabled=false by default without Runner/credentials")
	}

	// 3. Attempting a compute deploy action when disabled returns 503 compute_disabled.
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/compute/deployments/cdp_none/deploy", strings.NewReader(`{}`))
	postReq.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
	postReq.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
	w2 := httptest.NewRecorder()
	srv.ServeHTTP(w2, postReq)
	if w2.Code != http.StatusServiceUnavailable || !strings.Contains(w2.Body.String(), "compute_disabled") {
		t.Fatalf("expected 503 compute_disabled, got %d body=%s", w2.Code, w2.Body.String())
	}
}

func TestM8ACEStep15ClosedLoopAdminPublishMusicInvokeMediaCustodyBillingAndDrainStop(t *testing.T) {
	ctx := t.Context()

	// 1. Mock S3 server for white-label audio media custody.
	var (
		s3Mu      sync.Mutex
		s3Objects = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			s3Mu.Lock()
			s3Objects[key] = body
			s3Mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			s3Mu.Lock()
			data, ok := s3Objects[key]
			s3Mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	// 2. Mock ACE-Step 1.5 two-tier Modal worker (CPU /health, 202 submit, poll, protected same-origin /content).
	const modalBearer = "wk-ace-e2e.ws-secret-e2e"
	audioBytes := bytes.Repeat([]byte("MP3FRAME"), 8192) // 64 KiB synthetic music output
	workerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+modalBearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/health":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"ok","model":"ace-step-1.5","gpu_awakened":false}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/audio/music":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"ace_0123456789abcdef01234567","status":"queued"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/music/ace_0123456789abcdef01234567":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"ace_0123456789abcdef01234567","status":"completed","audio_format":"mp3","mime_type":"audio/mpeg","duration_seconds":15,"observation":{"gpu_elapsed_sec":5.8}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/audio/music/ace_0123456789abcdef01234567/content":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audioBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer workerSrv.Close()

	fakeDrv := compute.NewFakeDriver(workerSrv.URL, modalBearer)

	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-m8-closed-loop-secret-key-32b",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	srv, err := NewServer(st, nil, "test-m8", nil,
		WithEgressOptions(egress.Options{
			SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
		}),
		WithComputeOptions(
			compute.WithEnabled(true),
			compute.WithDrivers(fakeDrv),
			compute.WithDrainTiming(2*time.Second, 20*time.Millisecond),
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "m8-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}

	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.Currency("USD"), MarginFloorBPS: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Bucket: "rm-audio", Region: "us-east-1",
		AccessKeyID: "ak-m8", SecretAccessKey: "sk-m8", ForcePathStyle: true,
		SignedURLTTLSec: 900, RetentionDays: 7, MaxStageBytes: 8 * 1024 * 1024,
	}, false); err != nil {
		t.Fatal(err)
	}

	// Register fake-driver artifact pointing to the REAL embedded `ace-step-music` Goja plugin!
	fakeArt, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-fake-ace-step-1-5", Name: "ACE-Step 1.5 (Fake)", Version: "1.5.0",
		Driver: domain.ComputeDriverFake, Modality: domain.ModalityAudio,
		ProtocolPluginID: "ace-step-music", RuntimeSpecJSON: `{"gpu":"L4"}`,
		ArtifactSHA256: strings.Repeat("a", 64), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	adminCall := func(method, url string, body any, want int) []byte {
		t.Helper()
		var rBody io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rBody = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, url, rBody)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d want=%d body=%s", method, url, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}

	// Step A: Admin creates connection, verifies, creates deployment, deploys, runs CPU health, and publishes.
	var conn domain.ComputeConnection
	_ = json.Unmarshal(adminCall(http.MethodPost, "/api/v1/admin/compute/connections", map[string]any{
		"name":            "fake-modal-e2e",
		"driver":          "fake",
		"credential_json": `{"token_id":"ak-e2e-cred","token_secret":"as-e2e-cred"}`,
		"egress_mode":     "direct",
	}, http.StatusCreated), &conn)

	adminCall(http.MethodPost, "/api/v1/admin/compute/connections/"+conn.ID+"/verify", map[string]any{}, http.StatusOK)

	var dep domain.ComputeDeployment
	_ = json.Unmarshal(adminCall(http.MethodPost, "/api/v1/admin/compute/deployments", map[string]any{
		"slug": "ace-step-1-5", "connection_id": conn.ID, "artifact_id": fakeArt.ID, "app_name": "rm-ace-e2e",
	}, http.StatusCreated), &dep)

	waitDeploymentJob := func(depID, jobID string, wantState domain.ComputeDeploymentState) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			raw := adminCall(http.MethodGet, "/api/v1/admin/compute/deployments/"+depID, nil, http.StatusOK)
			var detail struct {
				Deployment domain.ComputeDeployment `json:"deployment"`
				Jobs       []domain.ComputeJob      `json:"jobs"`
			}
			_ = json.Unmarshal(raw, &detail)
			for _, j := range detail.Jobs {
				if j.ID == jobID && j.Status == domain.ComputeJobSucceeded && detail.Deployment.LifecycleState == wantState {
					return
				}
				if j.ID == jobID && (j.Status == domain.ComputeJobFailed || j.Status == domain.ComputeJobNeedsReconcile) {
					t.Fatalf("job %s ended unexpectedly: status=%s err=%s", jobID, j.Status, j.ErrorMessage)
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for deployment %s job %s -> %s (got %s)", depID, jobID, wantState, detail.Deployment.LifecycleState)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}

	var deployAccepted struct {
		Job        domain.ComputeJob        `json:"job"`
		Deployment domain.ComputeDeployment `json:"deployment"`
	}
	_ = json.Unmarshal(adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "e2e-dep-1"}, http.StatusAccepted), &deployAccepted)
	if deployAccepted.Job.ID == "" || deployAccepted.Deployment.LifecycleState != domain.ComputeStateDeploying {
		t.Fatalf("expected accepted deploying response, got %+v", deployAccepted)
	}
	waitDeploymentJob(dep.ID, deployAccepted.Job.ID, domain.ComputeStateDeployed)
	// Replaying the same idempotency_key after completion returns 200 OK with the succeeded job.
	adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "e2e-dep-1"}, http.StatusOK)
	adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/health", map[string]any{}, http.StatusOK)
	adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/publish", map[string]any{
		"model_id":              "ace-step-1.5",
		"display_name":          "ACE-Step 1.5 Music",
		"billing_mode":          "per_call",
		"fixed_micro":           200_000,
		"cost_spec_json":        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
		"visible_in_storefront": true,
	}, http.StatusOK)

	// Step B: Customer invokes POST /v1/audio/music using virtual API key.
	cust, err := srv.AuthService().CreateUser(ctx, "music-cust@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKeySecret, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "music-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	musicReq := httptest.NewRequest(http.MethodPost, "/v1/audio/music", strings.NewReader(`{"model":"ace-step-1.5","prompt":"Warm lo-fi piano","instrumental":true,"duration":15,"audio_format":"mp3"}`))
	musicReq.Header.Set("Authorization", "Bearer "+apiKeySecret)
	musicReq.Header.Set("Idempotency-Key", "same-music")
	replay := musicReq.Clone(ctx)
	replay.Body = io.NopCloser(strings.NewReader(`{"model":"ace-step-1.5","prompt":"Warm lo-fi piano","instrumental":true,"duration":15,"audio_format":"mp3"}`))
	musicReq.Header.Set("Content-Type", "application/json")
	musicW := httptest.NewRecorder()
	srv.ServeHTTP(musicW, musicReq)
	if musicW.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/audio/music = %d body=%s", musicW.Code, musicW.Body.String())
	}
	var queuedTask struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(musicW.Body.Bytes(), &queuedTask)

	replayed := httptest.NewRecorder()
	srv.ServeHTTP(replayed, replay)
	var same struct {
		ID string `json:"id"`
	}
	if replayed.Code != http.StatusAccepted || json.Unmarshal(replayed.Body.Bytes(), &same) != nil || same.ID != queuedTask.ID {
		t.Fatalf("duplicate task: status=%d id=%q", replayed.Code, same.ID)
	}
	// Step C: Poller drives queued -> in_progress -> completed + Go-side protected same-origin audio streaming!
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller submit pass: %v", err)
	}
	old, err := st.GetComputeDeployment(ctx, dep.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	next, err := st.CreateComputeDeployment(ctx, domain.Actor{UserID: "test"}, domain.ComputeDeployment{Slug: "next", Series: old.Series, Revision: 2, AppName: "new-worker", RemoteAppID: "new-ref", Driver: old.Driver, ConnectionID: old.ConnectionID, ArtifactID: old.ArtifactID, BaseURL: "https://other.invalid", InferenceSecret: rand.Text(), LifecycleState: domain.ComputeStateHealthy, HealthStatus: "healthy"})
	if err != nil {
		t.Fatal(err)
	}
	replace := compute.PublishRequest{ModelID: "ace-step-1.5", ReplaceDeploymentID: old.ID, CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":60000}]}]}`}
	second, err := srv.compute.Publish(ctx, domain.Actor{UserID: "test"}, next.ID, replace)
	if err != nil {
		t.Fatal(err)
	}
	oldRoute, err := st.GetRoute(ctx, *old.PublishedRouteID)
	if err != nil || oldRoute.Enabled || !second.Route.Enabled || second.Provider.ID == *old.PublishedProviderID {
		t.Fatalf("revision overlap: %v", err)
	}
	// A subsequent plugin upgrade must not change the code polling the original revision.
	plugin, err := st.GetPlugin(ctx, oldRoute.PluginID)
	if err != nil {
		t.Fatal(err)
	}
	plugin.Version = "test-next"
	plugin.SourceJS = "throw new Error('new adapter is incompatible with the original job')"
	if _, err = st.UpsertPlugin(ctx, domain.Actor{UserID: "test"}, plugin); err != nil {
		t.Fatal(err)
	}
	_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), queuedTask.ID)
	if err := srv.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatalf("poller poll+stage pass: %v", err)
	}

	// Step D: Customer fetches task result -> white-label signed /v1/media/{id} URL, zero secret/vendor leak!
	taskReq := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+queuedTask.ID, nil)
	taskReq.Header.Set("Authorization", "Bearer "+apiKeySecret)
	taskW := httptest.NewRecorder()
	srv.ServeHTTP(taskW, taskReq)
	if taskW.Code != http.StatusOK {
		t.Fatalf("GET /v1/tasks = %d body=%s", taskW.Code, taskW.Body.String())
	}
	rawTask := taskW.Body.String()
	for _, secret := range []string{modalBearer, "ak-e2e-cred", "as-e2e-cred", workerSrv.URL} {
		if strings.Contains(rawTask, secret) {
			t.Fatalf("customer task response leaked %q: %s", secret, rawTask)
		}
	}
	var taskView struct {
		Status string `json:"status"`
		Result struct {
			Audio struct {
				URL       string `json:"url"`
				SizeBytes int64  `json:"size_bytes"`
			} `json:"audio"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(rawTask), &taskView)
	if taskView.Status != "completed" || !strings.HasPrefix(taskView.Result.Audio.URL, "/v1/media/") || taskView.Result.Audio.SizeBytes != int64(len(audioBytes)) {
		t.Fatalf("unexpected completed music task view: %s", rawTask)
	}

	// Step E: Customer downloads the white-label signed media URL and receives exact audio bytes.
	mediaW := httptest.NewRecorder()
	srv.ServeHTTP(mediaW, httptest.NewRequest(http.MethodGet, taskView.Result.Audio.URL, nil))
	if mediaW.Code != http.StatusOK || !bytes.Equal(mediaW.Body.Bytes(), audioBytes) {
		t.Fatalf("GET signed media = %d len=%d want=%d", mediaW.Code, mediaW.Body.Len(), len(audioBytes))
	}

	// Step F: Exact int64 fixed-price settlement (200_000 micro deducted, 0 held).
	custAfter, _ := st.GetUserByID(ctx, cust.ID)
	if custAfter.BalanceMicro != 800_000 || custAfter.HeldMicro != 0 {
		t.Fatalf("expected exact int64 balance=800000 held=0, got balance=%d held=%d", custAfter.BalanceMicro, custAfter.HeldMicro)
	}

	replace.ReplaceDeploymentID = next.ID
	rollback, err := srv.compute.Publish(ctx, domain.Actor{UserID: "test"}, old.ID, replace)
	if err != nil || !rollback.Route.Enabled || rollback.Route.ID != oldRoute.ID {
		t.Fatalf("rollback: %v", err)
	}
	after, err := st.GetRoute(ctx, second.Route.ID)
	if err != nil || after.Enabled {
		t.Fatal("replacement still enabled", err)
	}
	// Step G: Admin executes Drain & Stop cleanly.
	var stopAccepted struct {
		Job domain.ComputeJob `json:"job"`
	}
	_ = json.Unmarshal(adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/drain-stop", map[string]any{"idempotency_key": "e2e-stop-1"}, http.StatusAccepted), &stopAccepted)
	waitDeploymentJob(dep.ID, stopAccepted.Job.ID, domain.ComputeStateStopped)
	finalDep, _ := st.GetComputeDeployment(ctx, dep.ID, false)
	if finalDep.LifecycleState != domain.ComputeStateStopped {
		t.Fatalf("expected stopped deployment, got %s", finalDep.LifecycleState)
	}
}

type slowAPIDeployDriver struct {
	*compute.FakeDriver
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (d *slowAPIDeployDriver) Deploy(ctx context.Context, dctx compute.DriverContext, spec compute.DeploySpec) (compute.DeployResult, error) {
	d.once.Do(func() { close(d.started) })
	select {
	case <-d.release:
		return d.FakeDriver.Deploy(ctx, dctx, spec)
	case <-ctx.Done():
		return compute.DeployResult{}, ctx.Err()
	}
}

func TestM8AdminDeployAsyncSurvivesHTTPDisconnect(t *testing.T) {
	ctx := t.Context()
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok","gpu_awakened":false}`)
	}))
	defer healthSrv.Close()
	drv := &slowAPIDeployDriver{
		FakeDriver: compute.NewFakeDriver(healthSrv.URL, "wk-slow.ws-secret"),
		started:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-m8-async-http-disconnect-32",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	srv, err := NewServer(st, nil, "test-m8-async", nil,
		WithEgressOptions(egress.Options{
			SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}},
		}),
		WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(drv)),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "async-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCommerceSettings(ctx, domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}, domain.CommerceSettings{BaseCurrency: domain.Currency("CNY"), MarginFloorBPS: 0}); err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	fakeArt, err := st.UpsertComputeArtifact(ctx, domain.ComputeArtifact{
		ID: "art-fake-async", Name: "Async Fake", Version: "1.0.0",
		Driver: domain.ComputeDriverFake, Modality: domain.ModalityAudio,
		ProtocolPluginID: "ace-step-music", RuntimeSpecJSON: `{"gpu":"L4"}`,
		ArtifactSHA256: strings.Repeat("b", 64), Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	doReq := func(reqCtx context.Context, method, path string, body any) *httptest.ResponseRecorder {
		var rBody io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rBody).WithContext(reqCtx)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	var conn domain.ComputeConnection
	_ = json.Unmarshal(doReq(ctx, http.MethodPost, "/api/v1/admin/compute/connections", map[string]any{
		"name": "fake-async", "driver": "fake",
		"credential_json": `{"token_id":"ak-1","token_secret":"as-1"}`, "egress_mode": "direct",
	}).Body.Bytes(), &conn)
	var dep domain.ComputeDeployment
	_ = json.Unmarshal(doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments", map[string]any{
		"slug": "ace-async", "connection_id": conn.ID, "artifact_id": fakeArt.ID, "app_name": "rm-ace-async",
	}).Body.Bytes(), &dep)

	// Trigger deploy with a request context that cancels immediately after HTTP 202 (browser reload).
	reqCtx, cancelReq := context.WithCancel(ctx)
	w := doReq(reqCtx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "http-async-1"})
	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d body=%s", w.Code, w.Body.String())
	}
	var accepted struct {
		Job domain.ComputeJob `json:"job"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &accepted)
	select {
	case <-drv.started:
	case <-time.After(2 * time.Second):
		t.Fatal("background deploy never reached driver")
	}
	cancelReq()

	// Replay with same key returns 202 while running; a new key returns 409 Conflict.
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "http-async-1"}); r.Code != http.StatusAccepted {
		t.Fatalf("expected 202 on in-flight idempotent replay, got %d body=%s", r.Code, r.Body.String())
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "http-async-2"}); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 on concurrent blind retry, got %d body=%s", r.Code, r.Body.String())
	}

	// Unblock driver and confirm background deploy finishes to deployed + succeeded.
	close(drv.release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		r := doReq(ctx, http.MethodGet, "/api/v1/admin/compute/deployments/"+dep.ID, nil)
		var detail struct {
			Deployment domain.ComputeDeployment `json:"deployment"`
			Jobs       []domain.ComputeJob      `json:"jobs"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &detail)
		if detail.Deployment.LifecycleState == domain.ComputeStateDeployed && len(detail.Jobs) > 0 && detail.Jobs[0].Status == domain.ComputeJobSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("deploy did not converge after caller disconnect: %s", r.Body.String())
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Publish -> drain-stop -> delete -> recreate SAME slug/app_name -> deploy -> publish must succeed without providers_name_key collision.
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/health", map[string]any{}); r.Code != http.StatusOK {
		t.Fatalf("health failed: %d body=%s", r.Code, r.Body.String())
	}
	pubPayload := map[string]any{
		"model_id":              "ace-async-model",
		"display_name":          "ACE Async",
		"billing_mode":          "per_call",
		"fixed_micro":           200_000,
		"cost_spec_json":        `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
		"visible_in_storefront": true,
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/publish", pubPayload); r.Code != http.StatusOK {
		t.Fatalf("initial publish failed: %d body=%s", r.Code, r.Body.String())
	}

	// DELETE while still published returns 409 Conflict; after drain-stop (stopped), DELETE returns 200 OK and removes the record.
	if r := doReq(ctx, http.MethodDelete, "/api/v1/admin/compute/deployments/"+dep.ID, nil); r.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting published deployment, got %d body=%s", r.Code, r.Body.String())
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/drain-stop", map[string]any{"idempotency_key": "http-stop-del-1"}); r.Code != http.StatusAccepted && r.Code != http.StatusOK {
		t.Fatalf("drain-stop failed: %d body=%s", r.Code, r.Body.String())
	}
	stopDeadline := time.Now().Add(3 * time.Second)
	for {
		r := doReq(ctx, http.MethodGet, "/api/v1/admin/compute/deployments/"+dep.ID, nil)
		var detail struct {
			Deployment domain.ComputeDeployment `json:"deployment"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &detail)
		if detail.Deployment.LifecycleState == domain.ComputeStateStopped {
			break
		}
		if time.Now().After(stopDeadline) {
			t.Fatalf("deployment never reached stopped: %s", r.Body.String())
		}
		time.Sleep(15 * time.Millisecond)
	}
	if r := doReq(ctx, http.MethodDelete, "/api/v1/admin/compute/deployments/"+dep.ID, nil); r.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting stopped deployment, got %d body=%s", r.Code, r.Body.String())
	}
	if r := doReq(ctx, http.MethodGet, "/api/v1/admin/compute/deployments/"+dep.ID, nil); r.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d body=%s", r.Code, r.Body.String())
	}

	// Recreate with the EXACT same slug & app_name, deploy, health-check, and republish -> must succeed with 200 OK!
	var dep2 domain.ComputeDeployment
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments", map[string]any{
		"slug": "ace-async", "connection_id": conn.ID, "artifact_id": fakeArt.ID, "app_name": "rm-ace-async",
	}); r.Code != http.StatusCreated {
		t.Fatalf("recreate deployment failed: %d body=%s", r.Code, r.Body.String())
	} else {
		_ = json.Unmarshal(r.Body.Bytes(), &dep2)
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep2.ID+"/deploy", map[string]any{"idempotency_key": "http-async-redeploy-1"}); r.Code != http.StatusAccepted && r.Code != http.StatusOK {
		t.Fatalf("redeploy failed: %d body=%s", r.Code, r.Body.String())
	}
	redeployDeadline := time.Now().Add(3 * time.Second)
	for {
		r := doReq(ctx, http.MethodGet, "/api/v1/admin/compute/deployments/"+dep2.ID, nil)
		var detail struct {
			Deployment domain.ComputeDeployment `json:"deployment"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &detail)
		if detail.Deployment.LifecycleState == domain.ComputeStateDeployed {
			break
		}
		if time.Now().After(redeployDeadline) {
			t.Fatalf("redeploy did not converge: %s", r.Body.String())
		}
		time.Sleep(15 * time.Millisecond)
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep2.ID+"/health", map[string]any{}); r.Code != http.StatusOK {
		t.Fatalf("redeploy health failed: %d body=%s", r.Code, r.Body.String())
	}
	if r := doReq(ctx, http.MethodPost, "/api/v1/admin/compute/deployments/"+dep2.ID+"/publish", pubPayload); r.Code != http.StatusOK {
		t.Fatalf("republish after delete failed (providers_name_key collision?): %d body=%s", r.Code, r.Body.String())
	}
}

func TestM8StartupSyncsStaleBuiltinModalArtifactsForUpgrade(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       ":memory:",
		SecretKey: "test-issue36-upgrade-sync-32byte",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	// Simulate an older DB carrying stale SHA-256 digests for both Issue #36 artifacts
	// (art-modal-lokarts-cv-onnx-v1 and art-modal-sheetsage2-v1).
	staleDigests := map[string]string{
		"art-modal-lokarts-cv-onnx-v1": "881f91f97df18ef99e49978f236d107c06772d44c6457334be1da6954c2a3fc4",
		"art-modal-sheetsage2-v1":      "ace68e254627084954822235e31a825a4db6e508a158dfc73247c7f19e17c972",
	}
	wantByID := map[string]domain.ComputeArtifact{}
	for _, art := range compute.BuiltinArtifacts() {
		wantByID[art.ID] = art
		if staleSHA, ok := staleDigests[art.ID]; ok {
			old := art
			old.ArtifactSHA256 = staleSHA
			if _, err := st.UpsertComputeArtifact(ctx, old); err != nil {
				t.Fatalf("seed stale %s: %v", art.ID, err)
			}
		}
	}

	// Booting NewServer runs seedBuiltinComputeArtifacts and must automatically sync stale rows.
	modalDrv := compute.NewModalDriver(compute.ModalDriverConfig{SocketPath: t.TempDir() + "/modal.sock"})
	srv, err := NewServer(st, nil, "test-issue36", nil,
		WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(modalDrv)),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	for id := range staleDigests {
		got, err := st.GetComputeArtifact(ctx, id)
		if err != nil {
			t.Fatalf("GetComputeArtifact(%s): %v", id, err)
		}
		if got.ArtifactSHA256 != wantByID[id].ArtifactSHA256 {
			t.Fatalf("%s sha not synced on startup: got %s want %s", id, got.ArtifactSHA256, wantByID[id].ArtifactSHA256)
		}
	}

	// Verify deployments referencing the synced artifacts pass trustedModalBundle validation (scaledown view resolves cleanly).
	actor := domain.Actor{UserID: "admin"}
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name: "modal-upg", Driver: domain.ComputeDriverModal,
		CredentialJSON: `{"token_id":"ak-upg","token_secret":"as-upg"}`, EgressMode: domain.EgressDirect, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for id, slug := range map[string]string{
		"art-modal-lokarts-cv-onnx-v1": "lokarts-cv-onnx",
		"art-modal-sheetsage2-v1":      "sheetsage2",
	} {
		dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
			Slug: slug, ConnectionID: conn.ID, ArtifactID: id, Driver: domain.ComputeDriverModal, AppName: "rm-" + slug,
		})
		if err != nil {
			t.Fatalf("create deployment for synced %s: %v", id, err)
		}
		view := srv.compute.DeploymentScaledownView(ctx, dep)
		if view.ArtifactDefaultScaledownWindow == nil || *view.ArtifactDefaultScaledownWindow <= 0 {
			t.Fatalf("synced artifact %s failed trustedModalBundle resolution: %+v", id, view)
		}
	}
}
