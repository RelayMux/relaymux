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
	"strings"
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
	ctx := t.Context()
	var frame bytes.Buffer
	if err := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	var identity atomic.Value
	identity.Store(map[string]string{})
	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-inference" {
			http.Error(w, "", 401)
			return
		}
		switch {
		case r.URL.Path == "/health":
			writeJSON(w, 200, identity.Load())
		case r.URL.Path == "/v1/images/generations":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["caption"] != "a lake" || body["request_id"] == nil || len(body) != 3 {
				t.Error("fields not forwarded")
				w.WriteHeader(400)
				return
			}
			hits.Add(1)
			writeJSON(w, 202, map[string]any{"id": body["request_id"]})
		case strings.HasPrefix(r.URL.Path, "/v1/image-jobs/"):
			writeJSON(w, 200, map[string]any{"status": "completed", "result": map[string]any{"image": map[string]any{"mime_type": "image/png", "b64_json": base64.StdEncoding.EncodeToString(frame.Bytes())}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer worker.Close()
	var object atomic.Value
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			b, _ := io.ReadAll(r.Body)
			object.Store(b)
			return
		}
		if b, ok := object.Load().([]byte); ok {
			w.Header().Set("Content-Type", "image/png")
			w.Write(b)
			return
		}
		w.WriteHeader(404)
	}))
	defer media.Close()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	drv := &offlineTarget{compute.NewFakeDriver(worker.URL, "test-inference")}
	svc, err := NewServer(st, nil, "test", nil, WithEgressOptions(egress.Options{SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}}), WithComputeOptions(compute.WithEnabled(true), compute.WithDrivers(drv), compute.WithWorkerImages("ghcr.io/example/test@sha256:"+strings.Repeat("c", 64), "")))
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err = st.SaveMediaS3Settings(ctx, actor, domain.S3Config{Enabled: true, Endpoint: media.URL, Bucket: "images", Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: rand.Text(), ForcePathStyle: true, SignedURLTTLSec: 120, RetentionDays: 1, MaxStageBytes: 1 << 20}, false); err != nil {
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
	var inv struct{ Starter domain.Workflow }
	call("workloads", nil, 200, &inv)
	fields := inv.Starter.Fields
	fields["caption"] = fields["prompt"]
	delete(fields, "prompt")
	req := compute.PlanRequest{Engine: "comfyui", ConnectionID: conn.ID, Mode: domain.Serverless, Region: "auto", Workflow: &inv.Starter, Name: "lake", Version: "1"}
	req.Runtime = &domain.Runtime{Engine: "comfyui", Version: "untrusted"}
	call("workloads/preflight", req, 400, nil)
	req.Runtime = nil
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
	call(prefix+"deploy", map[string]any{}, 200, nil)
	identity.Store(map[string]string{"runtime": plan.Runtime, "blueprint": plan.Blueprint})
	call(prefix+"health", map[string]any{}, 200, nil)
	var trial compute.TrialResult
	input := map[string]any{"inputs": map[string]any{"caption": "a lake"}, "idempotency_key": "smoke"}
	call(prefix+"trial", input, 200, &trial)
	call(prefix+"trial", input, 409, nil)
	if trial.Width != 16 || trial.Height != 16 || hits.Load() != 1 {
		t.Fatal("trial")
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
	client := func(path, body string, want int) []byte {
		t.Helper()
		m := "POST"
		if body == "" {
			m = "GET"
		}
		r := httptest.NewRequest(m, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Idempotency-Key", "image-retry")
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
	for range 2 {
		if err := json.Unmarshal(client("/v1/images/generations", `{"model":"lake","caption":"a lake"}`, 202), &task); err != nil {
			t.Fatal(err)
		}
	}
	if err = svc.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?,lease_until=NULL WHERE id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), task.ID); err != nil {
		t.Fatal(err)
	}
	if err = svc.multimodal.ProcessOnce(ctx); err != nil {
		t.Fatal(err)
	}
	raw := client("/v1/tasks/"+task.ID, "", 200)
	if json.Unmarshal(raw, &task) != nil || task.Status != "completed" || hits.Load() != 2 || !strings.HasPrefix(task.Result.Image.URL, "/v1/media/") {
		t.Fatalf("task %.350s", raw)
	}
	if !bytes.Equal(client(task.Result.Image.URL, "", 200), frame.Bytes()) {
		t.Fatal("media changed")
	}
	u, err := st.GetUserByID(ctx, user.ID)
	if err != nil || u.BalanceMicro != 1000000 || u.HeldMicro != 0 {
		t.Fatal("retail or hold", err)
	}
	call(prefix+"drain-stop", map[string]any{}, 200, nil)
}
