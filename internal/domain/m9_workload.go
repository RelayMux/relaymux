package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type ComputeMode string

const (
	Serverless ComputeMode = "serverless"
	Dedicated  ComputeMode = "dedicated"
)

// Runtime pins the reusable execution environment, independent of storage paths or platform images.
type Runtime struct {
	Engine       string
	Version      string
	Dependencies map[string]string
	Nodes        map[string]string
}

type PublicationPolicy struct {
	ModelID              string     `json:"model_id"`
	Endpoint             string     `json:"endpoint_protocol"`
	AccessMode           AccessMode `json:"access_mode"`
	CommercialUseAllowed *bool      `json:"commercial_use_allowed"`
	TimeoutSec           int        `json:"timeout_sec"`
}

type WorkloadBlueprint struct {
	Name, Version, EntryPoint string
	Modality                  Modality
	PluginID                  string
	Workflow                  map[string]any
	Inputs, Outputs           map[string]string
	Weights                   map[string]string
	MinVRAMMiB                int
	Requires                  []string
	Policy                    PublicationPolicy
}

// PreparedAssets binds operator-verified, immutable files to a platform build.
// The verification timestamp is intentionally excluded from revision identity.
type PreparedAssets struct {
	Account      string `json:"account,omitempty"`
	Version      int    `json:"version,omitempty"`
	ImageRuntime string `json:"image_runtime,omitempty"`
	Manifest     string `json:"manifest,omitempty"`
	Engine       string `json:"engine"`
	Volume       string `json:"volume"`
	Archive      string `json:"archive"`
	WeightBytes  int64  `json:"weight_bytes"`
}

type DeploymentTarget struct {
	DeliveryRoot              string          `json:"delivery_root,omitempty"`
	Prepared                  *PreparedAssets `json:"prepared,omitempty"`
	AdapterDigest             string          `json:"adapter_digest,omitempty"`
	Image                     string          `json:"image,omitempty"`
	Driver                    ComputeDriverType
	ConnectionID, Region, GPU string
	Mode                      ComputeMode
	VRAMMiB                   int
	Capabilities              []string
}

// DeploymentConfig is a closed input contract. Commands, images, mounts,
// environment variables and arbitrary Docker flags are not operator options.
type DeploymentConfig struct {
	SnapshotMode string `json:"snapshot_mode,omitempty"`
	FlashBoot    string `json:"flashboot,omitempty"`
	Concurrency  int    `json:"concurrency"`
	MinWorkers   int    `json:"min_workers"`
	MaxWorkers   int    `json:"max_workers"`
	IdleSeconds  int    `json:"idle_seconds"`
	Snapshot     bool   `json:"snapshot"`
}

func decodeDeploymentConfig(raw string) (DeploymentConfig, error) {
	var c DeploymentConfig
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !json.Valid([]byte(raw)) || !strings.HasPrefix(strings.TrimSpace(raw), "{") || decoder.Decode(&c) != nil {
		return c, fmt.Errorf("%w: invalid build configuration", ErrInvalidConfig)
	}
	if c.Snapshot && c.SnapshotMode != "" || c.SnapshotMode != "" && c.SnapshotMode != "off" && c.SnapshotMode != "cpu" && c.SnapshotMode != "gpu" ||
		c.FlashBoot != "" && c.FlashBoot != "OFF" && c.FlashBoot != "FLASHBOOT" || c.FlashBoot != "" && (c.SnapshotMode != "" || c.Snapshot) {
		return c, ErrInvalidConfig
	}
	if c.Concurrency < 0 || c.MinWorkers < 0 || c.MaxWorkers < c.MinWorkers || c.IdleSeconds < 0 {
		return c, fmt.Errorf("%w: invalid capacity", ErrInvalidConfig)
	}
	return c, nil
}

type WorkloadBuild struct {
	Runtime   Runtime
	Blueprint WorkloadBlueprint
	Target    DeploymentTarget
	Artifact  ComputeArtifact
}

type ResourceLease struct {
	ID, ConnectionID, RemoteID, VolumeID, State, PendingAction string
	Target                                                     DeploymentTarget
	CostMicro                                                  int64
}

func ContentDigest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

var computeName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var digestHex = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (d ComputeDriverType) Valid() bool { return len(d) <= 64 && computeName.MatchString(string(d)) }

func (t DeploymentTarget) Validate() error {
	if p := t.Prepared; p != nil && (!computeName.MatchString(p.Engine) || !computeName.MatchString(p.Volume) || !p.validRuntime(t) || p.WeightBytes <= 0 || t.Image == "") {
		return fmt.Errorf("%w: invalid prepared assets", ErrInvalidConfig)
	}
	if !t.Driver.Valid() || !computeName.MatchString(t.ConnectionID) || !computeName.MatchString(t.Region) || !computeName.MatchString(t.GPU) || t.VRAMMiB <= 0 || (t.Mode != Dedicated && t.Mode != Serverless) {
		return fmt.Errorf("%w: invalid deployment target", ErrInvalidConfig)
	}
	return nil
}

// Validate checks the logical contract. The registered driver must independently
// verify actual platform capabilities before any mutating operation.
func (b WorkloadBuild) Validate() error {
	w, r, t, a := b.Blueprint, b.Runtime, b.Target, b.Artifact
	if err := t.Validate(); err != nil {
		return err
	}
	if t.Prepared != nil && t.Prepared.Engine != r.Engine {
		return fmt.Errorf("%w: prepared engine mismatch", ErrInvalidConfig)
	}
	if !computeName.MatchString(w.Name) || !computeName.MatchString(w.Version) || !computeName.MatchString(w.EntryPoint) ||
		!computeName.MatchString(r.Engine) || !computeName.MatchString(r.Version) || len(w.Inputs) == 0 || len(w.Outputs) == 0 ||
		w.MinVRAMMiB <= 0 || w.Policy.ModelID == "" || !strings.HasPrefix(w.Policy.Endpoint, "/v1/") ||
		strings.ContainsAny(w.Policy.Endpoint, "?#") || strings.Contains(w.Policy.Endpoint, "..") || w.Policy.TimeoutSec <= 0 || w.Policy.TimeoutSec > 86400 {
		return fmt.Errorf("%w: incomplete workload", ErrInvalidConfig)
	}
	if w.Policy.AccessMode != AccessPublic && w.Policy.AccessMode != AccessWhitelistOnly {
		return fmt.Errorf("%w: explicit access mode required", ErrInvalidConfig)
	}
	if w.Policy.CommercialUseAllowed == nil {
		return fmt.Errorf("%w: explicit commercial policy required", ErrInvalidConfig)
	}
	if !digestHex.MatchString(a.ArtifactSHA256) || !a.Enabled || a.Driver != t.Driver || a.Name != w.Name || a.Version != w.Version || a.Modality != w.Modality || a.ProtocolPluginID != w.PluginID {
		return fmt.Errorf("%w: artifact identity mismatch", ErrInvalidConfig)
	}
	if _, err := b.Config(); err != nil {
		return err
	}
	for name, sum := range w.Weights {
		if !computeName.MatchString(name) || !digestHex.MatchString(sum) {
			return fmt.Errorf("%w: invalid weight manifest", ErrInvalidConfig)
		}
	}
	if t.VRAMMiB < w.MinVRAMMiB {
		return fmt.Errorf("%w: insufficient GPU memory", ErrUnsupportedAction)
	}
	for _, feature := range w.Requires {
		if !slices.Contains(t.Capabilities, feature) {
			return fmt.Errorf("%w: missing %s", ErrUnsupportedAction, feature)
		}
	}
	return nil
}

func (b WorkloadBuild) Digests() (blueprint, runtime, build string, err error) {
	if err = b.Validate(); err != nil {
		return
	}
	if blueprint, err = ContentDigest(b.Blueprint); err != nil {
		return
	}
	if runtime, err = ContentDigest(b.Runtime); err != nil {
		return
	}
	build, err = ContentDigest([]any{blueprint, runtime, b.Target, b.Artifact.ArtifactSHA256, b.Artifact.RuntimeSpecJSON})
	return
}

// Queue, boot, inference and custody share a single persisted deadline.
const ExecutionSeconds = 1500

func (t DeploymentTarget) Durable() bool {
	return t.Prepared != nil && t.Prepared.Manifest != "" && t.DeliveryRoot != ""
}

func (b WorkloadBuild) Config() (DeploymentConfig, error) {
	c, err := decodeDeploymentConfig(b.Artifact.RuntimeSpecJSON)
	if err != nil {
		return c, err
	}
	t := b.Target
	if c.SnapshotMode != "" && (!t.Supports("memory-snapshot") || t.Mode != Serverless) || c.FlashBoot != "" && (!t.Supports("flashboot") || t.Mode != Serverless) {
		return c, ErrInvalidConfig
	}
	if t.Durable() && (c.Concurrency != 1 || c.MinWorkers != 0 || c.MaxWorkers != 1 || c.IdleSeconds < 2 || c.IdleSeconds > 1800 || c.Snapshot ||
		(t.Supports("memory-snapshot") && c.SnapshotMode == "") || (t.Supports("flashboot") && t.Mode == Serverless && c.FlashBoot == "")) {
		return c, ErrInvalidConfig
	}
	return c, nil
}

func (p PreparedAssets) validRuntime(t DeploymentTarget) bool {
	if p.Version == 0 {
		return p.Manifest == "" && p.ImageRuntime == "" && digestHex.MatchString(p.Archive)
	}
	if p.Version != 2 || !digestHex.MatchString(p.Manifest) {
		return false
	}
	if p.ImageRuntime != "" {
		return t.Supports("image-runtime") && p.Archive == "" && digestHex.MatchString(p.ImageRuntime)
	}
	return digestHex.MatchString(p.Archive)
}

func (t DeploymentTarget) Supports(capability string) bool {
	return slices.Contains(t.Capabilities, capability)
}
