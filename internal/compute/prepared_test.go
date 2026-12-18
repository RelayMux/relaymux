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
	WithPreparedDir(dir)(s)
	wf := starter()
	target := domain.DeploymentTarget{Image: img, Driver: "runpod", Mode: domain.Dedicated, ConnectionID: "conn", Region: "US-IL-1", GPU: "RTX4090", VRAMMiB: 24576, Capabilities: []string{"https", "private-inference"}}
	b, err := makeBuild(PlanRequest{Name: "sdxl", Version: "1", Engine: "comfyui", Workflow: &wf}, target)
	if err != nil {
		t.Fatal(err)
	}
	if s.checkImage(b) == nil {
		t.Fatal("unprepared build bypassed CPU gate")
	}
	oldBP, oldRT, oldBuild, _ := b.Digests()
	proof := map[string]any{"connection_id": "conn", "engine": "comfyui", "volume": "gsb_sample", "image": img, "archive": strings.Repeat("b", 64), "weights": defaultWeights(), "weight_bytes": int64(6938081905), "verified_at": time.Now().Unix()}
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
	for k, bad := range map[string]any{"verified_at": time.Now().Unix() - 901, "volume": "gsb_different", "archive": strings.Repeat("0", 64), "weights": map[string]string{}, "engine": "vllm", "image": "tag", "connection_id": "other", "weight_bytes": 0, "cmd": "sh"} {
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
}
