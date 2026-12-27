package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

type offlineTarget struct{ *compute.FakeDriver }

func (*offlineTarget) Target(m domain.ComputeMode, r string) (domain.DeploymentTarget, error) {
	return domain.DeploymentTarget{Mode: m, Region: r, GPU: "L4", VRAMMiB: 24576, Capabilities: []string{"https", "private-inference", "sse"}}, nil
}

func (*offlineTarget) Preflight(context.Context, compute.DriverContext, domain.WorkloadBuild) error {
	return nil
}

func TestM92WorkflowAdminAndCustomer(t *testing.T) {
	for _, delay := range []time.Duration{4 * time.Second, 6 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) { testColdDelivery(t, delay) })
	}
}

func testColdDelivery(t *testing.T, delay time.Duration) {
	ctx := t.Context()
	var frame bytes.Buffer
	if err := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	var hits, trials atomic.Int32
	var objects sync.Map
	var failedStage atomic.Bool
	started := make(chan struct{}, 2)
	resume := make(chan struct{}, 2)
	done := make(chan struct{}, 2)
	media := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		if r.Method == "DELETE" {
			objects.Delete(key)
			w.WriteHeader(204)
			return
		}
		if r.Method == "PUT" {
			data, _ := io.ReadAll(r.Body)
			if r.Header.Get("If-None-Match") == "*" {
				if _, loaded := objects.LoadOrStore(key, data); loaded {
					w.WriteHeader(412)
				}
			} else {
				if !failedStage.Swap(true) {
					w.WriteHeader(503)
					return
				}
				objects.Store(key, data)
			}
			return
		}
		if data, ok := objects.Load(key); ok {
			w.Header().Set("Content-Type", "image/png")
			w.Write(data.([]byte))
			return
		}
		w.WriteHeader(404)
	}))
	defer media.Close()
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-inference" || r.URL.Path != "/v1/images/generations" {
			t.Error("non-inference request woke worker")
			w.WriteHeader(403)
			return
		}
		var env struct {
			Payload          []byte
			Trial            bool
			Digest, Artifact string
			URLs             map[string]string
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&env) != nil || json.Unmarshal(env.Payload, &body) != nil || body["caption"] != "a lake" || body["request_id"] == nil {
			t.Error("unverified dispatch")
			w.WriteHeader(400)
			return
		}
		if env.Trial {
			if len(body) != 4 || body["seed"] != float64(41+trials.Add(1)) {
				t.Error("unexpected trial replay or seed")
			}
		} else if len(body) != 3 {
			t.Error("unexpected customer input")
		}
		put := func(part string, v any, want int) {
			u := env.URLs[part]
			if !strings.HasPrefix(u, media.URL+"/images/compute/executions/") || !strings.Contains(u, "X-Amz-Signature=") {
				t.Error("unscoped result destination")
				return
			}
			data, _ := json.Marshal(v)
			req, _ := http.NewRequest("PUT", u, bytes.NewReader(data))
			req.Header.Set("If-None-Match", "*")
			res, err := media.Client().Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			if res.StatusCode != want {
				t.Errorf("conditional upload %d", res.StatusCode)
			}
		}
		put("claim", env.Digest, 200)
		put("claim", env.Digest, 412)
		switch {
		case env.Trial:
		case hits.Add(1) == 1:
			time.Sleep(delay)
		default:
			started <- struct{}{}
			select {
			case <-resume:
			case <-time.After(5 * time.Second):
				return
			}
			defer func() { done <- struct{}{} }()
		}
		put("result", map[string]any{"status": "completed", "artifact": env.Artifact, "digest": env.Digest, "result": map[string]any{"image": map[string]any{"mime_type": "image/png", "b64_json": base64.StdEncoding.EncodeToString(frame.Bytes())}}}, 200)
		if delay > 5*time.Second {
			w.WriteHeader(503)
			return
		}
		writeJSON(w, 202, map[string]any{"id": body["request_id"], "handle": "sample"})
	}))
	defer worker.Close()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	drv := &offlineTarget{compute.NewFakeDriver(worker.URL, "test-inference")}
	dir := t.TempDir()
	svc, err := NewServer(st, nil, "test", nil, WithEgressOptions(egress.Options{TLSConfig: media.Client().Transport.(*http.Transport).TLSClientConfig.Clone(), SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}}), WithComputeOptions(compute.WithPreparedDir(dir), compute.WithEnabled(true), compute.WithDrivers(drv), compute.WithWorkerImages("ghcr.io/example/test@sha256:"+strings.Repeat("c", 64), "")))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	pass := rand.Text() + "a1!"
	admin, err := svc.auth.CreateUser(ctx, "admin-m92@example.test", pass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, token, session, err := svc.auth.Login(ctx, admin.Email, pass, "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID}
	if _, err = st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: "USD"}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.SaveMediaS3Settings(ctx, actor, domain.S3Config{Enabled: true, Endpoint: strings.Replace(media.URL, "https://", "http://", 1), Bucket: "images", Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: rand.Text(), ForcePathStyle: true, SignedURLTTLSec: 120, RetentionDays: 1, MaxStageBytes: 1 << 20}, false); err != nil {
		t.Fatal(err)
	}
	call := func(path string, payload any, want int, out any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		method := "POST"
		if payload == nil {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/v1/admin/compute/"+path, bytes.NewReader(raw))
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: token})
		r.Header.Set(auth.CSRFHeaderName, session.CSRFToken)
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		if w.Code != want || bytes.Contains(w.Body.Bytes(), []byte("test-inference")) {
			t.Fatalf("%s %d: %.250s", path, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var conn domain.ComputeConnection
	call("connections", map[string]any{"driver": "fake", "name": "offline"}, 201, &conn)
	proof, _ := json.Marshal(map[string]any{"connection_id": conn.ID, "platform": "fake", "region": "auto", "volume": "offline", "engine": "comfyui", "version": 2, "manifest": "6993f749083c3386853205c9f87b634b1243462bb57813b624cbdcad540ced28", "image": "ghcr.io/example/test@sha256:" + strings.Repeat("c", 64), "archive": strings.Repeat("b", 64), "weights": map[string]string{domain.SDXLCheckpoint: "e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"}, "weight_bytes": 6938081905, "verified_at": time.Now().Unix()})
	if err = os.WriteFile(filepath.Join(dir, conn.ID+"-comfyui.json"), proof, 0600); err != nil {
		t.Fatal(err)
	}
	var inv struct{ Starter domain.Workflow }
	call("workloads", nil, 200, &inv)
	fields := inv.Starter.Fields
	fields["caption"] = fields["prompt"]
	delete(fields, "prompt")
	req := compute.PlanRequest{Engine: "comfyui", ConnectionID: conn.ID, Mode: domain.Serverless, Region: "auto", Workflow: &inv.Starter, Name: "lake", Version: "1"}
	req.Runtime = &domain.Runtime{Engine: "comfyui", Version: "untrusted"}
	call("workloads/preflight", req, 400, nil)
	req.Runtime = nil
	// Reject unusable delivery before the first GPU operation.
	call("workloads/preflight", req, 400, nil)
	cfg, err := st.MediaS3Settings(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoint = media.URL
	if _, err = st.SaveMediaS3Settings(ctx, actor, cfg, false); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Artifact           domain.ComputeArtifact
		Blueprint, Runtime string
	}
	call("workloads/preflight", req, 200, &plan)
	if _, err := st.GetComputeArtifact(ctx, plan.Artifact.ID); err != domain.ErrNotFound {
		t.Fatal("preflight changed state")
	}
	call("workloads/register", req, 200, &plan)
	call("workloads/register", req, 200, &plan)
	var dep domain.ComputeDeployment
	call("deployments", map[string]any{"connection_id": conn.ID, "artifact_id": plan.Artifact.ID, "slug": "lake"}, 201, &dep)
	prefix := "deployments/" + dep.ID + "/"
	waitJob := func(jobID string, want domain.ComputeDeploymentState) {
		t.Helper()
		for until := time.Now().Add(3 * time.Second); ; {
			var detail struct {
				Deployment domain.ComputeDeployment `json:"deployment"`
				Jobs       []domain.ComputeJob      `json:"jobs"`
			}
			call("deployments/"+dep.ID, nil, 200, &detail)
			for _, j := range detail.Jobs {
				if j.ID == jobID && j.Status == domain.ComputeJobSucceeded && detail.Deployment.LifecycleState == want {
					return
				}
				if j.ID == jobID && (j.Status == domain.ComputeJobFailed || j.Status == domain.ComputeJobNeedsReconcile) {
					t.Fatalf("job %s failed: status=%s err=%s", jobID, j.Status, j.ErrorMessage)
				}
			}
			if time.Now().After(until) {
				t.Fatalf("timed out waiting for %s -> %s (got %s)", jobID, want, detail.Deployment.LifecycleState)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var deployResp struct {
		Job domain.ComputeJob `json:"job"`
	}
	call(prefix+"deploy", map[string]any{}, 202, &deployResp)
	waitJob(deployResp.Job.ID, domain.ComputeStateDeployed)
	call(prefix+"health", map[string]any{}, 200, nil)
	var trial compute.TrialResult
	checkRevision := func(status string) {
		t.Helper()
		d, err := st.GetComputeDeployment(ctx, dep.ID, false)
		if err != nil || d.Revision != dep.Revision || d.ArtifactID != dep.ArtifactID || d.PublishedRouteID != nil || d.HealthStatus != status {
			t.Fatalf("expected unpublished revision %d %s, got %d %s: %v", dep.Revision, status, d.Revision, d.HealthStatus, err)
		}
	}
	checkRevision("control_ready")
	input := map[string]any{"inputs": map[string]any{"caption": "a lake", "seed": 42}, "idempotency_key": "smoke"}
	call(prefix+"trial", input, 202, &trial)
	for until := time.Now().Add(3 * time.Second); trials.Load() == 0 && time.Now().Before(until); {
		time.Sleep(time.Millisecond * 10)
	}
	var info struct {
		Pending []store.PendingExecution `json:"pending_executions"`
	}
	call("deployments/"+dep.ID, nil, 200, &info)
	if len(info.Pending) != 1 || !info.Pending[0].Trial || info.Pending[0].Owner != trial.JobID {
		t.Fatal("missing trial evidence")
	}
	if _, err = svc.compute.RecoverOnBoot(ctx); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); ; {
		ready := false
		objects.Range(func(key, value any) bool {
			if strings.HasSuffix(key.(string), "/result") {
				ready = true
			}
			return true
		})
		if ready {
			break
		}
		if time.Now().After(until) {
			t.Fatal("trial never persisted")
		}
		time.Sleep(5 * time.Millisecond)
	}
	trial = compute.TrialResult{}
	call(prefix+"trial", map[string]any{"lookup": true, "job_id": info.Pending[0].Owner}, 200, &trial)
	call(prefix+"trial", input, 200, &trial)
	call(prefix+"trial", map[string]any{"inputs": map[string]any{"caption": "different"}, "idempotency_key": "smoke"}, 409, nil)
	if trial.Width != 16 || trial.Height != 16 || trials.Load() != 1 {
		t.Fatal("trial")
	}
	checkRevision("healthy")
	second := map[string]any{"inputs": map[string]any{"caption": "a lake", "seed": 43}, "idempotency_key": "smoke-next"}
	var next compute.TrialResult
	call(prefix+"trial", second, 202, &next)
	if next.JobID == "" || next.JobID == trial.JobID {
		t.Fatal("trial job reused")
	}
	// Recover a lost 202 with only the original key, without another dispatch.
	id, _ := domain.ContentDigest([]string{dep.ID, "smoke-next"})
	for until := time.Now().Add(3 * time.Second); ; {
		e, err := st.Execution(ctx, id)
		if err == nil {
			if _, ok := objects.Load("/images/compute/executions/" + e.Key() + "/result"); ok {
				break
			}
		}
		if time.Now().After(until) {
			t.Fatal("second trial never persisted", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	for _, payload := range []any{map[string]any{"lookup": true, "idempotency_key": "smoke-next"}, second} {
		var result compute.TrialResult
		call(prefix+"trial", payload, 200, &result)
		if result.Pending || result.JobID != next.JobID || result.PNG != trial.PNG {
			t.Fatal("wrong second result")
		}
	}
	checkRevision("healthy")
	for k, owner := range map[string]string{"smoke": trial.JobID, "smoke-next": next.JobID} {
		req, _ := domain.ContentDigest([]string{dep.ID, k})
		e, err := st.Execution(ctx, req)
		if err != nil || e.Phase != "completed" || e.Owner != owner || e.Revision != dep.Revision || e.Route != "" || trials.Load() != 2 || hits.Load() != 0 {
			t.Fatal("ambiguous trial execution", err)
		}
	}
	call(prefix+"publish", map[string]any{"model_id": "lake", "billing_mode": "items", "access_mode": "whitelist_only", "allow_lossy_failover": true,
		"retail_spec_json": `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":0}]}]}`,
		"cost_spec_json":   `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100}]}]}`}, 200, nil)
	user, err := svc.auth.CreateUser(ctx, "customer-m92@example.test", rand.Text()+"A1!", domain.RoleUser, 1000000)
	if err != nil {
		t.Fatal(err)
	}
	tier, err := st.CreateAccessTier(ctx, domain.AccessTier{Name: "allow", Slug: "allow", AllowedModels: []string{"lake"}, RPMLimit: 60, MaxConcurrency: 5, MaxAsyncTasks: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.UpsertUserTierOverride(ctx, domain.UserTierOverride{UserID: user.ID, TierID: tier.ID, UpdatedBy: admin.ID}); err != nil {
		t.Fatal(err)
	}
	_, key, err := svc.auth.CreateAPIKey(ctx, user.ID, "test", []string{"lake"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	idem := "image-retry"
	client := func(path, body string, want int) []byte {
		t.Helper()
		m := "POST"
		if body == "" {
			m = "GET"
		}
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Idempotency-Key", idem)
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %d %.250s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	client("/v1/images/generations", `{"model":"lake","caption":"a lake","graph":{}}`, 400)
	var task struct {
		ID     string
		Status string
		Result struct{ Image struct{ URL string } }
	}
	start := time.Now()
	for range 2 {
		if err := json.Unmarshal(client("/v1/images/generations", `{"model":"lake","caption":"a lake"}`, 202), &task); err != nil {
			t.Fatal(err)
		}
	}

	if err = svc.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) >= delay {
		t.Fatal("admission or poller blocked on worker")
	}
	saved, err := st.GetAsyncTask(ctx, task.ID, false)
	if err != nil || saved.Status != "submitting" || saved.TimeoutAt.Sub(saved.CreatedAt) < 1499*time.Second {
		t.Fatal("missing intent or deadline", err)
	}
	if delay == 6*time.Second {
		// Simulate gateway loss after dispatch. An expired lease must reconcile
		// immediately, including if the former owner later sees a 503.
		if _, err = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET lease_until=? WHERE id=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano), task.ID); err != nil {
			t.Fatal(err)
		}
		if err = svc.multimodal.ProcessOnce(ctx); err != nil {
			t.Fatal(err)
		}
		latest, err := st.GetAsyncTask(ctx, task.ID, false)
		if err != nil || latest.Status != "in_progress" {
			t.Fatal("lease recovery", err)
		}
		if err = st.RenewDispatch(ctx, store.Execution{Owner: task.ID}, *saved.LeaseUntil, time.Now(), true); err != domain.ErrConflict {
			t.Fatal("stale completion accepted")
		}
	}
	for limit := time.Now().Add(12 * time.Second); time.Now().Before(limit); time.Sleep(70 * time.Millisecond) {
		if _, err = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ? WHERE id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), task.ID); err != nil {
			t.Fatal(err)
		}

		if err = svc.multimodal.ProcessOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if json.Unmarshal(client("/v1/tasks/"+task.ID, "", 200), &task) != nil || (task.Status != "queued" && task.Status != "submitting" && task.Status != "in_progress") {
			break
		}
	}
	raw := client("/v1/tasks/"+task.ID, "", 200)
	if json.Unmarshal(raw, &task) != nil || task.Status != "completed" || hits.Load() != 1 || !strings.HasPrefix(task.Result.Image.URL, "/v1/media/") {
		t.Fatalf("task %.350s", raw)
	}
	if !bytes.Equal(client(task.Result.Image.URL, "", 200), frame.Bytes()) {
		t.Fatal("media changed")
	}
	u, err := st.GetUserByID(ctx, user.ID)
	if err != nil || u.BalanceMicro != 1000000 || u.HeldMicro != 0 {
		t.Fatal("retail or hold", err)
	}
	if !failedStage.Load() {
		t.Fatal("custody failure not injected")
	}
	if delay == 6*time.Second {
		for _, terminal := range []string{"cancelled", "failed"} {
			idem = terminal
			if err = json.Unmarshal(client("/v1/images/generations", `{"model":"lake","caption":"a lake"}`, 202), &task); err != nil {
				t.Fatal(err)
			}
			if err = svc.multimodal.ProcessOnce(ctx); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("not dispatched")
			}
			if terminal == "cancelled" {
				if _, err = svc.multimodal.Cancel(ctx, task.ID, user.ID, false); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET lease_until=NULL,timeout_at=? WHERE id=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano), task.ID); err != nil {
					t.Fatal(err)
				}
				if err = svc.multimodal.ProcessOnce(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if n, err := st.CountActiveRouteTasks(ctx, saved.RouteID); err != nil || n == 0 {
				t.Fatal("unresolved execution missing from drain fence", err)
			}
			resume <- struct{}{}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("missing late result")
			}
			if err = svc.multimodal.ProcessOnce(ctx); err != nil {
				t.Fatal(err)
			}
			late, err := st.GetAsyncTask(ctx, task.ID, false)
			if err != nil || string(late.Status) != terminal {
				t.Fatal("late result changed terminal", err)
			}
		}
		u, err = st.GetUserByID(ctx, user.ID)
		usage, e := st.ListUsageRecords(ctx, user.ID, 10)
		if err != nil || e != nil || len(usage) != 3 || u.HeldMicro != 0 || u.BalanceMicro != 1000000 || hits.Load() != 3 {
			t.Fatalf("late settlement %d %d %d %d %v %v", len(usage), u.HeldMicro, u.BalanceMicro, hits.Load(), err, e)
		}
	}
	var stopResp struct {
		Job domain.ComputeJob `json:"job"`
	}
	call(prefix+"drain-stop", map[string]any{}, 202, &stopResp)
	waitJob(stopResp.Job.ID, domain.ComputeStateStopped)
}
