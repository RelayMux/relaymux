package compute

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed workloads/portable_catalog.json
var portableCatalogJSON []byte

type portableModel struct {
	Model, Endpoint, Commit, Inputs, Result string
	Version, Plugin, Library, Tier          string
	Pipeline                                bool
	Modality                                domain.Modality
	VRAM, Timeout                           int
	MemoryMiB                               int  `json:"memory_mib"`
	SnapshotDisabled                        bool `json:"snapshot_disabled"`
	FileCount                               int  `json:"file_count"`
	Access                                  domain.AccessMode
	CommercialUseAllowed                    *bool `json:"commercial_use_allowed,omitempty"`
	Pins                                    map[string]string
	Required                                []string
}

var portableCatalog = func() (c struct {
	GPUs   map[string]map[string]int
	Models map[string]portableModel
}) {
	if err := json.Unmarshal(portableCatalogJSON, &c); err != nil {
		panic(err)
	}
	return
}()

type portableFile struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type portableProfile struct {
	Image       string                  `json:"image"`
	Files       map[string]portableFile `json:"files"`
	PipelineURL string                  `json:"pipeline_url,omitempty"`
}

func validPipelineURL(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery &&
		u.Fragment == "" && (u.Port() == "" || u.Port() == "443") && u.RawPath == "" && !strings.ContainsAny(raw, "\\#") &&
		(u.Path == "" || path.Clean(u.Path) == u.Path) && !strings.HasSuffix(raw, "/")
}

func (p portableProfile) recipe(engine string) (string, int64, map[string]string) {
	m, ok := portableCatalog.Models[engine]
	if !ok || len(p.Files) == 0 || len(p.Files) > 256 || m.FileCount > 0 && len(p.Files) != m.FileCount {
		return "", 0, nil
	}
	weights := make(map[string]string, len(p.Files))
	seen := make(map[string]bool, len(p.Files))
	var size int64
	for name, file := range p.Files {
		key := strings.ToLower(name)
		if seen[key] || !domain.PortableWeightPath(name) || !checkpointHash.MatchString(file.SHA256) || file.Size <= 0 || file.Size > 200<<30-size {
			return "", 0, nil
		}
		weights[name], size = file.SHA256, size+file.Size
		seen[key] = true
	}
	for name := range seen {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if seen[parent] {
				return "", 0, nil
			}
		}
	}
	for name, digest := range m.Pins {
		if weights[name] != digest {
			return "", 0, nil
		}
	}
	for _, name := range m.Required {
		if weights[name] == "" {
			return "", 0, nil
		}
	}
	digest, _ := domain.ContentDigest([]any{engine, m.Commit, p.Files})
	return digest, size, weights
}

// The operator supplies the exact CPU-staged files and the reviewed worker image.
// These entries are never accepted from a plan, customer request or mounted volume.
func WithPortableProfiles(path string) (Option, error) {
	profiles := map[string]portableProfile{}
	if path != "" {
		if !filepath.IsAbs(path) {
			return nil, domain.ErrInvalidConfig
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
			return nil, domain.ErrInvalidConfig
		}
		raw, err := os.ReadFile(path)
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.DisallowUnknownFields()
		if err != nil || !json.Valid(raw) || decoder.Decode(&profiles) != nil || profiles == nil {
			return nil, domain.ErrInvalidConfig
		}
		for engine, profile := range profiles {
			needsCPU := portableCatalog.Models[engine].Pipeline
			if digest, _, _ := profile.recipe(engine); digest == "" || !imagePin.MatchString(profile.Image) ||
				(needsCPU && !validPipelineURL(profile.PipelineURL)) || (!needsCPU && profile.PipelineURL != "") {
				return nil, fmt.Errorf("%w: invalid portable profile", domain.ErrInvalidConfig)
			}
		}
	}
	return func(s *Service) { s.portable = profiles }, nil
}

func portableBlueprint(engine string, weights map[string]string) domain.WorkloadBlueprint {
	m := portableCatalog.Models[engine]
	if m.Version == "" {
		m.Version, m.Modality, m.Plugin = "1.0.0", domain.ModalityImage, "managed-image"
	}
	inputs := map[string]string{}
	for _, name := range strings.Fields(m.Inputs) {
		inputs[name] = "json"
	}
	commercial := m.Access != domain.AccessWhitelistOnly
	if m.CommercialUseAllowed != nil {
		commercial = *m.CommercialUseAllowed
	}
	return domain.WorkloadBlueprint{Name: engine, Version: m.Version, EntryPoint: engine,
		Modality: m.Modality, PluginID: m.Plugin, Inputs: inputs, Weights: weights,
		Outputs: map[string]string{m.Result: "application/json"}, MinVRAMMiB: m.VRAM,
		Requires: []string{"https", "private-inference", "image-runtime"}, Policy: domain.PublicationPolicy{
			ModelID: m.Model, Endpoint: m.Endpoint, AccessMode: m.Access, CommercialUseAllowed: &commercial, TimeoutSec: m.Timeout,
		}}
}

func (s *Service) workerImage(engine string) string {
	if p, ok := s.portable[engine]; ok {
		return p.Image
	}
	return s.images[engine]
}

func (s *Service) checkPortable(b domain.WorkloadBuild) error {
	engine := b.Runtime.Engine
	model, ok := portableCatalog.Models[engine]
	if !ok {
		return nil
	}
	profile := s.portable[engine]
	_, _, weights := profile.recipe(engine)
	if len(weights) == 0 || !b.Target.Durable() || b.Target.Prepared.ImageRuntime == "" ||
		b.Target.PipelineURL != profile.PipelineURL || (model.Pipeline && !validPipelineURL(profile.PipelineURL)) ||
		!reflect.DeepEqual(b.Blueprint, portableBlueprint(engine, weights)) {
		return domain.ErrInvalidConfig
	}
	return nil
}

func gpuTarget(t domain.DeploymentTarget, group, requested string) (domain.DeploymentTarget, error) {
	if requested != "" {
		t.GPU = requested
	}
	t.VRAMMiB = portableCatalog.GPUs[group][t.GPU]
	if t.VRAMMiB == 0 {
		return t, fmt.Errorf("%w: unsupported GPU", domain.ErrUnsupportedAction)
	}
	return t, nil
}

func verifiedGPU(actual, expected domain.DeploymentTarget, min int) bool {
	return actual.VRAMMiB == expected.VRAMMiB && actual.VRAMMiB >= min &&
		slices.Equal(actual.Capabilities, expected.Capabilities)
}

func requiredVRAM(b domain.WorkloadBuild) int {
	return max(b.Blueprint.MinVRAMMiB, portableCatalog.Models[b.Runtime.Engine].VRAM)
}

var podGPUIDs = map[string]string{
	"RTX4090": "NVIDIA GeForce RTX 4090", "L40S": "NVIDIA L40S",
	"H100": "NVIDIA H100 80GB HBM3", "RTX-PRO-6000": "NVIDIA RTX PRO 6000 Blackwell Server Edition",
}
