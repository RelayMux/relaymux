package compute

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestPreparedFence(t *testing.T) {
	dir := t.TempDir()
	img := "ghcr.io/example/start@sha256:" + strings.Repeat("a", 64)
	s := &Service{}
	WithWorkerImages(img, img)(s)

	wf := starter()
	target := domain.DeploymentTarget{Image: img, Driver: "runpod", Mode: domain.Dedicated, ConnectionID: "conn", Region: "US-IL-1", GPU: "RTX4090", VRAMMiB: 24576, Capabilities: []string{"https", "private-inference"}}
	b, err := makeBuild(PlanRequest{Name: "sdxl", Version: "1", Engine: "comfyui", Workflow: &wf}, target)
	if err != nil {
		t.Fatal(err)
	}
	if s.checkImage(b) == nil {
		t.Fatal("unprepared build bypassed CPU gate")
	}
	WithPreparedDir(dir)(s)
	oldBP, oldRT, oldBuild, _ := b.Digests()
	manifest, _, _ := recipe("comfyui")
	proof := map[string]any{"version": 2, "manifest": manifest, "platform": "runpod", "region": "US-IL-1", "connection_id": "conn", "engine": "comfyui", "volume": "gsb_sample", "image": img, "archive": strings.Repeat("b", 64), "weights": defaultWeights(), "weight_bytes": int64(6938081905), "verified_at": time.Now().Unix()}
	path := filepath.Join(dir, "conn-comfyui.json")
	save := func() {
		raw, _ := json.Marshal(proof)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if err = s.attachPrepared(&b); err != nil {
		t.Fatal(err)
	}
	bp, rt, build, err := b.Digests()
	if err != nil || bp != oldBP || rt != oldRT || oldBuild == build || b.Artifact.ID != "build-"+build || s.checkImage(b) != nil {
		t.Fatal("wrong identity")
	}
	for k, bad := range map[string]any{"version": 1, "image_runtime": strings.Repeat("e", 64), "manifest": strings.Repeat("a", 64), "region": "auto", "platform": "modal", "verified_at": time.Now().Unix() - 901, "volume": "gsb_different", "archive": strings.Repeat("0", 64), "weights": map[string]string{}, "engine": "vllm", "image": "tag", "connection_id": "other", "weight_bytes": 0, "cmd": "sh"} {
		original := proof[k]
		proof[k] = bad
		save()
		if s.checkImage(b) == nil {
			t.Fatalf("%s drift not blocked", k)
		}
		if original == nil {
			delete(proof, k)
		} else {
			proof[k] = original
		}
	}
	save()
	if err = os.WriteFile(filepath.Join(dir, "conn-comfyui.running"), []byte("pending"), 0600); err != nil || s.checkImage(b) == nil {
		t.Fatal("pending preparation accepted", err)
	}
}

func TestColdPolicyIdentity(t *testing.T) {
	flow := starter()
	target, _ := (&ModalDriver{}).Target(domain.Serverless, "auto")
	target.Driver = "modal"
	target.ConnectionID = "conn"
	target.Image = "ghcr.io/example/start@sha256:" + strings.Repeat("a", 64)
	manifest, _, _ := recipe("comfyui")
	target.Prepared = &domain.PreparedAssets{Version: 2, Manifest: manifest, Archive: strings.Repeat("a", 64), Engine: "comfyui", WeightBytes: 6938081905, Volume: "verified"}
	target.DeliveryRoot = strings.Repeat("f", 64)
	seen := map[string]bool{}
	for _, mode := range []string{"off", "cpu", "gpu", "bad"} {
		req := PlanRequest{Name: "lake", Version: "1", Engine: "comfyui", Workflow: &flow, SnapshotMode: mode}
		b, err := makeBuild(req, target)
		if mode == "bad" {
			if err == nil {
				t.Fatal("invalid snapshot")
			}
			continue
		}
		if err != nil || seen[b.Artifact.ID] {
			t.Fatal(err, "duplicate artifact")
		}
		seen[b.Artifact.ID] = true
		bundle, err := portableModalBundle(b)
		if err != nil || bundle.spec.DeployEnv["RM_MANIFEST"] != manifest {
			t.Fatal(err)
		}
		req.FlashBoot = "FLASHBOOT"
		if _, err = makeBuild(req, target); err == nil {
			t.Fatal("mixed policy")
		}
	}
}

func TestModalRuntimeLayoutIdentity(t *testing.T) {
	flow := starter()
	target, _ := (&ModalDriver{}).Target(domain.Serverless, "auto")
	target.Driver, target.ConnectionID = "modal", "conn"
	target.Image = "ghcr.io/example/start@sha256:" + strings.Repeat("a", 64)
	target.DeliveryRoot = strings.Repeat("f", 64)
	manifest, size, _ := recipe("comfyui")
	assets := domain.PreparedAssets{Version: 2, Manifest: manifest, Engine: "comfyui", Volume: "verified", WeightBytes: size}
	req := PlanRequest{Name: "lake", Version: "1", Engine: "comfyui", Workflow: &flow, SnapshotMode: "gpu"}
	digest := strings.Repeat("d", 64)
	seen := map[string]bool{}
	for _, layout := range []string{"archive", "image", "changed", "mixed", "missing"} {
		p := assets
		if layout == "archive" || layout == "mixed" {
			p.Archive = digest
		}
		if layout == "image" || layout == "mixed" {
			p.ImageRuntime = digest
		}
		if layout == "changed" {
			p.ImageRuntime = strings.Repeat("e", 64)
		}
		target.Prepared = &p
		b, err := makeBuild(req, target)
		if layout == "mixed" || layout == "missing" {
			if err == nil {
				t.Fatalf("accepted %s runtime", layout)
			}
			continue
		}
		if err != nil || seen[b.Artifact.ID] {
			t.Fatalf("%s identity: %v", layout, err)
		}
		seen[b.Artifact.ID] = true
		bundle, err := portableModalBundle(b)
		env := bundle.spec.DeployEnv
		if err != nil || env["RM_IMAGE_RUNTIME"] != p.ImageRuntime || env["RM_ARCHIVE"] != p.Archive || env["RM_IMAGE"] != target.Image {
			t.Fatalf("%s bundle: %v", layout, err)
		}
	}
}
