package compute

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ops"
)

//go:embed workloads/sdxl.json
var starterJSON []byte

func starter() domain.Workflow {
	var w domain.Workflow
	if err := json.Unmarshal(starterJSON, &w); err != nil {
		panic(err)
	}
	w.Checkpoints = defaultWeights()
	return w
}

func defaultWeights() map[string]string {
	return map[string]string{domain.SDXLCheckpoint: "e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"}
}

// Reviewed private images may bundle additional weights. No user-supplied URLs or paths.
func WithCheckpoints(raw string) (Option, error) {
	pins := defaultWeights()
	if raw != "" {
		var extra map[string]string
		if json.Unmarshal([]byte(raw), &extra) != nil || len(extra) > 32 {
			return nil, domain.ErrInvalidConfig
		}
		for name, digest := range extra {
			if !checkpointName.MatchString(name) || !checkpointHash.MatchString(digest) || pins[name] != "" {
				return nil, domain.ErrInvalidConfig
			}
			pins[name] = digest
		}
	}
	return func(s *Service) { s.checkpoints = pins }, nil
}

var checkpointName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,112}\.safetensors$`)
var checkpointHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

type PlanRequest struct {
	SnapshotMode string             `json:"snapshot_mode,omitempty"`
	FlashBoot    string             `json:"flashboot,omitempty"`
	IdleSeconds  int                `json:"idle_seconds,omitempty"`
	Runtime      *domain.Runtime    `json:"runtime,omitempty"`
	Engine       string             `json:"engine"`
	Name         string             `json:"name"`
	Version      string             `json:"version"`
	Workflow     *domain.Workflow   `json:"workflow,omitempty"`
	ConnectionID string             `json:"connection_id"`
	Mode         domain.ComputeMode `json:"mode"`
	Region       string             `json:"region"`
	GPU          string             `json:"gpu,omitempty"`
}
type TargetAdapter interface {
	WorkloadDriver
	Target(domain.ComputeMode, string) (domain.DeploymentTarget, error)
}

func WithWorkerImages(comfy, text string) Option {
	return func(s *Service) { s.images = map[string]string{"comfyui": comfy, "vllm": text} }
}

var imagePin = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*(/[a-z0-9][a-z0-9._-]*)+@sha256:[a-f0-9]{64}$`)

func runtimeFor(engine string) domain.Runtime {
	if m, ok := portableCatalog.Models[engine]; ok {
		deps := map[string]string{"python": "3.11"}
		if m.Commit != "" {
			deps["source_commit"] = m.Commit
		}
		if m.Library != "" {
			deps["model_runtime"] = m.Library
		}
		if m.Tier != "" {
			deps["h3_tier"] = m.Tier
		}
		return domain.Runtime{Engine: engine, Version: portableBlueprint(engine, nil).Version, Dependencies: deps}
	}
	if engine == "comfyui" {
		return domain.Runtime{Engine: engine, Version: "0.3.65", Nodes: domain.TrustedNodes("0.3.65"), Dependencies: map[string]string{"torch": "2.8.0", "python": "3.11"}}
	}
	return domain.Runtime{Engine: engine, Version: "0.10.2", Dependencies: map[string]string{"torch": "2.8.0", "python": "3.11"}}
}

func (s *Service) Profiles() map[string]any {
	runtimes := []domain.Runtime{runtimeFor("comfyui"), runtimeFor("vllm")}
	ready := map[string]bool{"comfyui": imagePin.MatchString(s.images["comfyui"]), "vllm": imagePin.MatchString(s.images["vllm"])}
	for _, engine := range slices.Sorted(maps.Keys(portableCatalog.Models)) {
		runtimes = append(runtimes, runtimeFor(engine))
		ready[engine] = imagePin.MatchString(s.workerImage(engine))
	}
	return map[string]any{"preparation_required": true, "preparation_configured": s.preparedDir != "", "starter": starter(), "checkpoints": s.approvedWeights(), "runtimes": runtimes, "ready": ready, "gpus": portableCatalog.GPUs}
}

func makeBuild(req PlanRequest, t domain.DeploymentTarget) (domain.WorkloadBuild, error) {
	return makeBuildWithWeights(req, t, nil)
}

func makeBuildWithWeights(req PlanRequest, t domain.DeploymentTarget, weights map[string]string) (domain.WorkloadBuild, error) {
	var b domain.WorkloadBuild
	if !imagePin.MatchString(t.Image) {
		return b, fmt.Errorf("%w: missing operator-pinned worker image", domain.ErrInvalidConfig)
	}
	if req.Runtime != nil && !reflect.DeepEqual(*req.Runtime, runtimeFor(req.Engine)) {
		return b, fmt.Errorf("%w: incompatible runtime, dependency or node version", domain.ErrInvalidConfig)
	}
	commercial := false
	w := domain.WorkloadBlueprint{Name: req.Name, Version: req.Version, EntryPoint: req.Engine, MinVRAMMiB: 16384, Requires: []string{"https", "private-inference"}, Policy: domain.PublicationPolicy{TimeoutSec: 120, AccessMode: domain.AccessWhitelistOnly, CommercialUseAllowed: &commercial}}
	switch req.Engine {
	case "comfyui":
		if req.Workflow == nil {
			return b, domain.ErrInvalidConfig
		}
		if err := req.Workflow.Validate(); err != nil {
			return b, err
		}
		raw, err := json.Marshal(req.Workflow)
		if err != nil || len(raw) > 12000 {
			return b, fmt.Errorf("%w: workflow exceeds 12000 bytes", domain.ErrInvalidConfig)
		}
		if err = json.Unmarshal(raw, &w.Workflow); err != nil {
			return b, err
		}
		w.Inputs = map[string]string{}
		for name, f := range req.Workflow.Fields {
			w.Inputs[name] = f.Type
		}
		w.Outputs = map[string]string{"image": "image/png"}
		w.Weights = req.Workflow.Checkpoints
		w.PluginID = "workflow-image"
		w.Modality = domain.ModalityImage
		w.Policy.ModelID = req.Name
		w.Policy.Endpoint = "/v1/images/generations"
	case "vllm":
		if req.Workflow != nil {
			return b, domain.ErrInvalidConfig
		}
		commercial = true
		w.Inputs = map[string]string{"messages": "chat", "stream": "boolean"}
		w.Outputs = map[string]string{"choices": "chat.completion", "stream": "text/event-stream"}
		w.Weights = map[string]string{"model.safetensors": "fdf756fa7fcbe7404d5c60e26bff1a0c8b8aa1f72ced49e7dd0210fe288fb7fe"}
		w.Modality = domain.ModalityLLM
		w.Policy.ModelID = "qwen2.5-0.5b"
		w.Policy.Endpoint = "/v1/chat/completions"
		w.Requires = append(w.Requires, "sse")
	default:
		m, ok := portableCatalog.Models[req.Engine]
		if !ok {
			return b, domain.ErrUnsupportedAction
		}
		w = portableBlueprint(req.Engine, weights)
		if req.Workflow != nil || len(weights) == 0 || req.Name != req.Engine || req.Version != w.Version {
			return b, domain.ErrInvalidConfig
		}
		if m.SnapshotDisabled && req.SnapshotMode != "" && req.SnapshotMode != "off" {
			return b, domain.ErrUnsupportedAction
		}
	}
	cfg := domain.DeploymentConfig{Concurrency: 1, MaxWorkers: 1, IdleSeconds: 180, SnapshotMode: req.SnapshotMode, FlashBoot: req.FlashBoot}
	if model := portableCatalog.Models[req.Engine]; model.Pipeline {
		if !validPipelineURL(t.PipelineURL) {
			return b, fmt.Errorf("%w: missing approved CPU pipeline", domain.ErrInvalidConfig)
		}
		if model.Tier != "" {
			cfg.IdleSeconds = 2
			if req.IdleSeconds != 0 && req.IdleSeconds != 2 {
				return b, domain.ErrInvalidConfig
			}
		}
	}
	if t.Supports("memory-snapshot") && cfg.SnapshotMode == "" {
		cfg.SnapshotMode = "off"
	}
	if t.Supports("flashboot") && t.Mode == domain.Serverless && cfg.FlashBoot == "" {
		cfg.FlashBoot = "OFF"
	}
	if req.IdleSeconds != 0 {
		if t.Mode != domain.Serverless || req.IdleSeconds < 2 || req.IdleSeconds > 1800 {
			return b, domain.ErrInvalidConfig
		}
		cfg.IdleSeconds = req.IdleSeconds
	}
	spec, err := json.Marshal(cfg)
	if err != nil {
		return b, err
	}
	b = domain.WorkloadBuild{Runtime: runtimeFor(req.Engine), Blueprint: w, Target: t, Artifact: domain.ComputeArtifact{Name: w.Name, Version: w.Version, Modality: w.Modality, ProtocolPluginID: w.PluginID, Driver: t.Driver, Enabled: true, ArtifactSHA256: strings.Split(t.Image, "@sha256:")[1], RuntimeSpecJSON: string(spec)}}
	_, _, digest, err := b.Digests()
	b.Artifact.ID = "build-" + digest
	return b, err
}

func (s *Service) Plan(ctx context.Context, a domain.Actor, req PlanRequest, save bool) (domain.WorkloadBuild, error) {
	var b domain.WorkloadBuild
	if !s.enabled {
		return b, domain.ErrComputeDisabled
	}
	_, dc, drv, err := s.resolveDriverContext(ctx, req.ConnectionID)
	if err != nil {
		return b, err
	}
	adapter, ok := drv.(TargetAdapter)
	if !ok {
		return b, domain.ErrUnsupportedAction
	}
	var t domain.DeploymentTarget
	if req.GPU != "" {
		gpu, ok := adapter.(interface {
			TargetGPU(domain.ComputeMode, string, string) (domain.DeploymentTarget, error)
		})
		if !ok {
			return b, domain.ErrUnsupportedAction
		}
		t, err = gpu.TargetGPU(req.Mode, req.Region, req.GPU)
	} else {
		t, err = adapter.Target(req.Mode, req.Region)
	}
	if err != nil {
		return b, err
	}
	if m, ok := portableCatalog.Models[req.Engine]; ok && t.VRAMMiB < m.VRAM {
		return b, domain.ErrUnsupportedAction
	}
	t.Driver, t.ConnectionID, t.Image = drv.Type(), dc.Connection.ID, s.workerImage(req.Engine)
	t.PipelineURL = s.portable[req.Engine].PipelineURL
	if req.Workflow != nil {
		weights := map[string]string{}
		for id, node := range req.Workflow.Graph {
			node.Meta = nil
			req.Workflow.Graph[id] = node
			if node.Class == "CheckpointLoaderSimple" {
				name, _ := node.Inputs["ckpt_name"].(string)
				digest := s.approvedWeights()[name]
				if digest == "" || req.Workflow.Checkpoints != nil && req.Workflow.Checkpoints[name] != digest {
					return b, fmt.Errorf("%w: unapproved or mismatched weight at node %s", domain.ErrInvalidConfig, id)
				}
				weights[name] = digest
			}
		}
		req.Workflow.Checkpoints = weights
	}
	storage, err := ops.ExecutionStorage(ctx, s.store, s.egress, "")
	if err != nil {
		return b, err
	}
	t.DeliveryRoot = storage.ExecutionRoot()
	_, _, weights := s.portable[req.Engine].recipe(req.Engine)
	b, err = makeBuildWithWeights(req, t, weights)
	if err != nil {
		return b, err
	}
	if err = s.attachPrepared(&b); err != nil {
		return b, err
	}
	if err = checkBuild(ctx, dc, drv, b); err != nil {
		return b, err
	}
	if save {
		err = s.store.RegisterBuild(ctx, a, b)
	}
	return b, err
}

func workerConfig(b domain.WorkloadBuild) (string, error) {
	cfg, err := b.Config()
	if err != nil {
		return "", err
	}
	bp, rt, _, err := b.Digests()
	if err != nil {
		return "", err
	}
	plan := map[string]any{"config": cfg, "artifact": b.Artifact.ID, "delivery_root": b.Target.DeliveryRoot, "mode": b.Target.Mode, "engine": b.Runtime.Engine, "model": b.Blueprint.Policy.ModelID, "workflow": b.Blueprint.Workflow, "weights": b.Blueprint.Weights, "blueprint": bp, "runtime": rt}
	if model, ok := portableCatalog.Models[b.Runtime.Engine]; ok {
		if !b.Target.Durable() || b.Target.Prepared.ImageRuntime == "" {
			return "", domain.ErrInvalidConfig
		}
		if model.SnapshotDisabled && cfg.SnapshotMode != "" && cfg.SnapshotMode != "off" {
			return "", domain.ErrUnsupportedAction
		}
		plan["endpoint"] = b.Blueprint.Policy.Endpoint
		plan["weight_bytes"] = b.Target.Prepared.WeightBytes
		if model.Modality != "" {
			plan["memory_mib"] = model.MemoryMiB
			plan["job_timeout"] = model.Timeout
		}
		if model.Tier != "" {
			if cfg.IdleSeconds != 2 || cfg.MinWorkers != 0 || cfg.MaxWorkers != 1 || cfg.Concurrency != 1 {
				return "", domain.ErrInvalidConfig
			}
			plan["tier"] = model.Tier
		}
		if model.Pipeline {
			if !validPipelineURL(b.Target.PipelineURL) {
				return "", domain.ErrInvalidConfig
			}
			plan["pipeline"] = true
		}
	}
	data, err := json.Marshal(plan)
	return base64.StdEncoding.EncodeToString(data), err
}

func (s *Service) approvedWeights() map[string]string {
	if s.checkpoints == nil {
		return defaultWeights()
	}
	return s.checkpoints
}

func (s *Service) checkImage(b domain.WorkloadBuild) error {
	if err := s.checkPortable(b); err != nil {
		return err
	}
	if b.Target.Image != "" {
		proof, err := s.verifiedAssets(b)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(proof, b.Target.Prepared) {
			return fmt.Errorf("%w: prepared assets changed, register a new revision", domain.ErrInvalidConfig)
		}
	}
	if b.Target.Image != "" {
		if !reflect.DeepEqual(b.Runtime, runtimeFor(b.Runtime.Engine)) {
			return fmt.Errorf("%w: runtime drift", domain.ErrInvalidConfig)
		}
		if b.Runtime.Engine == "comfyui" {
			for name, digest := range b.Blueprint.Weights {
				if s.approvedWeights()[name] != digest {
					return fmt.Errorf("%w: unapproved checkpoint", domain.ErrInvalidConfig)
				}
			}
		}
	}
	if b.Target.Image != "" && (!imagePin.MatchString(b.Target.Image) || s.workerImage(b.Runtime.Engine) != b.Target.Image || !strings.HasSuffix(b.Target.Image, "@sha256:"+b.Artifact.ArtifactSHA256)) {
		return fmt.Errorf("%w: unapproved image", domain.ErrInvalidConfig)
	}
	return nil
}
