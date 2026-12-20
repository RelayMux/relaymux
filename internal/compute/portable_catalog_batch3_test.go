package compute

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestPortableBatch3AndExistingTargets(t *testing.T) {
	py, err := exec.LookPath("python")
	if err != nil {
		py, err = exec.LookPath("python3")
		if err != nil {
			t.Fatal("need local Python for Modal fixture")
		}
	}
	dir := t.TempDir()
	const runnerFixture = `import json, sys
data = json.load(sys.stdin)
assert data['action'] == 'verify_connection' and data['prepared_volume'] == 'fixture-volume'
print(json.dumps(dict(ok=True, volume_verified=True)))
`
	path := filepath.Join(dir, "modal-fixture.py")
	if err = os.WriteFile(path, []byte(runnerFixture), 0600); err != nil {
		t.Fatal(err)
	}
	modal := NewModalDriver(ModalDriverConfig{RunnerPath: path, PythonBin: py, ExpectedRunnerSHA256: sourceHash([]byte(runnerFixture))})
	runpod := NewRunpodDriver()
	var stock string
	runpod.transport = func(req *http.Request, _ egress.RequestOptions) (*http.Response, error) {
		if req.URL.Host != "api.runpod.io" || req.Method != "GET" {
			t.Fatal("test issued an unexpected management operation")
		}
		var response string
		switch req.URL.Path {
		case "/v2/account":
			response = `{}`
		case "/v2/global-volumes/fixture-volume":
			response = `{"id":"fixture-volume"}`
		case "/v2/catalog/gpus":
			response = stock
		default:
			t.Fatal("unrecognized fixture URL", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	}
	for _, engine := range []string{"comfyui", "vllm", "minimax-h3-lite", "minimax-h3-highspeed", "minimax-h3", "yue2"} {
		t.Run(engine, func(t *testing.T) {
			model := portableCatalog.Models[engine]
			request := PlanRequest{Engine: engine, Name: engine, Version: "1.0.0"}
			manifest, size, weights := recipe(engine)
			img := "ghcr.io/example/fixture@sha256:" + strings.Repeat("a", 64)
			svc := &Service{preparedDir: dir, images: map[string]string{engine: img}}
			if engine == "comfyui" {
				flow := starter()
				request.Workflow = &flow
			}
			var cpuURL string
			if model.Pipeline {
				cpuURL = "https://pipeline.example.test/" + engine
				profile := portableTestProfile(engine)
				profile.PipelineURL = cpuURL
				manifest, size, weights = profile.recipe(engine)
				img = profile.Image
				svc.portable = map[string]portableProfile{engine: profile}
			}
			mgpu, pool, pod, memory := "L4", "ADA_24", "RTX4090", 24
			if model.Tier != "" {
				mgpu, pool, pod, memory = "RTX-PRO-6000", "BLACKWELL_96", "RTX-PRO-6000", 96
			}
			data, _ := json.Marshal(map[string]any{"gpus": []map[string]any{{
				"id": podGPUIDs[pod], "pool": pool, "memory": memory, "secure": true,
				"dataCenters": []map[string]string{{"id": "US-IL-1", "availability": "LOW"}},
			}}})
			stock = string(data)
			var bp, rt string
			for _, tc := range []struct {
				driver                        WorkloadDriver
				mode                          domain.ComputeMode
				region, gpu, identity, config string
			}{
				{modal, domain.Serverless, "auto", mgpu, "fixture-modal", `{"token_id":"fixture-modal","token_secret":"fixture-modal-secret"}`},
				{runpod, domain.Serverless, "US-IL-1", pool, "fixture-manage", `{"api_key":"fixture-manage","inference_key":"fixture-invoke"}`},
				{runpod, domain.Dedicated, "US-IL-1", pod, "fixture-manage", `{"api_key":"fixture-manage","inference_key":"fixture-invoke"}`},
			} {
				adapter := tc.driver.(interface {
					TargetGPU(domain.ComputeMode, string, string) (domain.DeploymentTarget, error)
				})
				target, err := adapter.TargetGPU(tc.mode, tc.region, tc.gpu)
				if err != nil {
					t.Fatal(err)
				}
				target.Driver, target.ConnectionID, target.Image = tc.driver.Type(), "fixture", img
				target.DeliveryRoot, target.PipelineURL = strings.Repeat("1", 64), cpuURL
				build, err := makeBuildWithWeights(request, target, weights)
				if err != nil {
					t.Fatal(err)
				}
				proof := domain.PreparedAssets{Engine: engine, Manifest: manifest, WeightBytes: size, Volume: "fixture-volume",
					Account: accountDigest(target.ConnectionID, tc.identity), Version: 2}
				if model.Pipeline {
					proof.ImageRuntime = strings.Repeat("e", 64)
				} else {
					proof.Archive = strings.Repeat("e", 64)
				}
				putPortableFixture(t, dir, "fixture-"+engine+".json", preparationReceipt{PreparedAssets: proof, Region: target.Region,
					Platform: target.Driver, ConnectionID: "fixture", Image: img, Weights: weights, VerifiedAt: time.Now().Unix()})
				if err = svc.attachPrepared(&build); err != nil || svc.checkImage(build) != nil {
					t.Fatal("invalid CPU receipt or approved binding", err)
				}
				dc := DriverContext{Connection: domain.ComputeConnection{ID: "fixture", CredentialJSON: tc.config}}
				if err = checkBuild(t.Context(), dc, tc.driver, build); err != nil {
					t.Fatal("preflight failed", err)
				}
				blueprint, runtime, _, err := build.Digests()
				if err != nil || bp != "" && (bp != blueprint || rt != runtime) {
					t.Fatal("target changed logical digests", err)
				}
				bp, rt = blueprint, runtime
				if model.Tier != "" {
					cfg, _ := build.Config()
					if cfg.IdleSeconds != 2 || cfg.MinWorkers != 0 || cfg.MaxWorkers != 1 ||
						(tc.driver == modal && cfg.SnapshotMode != "off") || (tc.driver == runpod && tc.mode == domain.Serverless && cfg.FlashBoot != "OFF") {
						t.Fatal("H3 warmed idle capacity was configured")
					}
					encoded, err := workerConfig(build)
					var plan map[string]any
					decoded, _ := base64.StdEncoding.DecodeString(encoded)
					if err != nil || json.Unmarshal(decoded, &plan) != nil || plan["tier"] != model.Tier || plan["pipeline"] != true {
						t.Fatal("H3 tier missing from worker config", err)
					}
					for _, low := range []int{24576, 81920} {
						test := build
						test.Target.VRAMMiB = low
						if !errors.Is(checkBuild(t.Context(), dc, tc.driver, test), domain.ErrUnsupportedAction) {
							t.Fatal("H3 accepted insufficient VRAM")
						}
					}
					requestWithIdle := request
					requestWithIdle.IdleSeconds = 60
					if _, err = makeBuildWithWeights(requestWithIdle, target, weights); !errors.Is(err, domain.ErrInvalidConfig) {
						t.Fatal("H3 accepted an extended idle window")
					}
				}
				if model.Pipeline {
					build.Target.PipelineURL = "https://elsewhere.example.test"
					if svc.checkImage(build) == nil {
						t.Fatal("changed CPU dispatch address passed allocation fence")
					}
				}
			}
		})
	}
}

func TestYuE2PublicationAndDisclosure(t *testing.T) {
	policy := portableBlueprint("yue2", nil).Policy
	if policy.AccessMode != domain.AccessWhitelistOnly || policy.CommercialUseAllowed == nil || *policy.CommercialUseAllowed {
		t.Fatal("YuE2 policy allows public or commercial release")
	}
	for _, model := range []domain.Model{
		{AccessMode: domain.AccessPublic},
		{AccessMode: domain.AccessWhitelistOnly, VisibleInStorefront: true},
		{AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingPerCall, FixedMicro: 1},
		{AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingItems, RetailSpecJSON: "{}"},
	} {
		if err := validateArtifactAccess(policy, model); err == nil {
			t.Fatal("YuE2 admitted publication without an explicit hidden zero price")
		}
	}
	zero := domain.Model{AccessMode: domain.AccessWhitelistOnly, BillingMode: domain.BillingItems,
		RetailSpecJSON: `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":0}]}]}`}
	if err := validateArtifactAccess(policy, zero); err != nil {
		t.Fatal("YuE2 rejected an explicit zero retail item", err)
	}
	zero.RetailSpecJSON = strings.Replace(zero.RetailSpecJSON, `"price_micro":0`, `"price_micro":1`, 1)
	if err := validateArtifactAccess(policy, zero); err == nil {
		t.Fatal("YuE2 admitted a nonzero item price")
	}
	for _, addr := range []string{"http://cpu.example.test", "https://user@cpu.example.test", "https://cpu.example.test?callback=elsewhere", "https://cpu.example.test/a/../b"} {
		if validPipelineURL(addr) {
			t.Fatal("unscoped CPU dispatch address passed validation", addr)
		}
	}
	no := false
	disclosure := &domain.PortableMediaDisclosure{Name: "YuE2-3B", Repository: "m-a-p/YuE2-3B", VAE: "m-a-p/YuE2-Vae", Generated: true,
		Access: domain.AccessWhitelistOnly, CommercialUse: &no,
		License:    "CC BY-NC 4.0 (Non-Commercial Only — commercial SaaS billing requires explicit written license from M-A-P)",
		Disclosure: "AI-generated audio created with YuE2-3B (m-a-p/YuE2-3B, CC BY-NC 4.0 non-commercial weights)"}
	result := domain.PortableMedia{Format: "wav", Duration: 30, Size: 100, SHA256: strings.Repeat("a", 64), Metadata: disclosure, ABCScore: "K:C\nC D E F|"}
	if mime, err := result.ContentType("managed-music"); err != nil || mime != "audio/wav" || !result.MatchesMusicModel("yue2") || result.MatchesMusicModel("minimax-music-3") {
		t.Fatal("validated YuE2 attribution lost")
	}
	disclosure.CommercialUse = nil
	if _, err := result.ContentType("managed-music"); err == nil {
		t.Fatal("missing YuE2 commercial restriction accepted")
	}
}
