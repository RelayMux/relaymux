package compute

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/ops"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestPortableBatch2Targets(t *testing.T) {
	dir := t.TempDir()
	py, err := exec.LookPath("python")
	if err != nil {
		py, err = exec.LookPath("python3")
		if err != nil {
			t.Fatal("local Python is required for the Modal fixture")
		}
	}
	const fixture = `import json, sys
req = json.load(sys.stdin)
assert req['action'] == 'verify_connection' and req['prepared_volume'] == 'fixture-volume'
print(json.dumps({'ok': True, 'volume_verified': True, 'registry_verified': True}))
`
	runner := filepath.Join(dir, "batch2.py")
	if err = os.WriteFile(runner, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	mp := NewModalDriver(ModalDriverConfig{RunnerPath: runner, PythonBin: py, ExpectedRunnerSHA256: sourceHash([]byte(fixture))})
	rp := NewRunpodDriver()
	var stock string
	rp.transport = func(req *http.Request, _ egress.RequestOptions) (*http.Response, error) {
		if req.URL.Host != "api.runpod.io" || req.Method != "GET" {
			t.Fatal("unexpected management call")
		}
		var body string
		switch req.URL.Path {
		case "/v2/account":
			body = `{}`
		case "/v2/registries/fixture-pull":
			body = `{"id":"fixture-pull"}`
		case "/v2/global-volumes/fixture-volume":
			body = `{"id":"fixture-volume"}`
		case "/v2/catalog/gpus":
			body = stock
		default:
			t.Fatal("unexpected fixture path", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	for _, tc := range []struct {
		engine, plugin, endpoint, commit string
		min                              int
	}{
		{"ace-step-1-5", "ace-step-music", "/v1/audio/music", "ca1e85fe9430179831e6bc6be790c332190a3866", 24576},
		{"minimax-music-3", "managed-music", "/v1/audio/music", "b287191d2310753e8774aa9a9f9a177bc7bb7aef", 49152},
		{"flashvsr-video", "managed-video", "/v1/videos", "b515ffc6dba57fdc9ad84c66cadd87d05f27590a", 49152},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			p := portableTestProfile(tc.engine)
			manifest, size, weights := p.recipe(tc.engine)
			if !checkpointHash.MatchString(manifest) || len(weights) < 3 {
				t.Fatal("missing receipt inputs")
			}
			s := &Service{preparedDir: dir, portable: map[string]portableProfile{tc.engine: p}}
			modalGPU, pool, pod := "L4", "ADA_24", "RTX4090"
			if tc.min == 49152 {
				modalGPU, pool, pod = "L40S", "ADA_48_PRO", "L40S"
			}
			gas, _ := json.Marshal(map[string]any{"gpus": []any{map[string]any{
				"id": podGPUIDs[pod], "pool": pool, "secure": true, "memory": tc.min / 1024,
				"dataCenters": []any{map[string]string{"id": "US-IL-1", "availability": "HIGH"}},
			}}})
			stock = string(gas)
			plan := PlanRequest{Engine: tc.engine, Name: tc.engine, Version: portableCatalog.Models[tc.engine].Version}
			var blueprint, runtime string
			for _, target := range []struct {
				driver                       WorkloadDriver
				mode                         domain.ComputeMode
				region, gpu, identity, creds string
			}{
				{mp, domain.Serverless, "auto", modalGPU, "fixture-modal-id", `{"token_id":"fixture-modal-id","token_secret":"fixture-modal-secret"}`},
				{rp, domain.Serverless, "US-IL-1", pool, "fixture-api-key", `{"api_key":"fixture-api-key","inference_key":"fixture-inference","registry_id":"fixture-pull"}`},
				{rp, domain.Dedicated, "US-IL-1", pod, "fixture-api-key", `{"api_key":"fixture-api-key","inference_key":"fixture-inference","registry_id":"fixture-pull"}`},
			} {
				drv := target.driver.(interface {
					TargetGPU(domain.ComputeMode, string, string) (domain.DeploymentTarget, error)
				})
				selected, err := drv.TargetGPU(target.mode, target.region, target.gpu)
				if err != nil {
					t.Fatal(err)
				}
				selected.ConnectionID, selected.Image, selected.Driver, selected.DeliveryRoot = "fixture", p.Image, target.driver.Type(), strings.Repeat("a", 64)
				build, err := makeBuildWithWeights(plan, selected, weights)
				if err != nil {
					t.Fatal(err)
				}
				assets := domain.PreparedAssets{Version: 2, Account: accountDigest("fixture", target.identity), Engine: tc.engine,
					Volume: "fixture-volume", Manifest: manifest, ImageRuntime: strings.Repeat("b", 64), WeightBytes: size}
				putPortableFixture(t, dir, "fixture-"+tc.engine+".json", preparationReceipt{PreparedAssets: assets,
					Platform: selected.Driver, Region: selected.Region, Image: p.Image, ConnectionID: "fixture", Weights: weights, VerifiedAt: time.Now().Unix()})
				if err = s.attachPrepared(&build); err != nil || s.checkImage(build) != nil {
					t.Fatal("baked receipt rejected", err)
				}
				dc := DriverContext{Connection: domain.ComputeConnection{ID: "fixture", CredentialJSON: target.creds}}
				if err = checkBuild(t.Context(), dc, target.driver, build); err != nil {
					t.Fatal("read-only target preflight failed", err)
				}
				b, r, _, err := build.Digests()
				if err != nil || (blueprint != "" && (b != blueprint || r != runtime)) || build.Runtime.Dependencies["source_commit"] != tc.commit ||
					build.Blueprint.Policy.Endpoint != tc.endpoint || build.Blueprint.PluginID != tc.plugin {
					t.Fatal("inconsistent portable model contract", err)
				}
				blueprint, runtime = b, r
				if tc.min == 49152 {
					low, _ := target.driver.(TargetAdapter).Target(target.mode, target.region)
					short := build
					short.Target.GPU, short.Target.VRAMMiB = low.GPU, low.VRAMMiB
					if !errors.Is(target.driver.Preflight(t.Context(), dc, short), domain.ErrUnsupportedAction) {
						t.Fatal("24 GiB target accepted for 48 GiB model")
					}
				}
				if target.driver == mp {
					snap := plan
					snap.SnapshotMode = "gpu"
					gpuBuild, err := makeBuildWithWeights(snap, build.Target, weights)
					if tc.engine == "minimax-music-3" {
						if !errors.Is(err, domain.ErrUnsupportedAction) {
							t.Fatal("MiniMax snapshot unexpectedly accepted", err)
						}
					} else if err != nil {
						t.Fatal(err)
					} else if _, err = portableModalBundle(gpuBuild); err != nil {
						t.Fatal("GPU snapshot deployment bundle was rejected", err)
					}
				}
			}
			for key := range p.Files {
				delete(p.Files, key)
				break
			}
			if digest, _, _ := p.recipe(tc.engine); digest != "" {
				t.Fatal("incomplete media manifest accepted")
			}
		})
	}
}

func TestPortableBinaryTrialReceipt(t *testing.T) {
	const fixture = "RIFF\x04\x00\x00\x00WAVE-synthetic-wave"
	e := store.Execution{Request: "trial-id", Artifact: "build-fixture", Deployment: "dep", Revision: 1, Deadline: time.Now().Unix() + 180}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasSuffix(r.URL.Path, "/"+e.Key()+"/media") {
			t.Error("wrong object was requested", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		_, _ = io.WriteString(w, fixture)
	}))
	defer server.Close()
	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}})
	client, err := ops.NewS3Client(domain.S3Config{Endpoint: server.URL, Bucket: "fixture", ForcePathStyle: true, Enabled: true,
		AccessKeyID: "example", SecretAccessKey: strings.Repeat("a", 40), Region: "us-east-1", MaxStageBytes: 1 << 20}, pool)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := ops.Dispatch{Execution: e, Storage: client, Media: true}
	if err = dispatch.Prepare(map[string]any{"model": "ace-step-1.5", "prompt": "fixture"}); err != nil {
		t.Fatal(err)
	}
	var grants struct{ URLs map[string]string }
	if json.Unmarshal(dispatch.Data, &grants) != nil || len(grants.URLs) != 5 {
		t.Fatal("missing binary delivery grant")
	}
	put, _ := url.Parse(grants.URLs["media"])
	if put == nil || !strings.HasSuffix(put.Path, "/"+e.Key()+"/media") || put.Query().Get("X-Amz-SignedHeaders") != "host;if-none-match" {
		t.Fatal("unscoped media write grant")
	}
	read, err := client.ExecutionMediaURL(e)
	if err != nil || read == put.String() || strings.Contains(read, "if-none-match") {
		t.Fatal("invalid media read grant", err)
	}
	m := domain.PortableMedia{Format: "wav", Duration: 30, Size: int64(len(fixture)), SHA256: sourceHash([]byte(fixture))}
	out, err := validateTrialMedia(t.Context(), client, e, "ace-step-music", m)
	if err != nil || out.MIME != "audio/wav" || out.SHA256 != m.SHA256 {
		t.Fatal("valid streamed trial was rejected", err)
	}
	m.SHA256 = strings.Repeat("a", 64)
	if _, err = validateTrialMedia(t.Context(), client, e, "ace-step-music", m); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatal("changed media passed trial validation")
	}
}
