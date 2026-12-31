package compute

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Independent release pins taken from ca5fdb4. The runtime hash covers the
// exact compact JSON stored by M8, including each H3 profile's environment.
func TestM9PreserveM8Release(t *testing.T) {
	var pins map[string]struct{ Modality, Plugin, Version, SHA256, Runtime string }
	data, err := os.ReadFile("testdata/m8_artifacts.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &pins); err != nil {
		t.Fatal(err)
	}
	if len(pins) != 13 {
		t.Fatal("incomplete baseline")
	}
	postM8Artifacts := map[string]bool{
		"art-modal-sheetsage2-v1":               true,
		"art-modal-voxcpm2-v1":                  true,
		"art-modal-comfyui-workflow-starter-v2": true,
		"art-modal-vllm-serverless-llm-v2":      true,
	}
	for _, a := range BuiltinArtifacts() {
		if postM8Artifacts[a.ID] {
			continue
		}
		p, ok := pins[a.ID]
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(a.RuntimeSpecJSON)))
		if !ok || p.SHA256 != a.ArtifactSHA256 || sum != p.Runtime || a.Version != p.Version || string(a.Modality) != p.Modality || a.ProtocolPluginID != p.Plugin || !a.Enabled {
			t.Errorf("M8 release drift: %s", a.ID)
		}
		delete(pins, a.ID)
	}
	if len(pins) != 0 {
		t.Fatal("missing M8 artifacts", pins)
	}
}

func TestM15SheetSage2ModalArtifact(t *testing.T) {
	var found *modalBundle
	for i := range modalBundles {
		if modalBundles[i].artifact.ID == "art-modal-sheetsage2-v1" {
			found = &modalBundles[i]
			break
		}
	}
	if found == nil {
		t.Fatal("missing art-modal-sheetsage2-v1 in modalBundles")
	}
	art, spec := found.artifact, found.spec
	if art.Modality != domain.ModalityAudio || art.ProtocolPluginID != "managed-transcription" || !art.Enabled {
		t.Fatalf("unexpected sheetsage2 artifact metadata: %+v", art)
	}
	if spec.ModelID != "sheetsage2" || spec.Endpoint != "/v1/audio/music/transcriptions" ||
		spec.GPU != "L4" || !spec.Snapshot || spec.Scaledown != 15 || spec.TimeoutSec != 360 ||
		spec.AccessMode != domain.AccessPublic || spec.CommercialUseAllowed == nil || !*spec.CommercialUseAllowed {
		t.Fatalf("unexpected sheetsage2 runtime spec: %+v", spec)
	}
	if spec.DeployEnv["RELAYMUX_WORKER_CPU"] != "4.0" || spec.DeployEnv["RELAYMUX_WORKER_MEMORY_MIB"] != "16384" {
		t.Fatalf("unexpected sheetsage2 worker sizing: %+v", spec.DeployEnv)
	}
	src := string(found.source)
	for _, required := range []string{
		`enable_memory_snapshot=ENABLE_GPU_SNAPSHOT`,
		`experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT}`,
		`@modal.enter(snap=ENABLE_GPU_SNAPSHOT)`,
		`"HF_HUB_OFFLINE": "1"`,
		`"TRANSFORMERS_OFFLINE": "1"`,
		`INFERENCE_HARD_TIMEOUT_SEC = min(240,`,
		`"RELAYMUX_SHARED_VOLUME": VOLUME_NAME,`,
		`WEIGHTS_DIR = "/models/sheetsage2"`,
		`def download_weights()`,
		`def parse_beats_and_downbeats(`,
		`def parse_melody_full(`,
		`def build_transcription_outputs(`,
	} {
		if !strings.Contains(src, required) {
			t.Errorf("sheetsage2 assembled source missing %q", required)
		}
	}
	if strings.Count(src, `secrets=[auth_secret]`) < 3 {
		t.Errorf("sheetsage2 must attach secrets=[auth_secret] to download_weights, SheetSage2Worker, and web_app")
	}
}

func TestYuE2InstrumentalArm2Artifact(t *testing.T) {
	var found *modalBundle
	for i := range modalBundles {
		if modalBundles[i].artifact.ID == "art-modal-yue2-v1" {
			found = &modalBundles[i]
			break
		}
	}
	if found == nil {
		t.Fatal("missing art-modal-yue2-v1 in modalBundles")
	}
	src := string(found.source)
	for _, required := range []string{
		`"RELAYMUX_SHARED_VOLUME": VOLUME_NAME,`,
		`INSTRUMENTAL_LORA_REPO = os.environ.get("YUE2_INSTRUMENTAL_LORA_REPO", "stevensu/YuE2-3B-instrumental-kto-lora")`,
		`27643e2bc397a84eb6549eeddea3e704632b10ad02b248e951d0510ad39a829e`,
		`INSTRUMENTAL_LORA_PATH = "/models/yue2/loras/stevensu_kto.safetensors"`,
		`"HF_HUB_OFFLINE": "1"`,
		`"TRANSFORMERS_OFFLINE": "1"`,
		`def build_instrumental_section_lyrics(`,
		`def convert_abc_vocal_to_ins(`,
		`def sync_instrumental_lora_weights(`,
		`def load_instrumental_lora_cpu(`,
		`def apply_lora_inplace(`,
	} {
		if !strings.Contains(src, required) {
			t.Errorf("yue2_music assembled source missing %q", required)
		}
	}
}

func TestPhase1VoxCPM2ModalArtifact(t *testing.T) {
	var found *modalBundle
	for i := range modalBundles {
		if modalBundles[i].artifact.ID == "art-modal-voxcpm2-v1" {
			found = &modalBundles[i]
			break
		}
	}
	if found == nil {
		t.Fatal("missing art-modal-voxcpm2-v1 in modalBundles")
	}
	art, spec := found.artifact, found.spec
	if art.Modality != domain.ModalityAudio || art.ProtocolPluginID != "managed-speech" || !art.Enabled {
		t.Fatalf("unexpected voxcpm2 artifact metadata: %+v", art)
	}
	if spec.ModelID != "voxcpm2" || spec.Endpoint != "/v1/audio/speech" ||
		spec.GPU != "L4" || !spec.Snapshot || spec.Scaledown != 15 || spec.TimeoutSec != 360 ||
		spec.AccessMode != domain.AccessPublic || spec.CommercialUseAllowed == nil || !*spec.CommercialUseAllowed {
		t.Fatalf("unexpected voxcpm2 runtime spec: %+v", spec)
	}
	if spec.DeployEnv["RELAYMUX_WORKER_CPU"] != "4.0" || spec.DeployEnv["RELAYMUX_WORKER_MEMORY_MIB"] != "24576" {
		t.Fatalf("unexpected voxcpm2 worker sizing: %+v", spec.DeployEnv)
	}
	src := string(found.source)
	for _, required := range []string{
		`enable_memory_snapshot=ENABLE_GPU_SNAPSHOT`,
		`experimental_options={"enable_gpu_snapshot": ENABLE_GPU_SNAPSHOT}`,
		`@modal.enter(snap=ENABLE_GPU_SNAPSHOT)`,
		`"HF_HUB_OFFLINE": "1"`,
		`"TRANSFORMERS_OFFLINE": "1"`,
		`"PYTORCH_CUDA_ALLOC_CONF": "expandable_segments:False"`,
		`"RELAYMUX_SHARED_VOLUME": VOLUME_NAME,`,
		`HF_MODEL_REPO = os.environ.get("VOXCPM2_HF_REPO", "openbmb/VoxCPM2")`,
		`WEIGHTS_DIR = "/models/voxcpm2"`,
		`def download_weights()`,
		`def sanitize_style_prompt(`,
		`def chunk_speech_text(`,
		`voice_design_anchor_chunk0.wav`,
		`def synthesize_speech_job(`,
		`def probe_audio_metrics(`,
	} {
		if !strings.Contains(src, required) {
			t.Errorf("voxcpm2 assembled source missing %q", required)
		}
	}
	if strings.Count(src, `secrets=[auth_secret]`) < 3 {
		t.Errorf("voxcpm2 must attach secrets=[auth_secret] to download_weights, VoxCPM2Worker, and web_app")
	}
}

func TestM16ModalV2VolumeIsolationArtifacts(t *testing.T) {
	for _, id := range []string{"art-modal-comfyui-workflow-starter-v2", "art-modal-vllm-serverless-llm-v2"} {
		var found *modalBundle
		for i := range modalBundles {
			if modalBundles[i].artifact.ID == id {
				found = &modalBundles[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("missing %s in modalBundles", id)
		}
		if found.artifact.Version != "1.1.0" || !found.artifact.Enabled {
			t.Fatalf("unexpected v2 artifact metadata for %s: %+v", id, found.artifact)
		}
		src := string(found.source)
		for _, want := range []string{
			`VOLUME_NAME = os.environ.get("RELAYMUX_SHARED_VOLUME", "relaymux-shared-models")`,
			`"RELAYMUX_SHARED_VOLUME": VOLUME_NAME,`,
		} {
			if !strings.Contains(src, want) {
				t.Errorf("%s source missing %q", id, want)
			}
		}
	}
}
