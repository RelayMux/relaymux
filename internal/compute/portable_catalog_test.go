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

func putPortableFixture(t *testing.T, dir, file string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, file)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func portableTestProfile(engine string) portableProfile {
	m := portableCatalog.Models[engine]
	files := map[string]portableFile{}
	for name, digest := range m.Pins {
		files[name] = portableFile{digest, 8}
	}
	for _, name := range m.Required {
		files[name] = portableFile{strings.Repeat("1", 64), 10}
	}
	if m.FileCount > 0 {
		// Synthetic inventory entries test the required count. They are not model pins.
		files["fixture_a.data"] = portableFile{strings.Repeat("2", 64), 1}
		files["fixture_b.data"] = portableFile{strings.Repeat("3", 64), 2}
	}
	return portableProfile{Image: "ghcr.io/example/fixture@sha256:" + strings.Repeat("e", 64), Files: files}
}

func TestPortableTargetsAndReceipts(t *testing.T) {
	dir := t.TempDir()
	py, err := exec.LookPath("python")
	if err != nil {
		py, err = exec.LookPath("python3")
		if err != nil {
			t.Fatal("local Python interpreter required for the offline runner fixture")
		}
	}
	const fixture = `import json, sys
entry = json.load(sys.stdin)
assert entry['action'] == 'verify_connection' and entry['prepared_volume'] == 'verified-volume'
print(json.dumps({'ok': True, 'volume_verified': True, 'registry_verified': True}))
`
	mock := filepath.Join(dir, "fixture.py")
	if err = os.WriteFile(mock, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	modal := NewModalDriver(ModalDriverConfig{RunnerPath: mock, PythonBin: py, ExpectedRunnerSHA256: sourceHash([]byte(fixture))})
	runpod := NewRunpodDriver()
	stock := ""
	runpod.transport = func(req *http.Request, _ egress.RequestOptions) (*http.Response, error) {
		if req.URL.Host != "api.runpod.io" || req.Method != "GET" {
			t.Fatal("preflight performed a mutating operation")
		}
		response := `{}`
		switch req.URL.Path {
		case "/v2/global-volumes/verified-volume", "/v2/registries/private-pull":
			response = `{"id":"` + filepath.Base(req.URL.Path) + `"}`
		case "/v2/catalog/gpus":
			response = stock
		case "/v2/account":
		default:
			t.Fatal("unexpected provider request", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	}
	profiles := map[string]portableProfile{}
	for name, model := range portableCatalog.Models {
		if model.Modality == "" {
			profiles[name] = portableTestProfile(name)
		}
	}
	option, err := WithPortableProfiles(putPortableFixture(t, dir, "operator.json", profiles))
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{preparedDir: dir}
	option(s)
	for engine, p := range profiles {
		t.Run(engine, func(t *testing.T) {
			m := portableCatalog.Models[engine]
			manifest, size, weights := p.recipe(engine)
			if engine == "qwen-image-layered" && manifest != "c371cd99d19e60cd529ed1dec8d45a7e579116f9193b203b886abac26b569064" {
				t.Fatal("manifest serialization differs from the worker")
			}
			modalGPU, pool, podGPU := "L4", "ADA_24", "RTX4090"
			if engine == "seedvr2-upscale" {
				modalGPU = "A10G"
			}
			if m.VRAM == 81920 {
				modalGPU, pool, podGPU = "H100", "HOPPER_80", "H100"
			}
			stockRaw, _ := json.Marshal(map[string]any{"gpus": []any{map[string]any{
				"id": podGPUIDs[podGPU], "pool": pool, "secure": true, "memory": m.VRAM / 1024,
				"dataCenters": []any{map[string]string{"id": "US-IL-1", "availability": "LOW"}},
			}}})
			stock = string(stockRaw)
			request := PlanRequest{Engine: engine, Name: engine, Version: "1.0.0"}
			var bp, rt string
			builds := map[string]bool{}
			for _, tc := range []struct {
				driver                      WorkloadDriver
				mode                        domain.ComputeMode
				region, gpu, identity, keys string
			}{
				{modal, domain.Serverless, "auto", modalGPU, "fixture-modal-id", `{"token_id":"fixture-modal-id","token_secret":"fixture-modal-secret","registry_secret":"private-pull"}`},
				{runpod, domain.Serverless, "US-IL-1", pool, "fixture-manage-key", `{"api_key":"fixture-manage-key","inference_key":"fixture-invoke-key","registry_id":"private-pull"}`},
				{runpod, domain.Dedicated, "US-IL-1", podGPU, "fixture-manage-key", `{"api_key":"fixture-manage-key","inference_key":"fixture-invoke-key","registry_id":"private-pull"}`},
			} {
				driver := tc.driver.(interface {
					TargetGPU(domain.ComputeMode, string, string) (domain.DeploymentTarget, error)
				})
				target, err := driver.TargetGPU(tc.mode, tc.region, tc.gpu)
				if err != nil {
					t.Fatal(err)
				}
				target.Driver, target.Image, target.ConnectionID = tc.driver.Type(), p.Image, string(tc.driver.Type())+"-fixture"
				target.DeliveryRoot = strings.Repeat("4", 64)
				b, err := makeBuildWithWeights(request, target, weights)
				if err != nil {
					t.Fatal(err)
				}
				assets := domain.PreparedAssets{Engine: engine, Version: 2, ImageRuntime: strings.Repeat("a", 64), Manifest: manifest,
					Account: accountDigest(target.ConnectionID, tc.identity), Volume: "verified-volume", WeightBytes: size}
				proof := preparationReceipt{PreparedAssets: assets, Platform: target.Driver, Region: target.Region,
					ConnectionID: target.ConnectionID, Image: p.Image, Weights: weights, VerifiedAt: time.Now().Unix()}
				putPortableFixture(t, dir, target.ConnectionID+"-"+engine+".json", proof)
				if err = s.attachPrepared(&b); err != nil || s.checkImage(b) != nil {
					t.Fatal("valid fixture receipt rejected", err)
				}
				dc := DriverContext{Connection: domain.ComputeConnection{ID: target.ConnectionID, CredentialJSON: tc.keys}}
				if err = checkBuild(t.Context(), dc, tc.driver, b); err != nil {
					t.Fatal("valid preflight rejected", err)
				}
				bp2, rt2, build, err := b.Digests()
				if err != nil || builds[build] || bp != "" && (bp2 != bp || rt2 != rt) {
					t.Fatal("target changed logical identity", err)
				}
				bp, rt, builds[build] = bp2, rt2, true
				enc, err := workerConfig(b)
				var wire map[string]any
				data, _ := base64.StdEncoding.DecodeString(enc)
				if err != nil || json.Unmarshal(data, &wire) != nil || wire["endpoint"] != m.Endpoint || wire["model"] != m.Model {
					t.Fatal("worker protocol mismatch", err)
				}
				if tc.driver == modal {
					cfg, _ := b.Config()
					bundle, err := portableModalBundle(b)
					if err != nil || cfg.SnapshotMode != "off" || bundle.spec.DeployEnv["RM_IMAGE_RUNTIME"] == "" ||
						(tc.gpu != "L4" && bundle.spec.DeployEnv["RM_GPU"] != tc.gpu) {
						t.Fatal("Modal plan mismatch", err)
					}
				} else if cfg, _ := b.Config(); tc.mode == domain.Serverless && cfg.FlashBoot != "OFF" {
					t.Fatal("FlashBoot enabled without explicit selection")
				}
				if m.VRAM == 81920 {
					short := b
					short.Target.GPU, short.Target.VRAMMiB = map[string]string{"modal": "L4", "serverless": "ADA_24", "dedicated": "RTX4090"}[string(tc.mode)], 24576
					if tc.driver == modal {
						short.Target.GPU = "L4"
					}
					if !errors.Is(tc.driver.Preflight(t.Context(), dc, short), domain.ErrUnsupportedAction) {
						t.Fatal("accepted insufficient GPU")
					}
					short.Target.VRAMMiB = 81920
					if !errors.Is(tc.driver.Preflight(t.Context(), dc, short), domain.ErrUnsupportedAction) {
						t.Fatal("accepted invented GPU capacity")
					}
				}
				proof.WeightBytes++
				putPortableFixture(t, dir, target.ConnectionID+"-"+engine+".json", proof)
				if s.checkImage(b) == nil {
					t.Fatal("changed receipt accepted")
				}
			}
			if engine == "lokarts-cv-onnx" {
				w := portableBlueprint(engine, weights)
				if w.Policy.AccessMode != domain.AccessWhitelistOnly || !errors.Is(validateArtifactAccess(w.Policy, domain.Model{AccessMode: domain.AccessPublic}), domain.ErrInvalidConfig) {
					t.Fatal("public Lokarts publication accepted")
				}
				delete(p.Files, "fixture_b.data")
				if digest, _, _ := p.recipe(engine); digest != "" {
					t.Fatal("incomplete eleven-file receipt accepted")
				}
			}
		})
	}
}
