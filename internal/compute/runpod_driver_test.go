package compute

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestM92RunpodLifecycle(t *testing.T) {
	t.Run("missing-receipt", func(t *testing.T) { runpodLifecycle(t, "", "OFF") })
	for _, layout := range []string{"archive", "image"} {
		for _, flash := range []string{"OFF", "FLASHBOOT"} {
			t.Run(layout+"-"+flash, func(t *testing.T) { runpodLifecycle(t, layout, flash) })
		}
	}
}

func runpodLifecycle(t *testing.T, layout, flash string) {
	prepared := layout != ""
	selected, absent := "RM_ARCHIVE", "RM_IMAGE_RUNTIME"
	if layout == "image" {
		selected, absent = absent, selected
	}
	st, _, svc, _, _ := setupComputeTestEnv(t, NewFakeDriver("", ""))
	ctx := t.Context()
	a := domain.Actor{UserID: "operator"}
	if _, e := st.SaveMediaS3Settings(ctx, a, domain.S3Config{Enabled: true, Endpoint: "https://objects.example.test", Bucket: "images", Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: strings.Repeat("s", 32), ForcePathStyle: true, SignedURLTTLSec: 120, RetentionDays: 1, MaxStageBytes: 1 << 20}, false); e != nil {
		t.Fatal(e)
	}
	driver := NewRunpodDriver()
	svc.registry.Register(driver)
	pin := "ghcr.io/example/inference@sha256:" + strings.Repeat("b", 64)
	WithWorkerImages(pin, pin)(svc)
	conn, err := st.CreateComputeConnection(ctx, a, domain.ComputeConnection{Name: "test", Enabled: true, Driver: driver.Type(), CredentialJSON: `{"api_key":"test-management-credential","inference_key":"test-invocation-only","registry_id":"pull-123"}`})
	if err != nil {
		t.Fatal(err)
	}
	resources := map[string]map[string]any{}
	active := false
	var creates, deletes int
	registryReady := false
	volumeReady := false
	stock := true
	proofDir := t.TempDir()
	archive := strings.Repeat("d", 64)
	if prepared {
		WithPreparedDir(proofDir)(svc)
		manifest, _, _ := recipe("comfyui")
		proof := preparationReceipt{Region: "US-KS-2", Platform: "runpod", ConnectionID: conn.ID, Image: pin, Weights: defaultWeights(), VerifiedAt: time.Now().Unix(), PreparedAssets: domain.PreparedAssets{Account: accountDigest(conn.ID, "test-management-credential"), Version: 2, Manifest: manifest, Engine: "comfyui", Volume: "gsb_models", Archive: archive, WeightBytes: 6938081905}}
		if layout == "image" {
			proof.Archive, proof.ImageRuntime = "", archive
		}
		raw, _ := json.Marshal(proof)
		if err = os.WriteFile(filepath.Join(proofDir, conn.ID+"-comfyui.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	driver.transport = func(req *http.Request, options egress.RequestOptions) (*http.Response, error) {
		path := req.URL.Path
		auth := req.Header.Get("Authorization")
		var body map[string]any
		if req.Body != nil && req.ContentLength > 0 {
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
		}
		reply := func(status int, data any) (*http.Response, error) {
			raw, _ := json.Marshal(data)
			return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(raw))}, nil
		}
		if req.URL.Scheme != "https" || options.Mode != domain.EgressDirect {
			t.Fatal("transport")
		}
		if req.URL.Host == "abc123-8000.proxy.runpod.net" {
			if strings.Contains(auth, "management") || !strings.HasPrefix(path, "/control/") || len(auth) != 71 {
				t.Fatal("credential leak or invalid control URL")
			}
			switch req.Method {
			case "PUT":
				active = true
				if body["plan"] == nil || body["secret"] == nil {
					t.Fatal("missing plan")
				}
			case "DELETE":
				active = false
			}
			state := "absent"
			if active {
				state = "active"
			}
			return reply(200, map[string]string{"revision": strings.TrimPrefix(path, "/control/"), "state": state})
		}
		if auth != "Bearer test-management-credential" || req.URL.Host != "api.runpod.io" {
			t.Fatal("API credential boundary")
		}
		if path == "/v2/registries/pull-123" {
			if req.Method != "GET" {
				t.Fatal("registry mutation")
			}
			if !registryReady {
				return reply(404, nil)
			}
			return reply(200, map[string]string{"id": "pull-123"})
		}
		if path == "/v2/global-volumes/gsb_models" {
			if !prepared || req.Method != "GET" {
				t.Fatal("unexpected volume access")
			}
			if !volumeReady {
				return reply(404, nil)
			}
			return reply(200, map[string]string{"id": "gsb_models"})
		}
		if path == "/v2/account" {
			return reply(200, map[string]string{})
		}
		if path == "/v2/catalog/gpus" {
			if !stock {
				return reply(200, json.RawMessage(`{"gpus":[]}`))
			}
			if req.URL.Query().Get("include") != "AVAILABILITY" {
				t.Fatal("missing stock check")
			}
			return reply(200, map[string]any{"gpus": []any{map[string]any{"id": "NVIDIA GeForce RTX 4090", "pool": "ADA_24", "memory": 24, "secure": true, "dataCenters": []any{map[string]string{"id": "US-KS-2", "availability": "HIGH"}}}}})
		}
		if path == "/v2/billing/pods" {
			return reply(200, json.RawMessage(`{"metadata":{"totals":{"totalAmount":0.0333339}}}`))
		}
		if path == "/v2/serverless" || path == "/v2/pods" {
			if req.Method == "GET" {
				return reply(200, json.RawMessage(`{"endpoints":[],"pods":[],"pagination":{"hasNextPage":false,"nextCursor":null}}`))
			}
			env := body["env"].(map[string]any)
			if prepared {
				mount := body["mounts"].(map[string]any)["global"].([]any)[0].(map[string]any)
				if _, exists := env[absent]; exists || env[selected] != archive {
					t.Fatal("runtime digests must be mutually exclusive")
				}
				if mount["volumeId"] != "gsb_models" || env["RM_ENGINE"] != "comfyui" || env["RM_CACHE_ROOT"] != "/runpod-volume" || path == "/v2/pods" && mount["path"] != "/runpod-volume" || path == "/v2/serverless" && mount["path"] != nil {
					t.Fatal("wrong prepared mount")
				}
			} else if body["mounts"] != nil || env["RM_ARCHIVE"] != nil {
				t.Fatal("implicit volume")
			}
			if body["registry"] != "pull-123" || body["image"] != pin || body["args"] != nil || env["PORT_HEALTH"] != "8001" {
				t.Fatal("unexpected config")
			}
			if path == "/v2/serverless" && (body["flashboot"] != flash || body["type"] != "LOAD_BALANCER" || env["RM_PLAN"] == nil || env["RM_CONTROL"] != nil) {
				t.Fatal("wrong endpoint config")
			}
			if path == "/v2/pods" && (env["RM_PLAN"] != nil || env["RM_CONTROL"] == nil) {
				t.Fatal("wrong pod config")
			}
			raw, _ := json.Marshal(body)
			if bytes.Contains(raw, []byte("test-management")) || bytes.Contains(raw, []byte("test-invocation")) {
				t.Fatal("credential in request body")
			}
			body["id"] = "abc123"
			if path == "/v2/serverless" {
				body["requestUrls"] = map[string]string{"base": "https://abc123.api.runpod.ai"}
			}
			body["status"] = "RUNNING"
			resources[path+"/abc123"] = body
			creates++
			return reply(201, body)
		}
		r, ok := resources[path]
		if !ok {
			return reply(404, nil)
		}
		if req.Method == "DELETE" {
			delete(resources, path)
			deletes++
			return reply(204, nil)
		}
		return reply(200, r)
	}
	flow := starter()
	req := PlanRequest{Engine: "comfyui", Name: "lake", Version: "1", ConnectionID: conn.ID, Mode: domain.Serverless, Workflow: &flow, Region: "missing"}
	req.Region = "US-KS-2"
	if _, err = svc.Plan(ctx, a, req, true); err == nil || creates != 0 {
		t.Fatal("private registry preflight was skipped")
	}
	registryReady = true
	if !prepared {
		if _, err = svc.Plan(ctx, a, req, true); err == nil || creates != 0 {
			t.Fatal("missing receipt")
		}
		return
	}
	if prepared {
		if _, err = svc.Plan(ctx, a, req, true); err == nil || creates != 0 {
			t.Fatal("volume not checked")
		}
		volumeReady = true
	}
	req.Region = "missing"
	if _, err = svc.Plan(ctx, a, req, true); !errors.Is(err, domain.ErrInvalidConfig) || creates != 0 {
		t.Fatal("receipt region guard", err)
	}
	req.Region = "US-KS-2"
	base, _ := (&ModalDriver{}).Target(domain.Serverless, "auto")
	base.Driver = "modal"
	base.Image = pin
	base.ConnectionID = "modal-account"
	mb, err := makeBuild(req, base)
	if err != nil {
		t.Fatal(err)
	}
	bp, rt, _, _ := mb.Digests()
	for _, mode := range []domain.ComputeMode{domain.Serverless, domain.Dedicated} {
		req.Mode = mode
		req.FlashBoot = ""
		if mode == domain.Serverless {
			req.FlashBoot = flash
		}
		b, err := svc.Plan(ctx, a, req, true)
		if err != nil {
			t.Fatal(err)
		}
		x, y, _, _ := b.Digests()
		if bp != x || rt != y {
			t.Fatal("identity differs by target")
		}
		var lease domain.ResourceLease
		if mode == domain.Dedicated {
			if prepared {
				volumeReady = false
				n := creates
				if _, err = svc.AcquireLease(ctx, a, b.Artifact.ID, "rent"); err == nil || creates != n {
					t.Fatal("disappeared volume ignored")
				}
				volumeReady = true
			}
			lease, err = svc.AcquireLease(ctx, a, b.Artifact.ID, "rent")
			if err != nil {
				t.Fatal(err)
			}
			stock = false
			if duplicate, err := svc.AcquireLease(ctx, a, b.Artifact.ID, "rent"); err != nil || duplicate.ID != lease.ID {
				t.Fatal("replaying a completed lease needs no inventory", err)
			}
			if _, err := svc.AcquireLease(ctx, a, b.Artifact.ID, "another"); !errors.Is(err, domain.ErrUnsupportedAction) {
				t.Fatal("new rental without stock", err)
			}
		}
		dep, err := st.CreateComputeDeployment(ctx, a, domain.ComputeDeployment{Driver: conn.Driver, AppName: string(mode), Slug: string(mode), ArtifactID: b.Artifact.ID, ConnectionID: conn.ID, LeaseID: lease.ID})
		if err != nil {
			t.Fatal(err)
		}
		_, dep, err = svc.Deploy(ctx, a, dep.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if !dep.HasInferenceSecret || dep.InferenceSecret != "" {
			t.Fatal("inference credentials")
		}
		if mode == domain.Serverless {
			_, dc, _, e := svc.resolveDriverContext(ctx, conn.ID)
			if e != nil {
				t.Fatal(e)
			}
			r := resources["/v2/serverless/abc123"]
			dc.Build = &b
			bad := b
			mixed := *b.Target.Prepared
			mixed.Archive, mixed.ImageRuntime = archive, archive
			bad.Target.Prepared = &mixed
			if driver.Preflight(ctx, dc, bad) == nil {
				t.Fatal("mixed runtime receipt accepted")
			}
			env := r["env"].(map[string]any)
			for _, key := range []string{selected, absent, "RM_MANIFEST"} {
				old, exists := env[key]
				env[key] = strings.Repeat("e", 64)
				if observed, e := driver.Observe(ctx, dc, dep); !errors.Is(e, ErrUncertainOutcome) || observed.InferenceSecret != "" {
					t.Fatal("runtime drift accepted", key, e)
				}
				if exists {
					env[key] = old
				} else {
					delete(env, key)
				}
			}
			r["flashboot"] = map[string]string{"OFF": "FLASHBOOT", "FLASHBOOT": "OFF"}[flash]
			if _, e := driver.Observe(ctx, dc, dep); !errors.Is(e, ErrUncertainOutcome) {
				t.Fatal("flashboot drift accepted", e)
			}
			r["flashboot"] = flash
			for _, base := range []string{"https://abc123.api.runpod.ai.bad.example", "https://other.api.runpod.ai", "http://abc123.api.runpod.ai", "https://abc123.api.runpod.ai/path"} {
				r["requestUrls"] = map[string]string{"base": base}
				if observed, e := driver.Observe(ctx, dc, dep); !errors.Is(e, ErrUncertainOutcome) || observed.InferenceSecret != "" {
					t.Fatal("invalid endpoint accepted", e)
				}
			}
			r["requestUrls"] = map[string]string{"base": "https://abc123.api.runpod.ai"}
		}
		if mode == domain.Dedicated {
			active = false
		} // Worker process restarted.
		_, dep, err = svc.Reconcile(ctx, a, dep.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		if mode == domain.Dedicated && !active {
			t.Fatal("lost Pod registration")
		}
		j, _, err := svc.DrainAndStop(ctx, a, dep.ID, "")
		if err != nil || j.Status != domain.ComputeJobSucceeded {
			t.Fatal("stop", err)
		}
		if mode == domain.Dedicated {
			if deletes != 1 || active {
				t.Fatal("stop released pod")
			}
			l, err := svc.OperateLease(ctx, a, lease.ID, "release")
			if err != nil || l.State != "released" {
				t.Fatal(err)
			}
			l, err = svc.OperateLease(ctx, a, lease.ID, "billing")
			if err != nil || l.CostMicro != 33334 {
				t.Fatal(err, l.CostMicro)
			}
		}
	}
	if creates != 2 || deletes != 2 || len(resources) > 0 {
		t.Fatal("residual resources")
	}
}

func TestM92RunpodManagementIDs(t *testing.T) {
	r := rpResource{ID: "ep_abc123", Type: "LOAD_BALANCER"}
	if _, err := endpointURL(r); err == nil {
		t.Fatal("opaque ID accepted without a verified URL")
	}
	r.RequestURLs.Base = "https://abc123.api.runpod.ai/"
	if base, err := endpointURL(r); err != nil || base != "https://abc123.api.runpod.ai" {
		t.Fatal(base, err)
	}
}
