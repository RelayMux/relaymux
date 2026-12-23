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
	PipelineURL               string          `json:"pipeline_url,omitempty"`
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

func PortableWeightPath(name string) bool {
	if len(name) > 240 {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if !computeName.MatchString(part) || strings.HasSuffix(part, ".") {
			return false
		}
		switch strings.ToUpper(strings.SplitN(part, ".", 2)[0]) {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return false
		}
	}
	return true
}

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
		validName := computeName.MatchString(name)
		if (w.PluginID == "managed-image" || w.PluginID == "ace-step-music" || w.PluginID == "managed-music" || w.PluginID == "managed-video") && t.Supports("image-runtime") {
			validName = PortableWeightPath(name)
		}
		if !validName || !digestHex.MatchString(sum) {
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

const PortableMediaLimit = 128 << 20

// PortableMedia describes the private binary object for one persisted execution.
// The storage key is derived from execution identity and never comes from a result.
type PortableMedia struct {
	Format      string                   `json:"format"`
	Duration    float64                  `json:"duration_seconds"`
	DurationMS  int64                    `json:"duration_ms,omitempty"`
	Size        int64                    `json:"size_bytes"`
	SHA256      string                   `json:"sha256"`
	Width       int                      `json:"width,omitempty"`
	Height      int                      `json:"height,omitempty"`
	Mode        string                   `json:"mode,omitempty"`
	Metadata    *PortableMediaDisclosure `json:"metadata,omitempty"`
	ABCScore    string                   `json:"abc_score,omitempty"`
	ScoreStatus string                   `json:"score_status,omitempty"`
	COT         string                   `json:"cot,omitempty"`
	SampleRate  int                      `json:"sample_rate,omitempty"`
	Channels    int                      `json:"channels,omitempty"`
	SeedUsed    *int64                   `json:"seed_used,omitempty"`
}

type PortableMediaDisclosure struct {
	Name          string     `json:"model_name"`
	Repository    string     `json:"upstream_repo"`
	License       string     `json:"license"`
	Generated     bool       `json:"ai_generated"`
	Disclosure    string     `json:"ai_generated_disclosure"`
	VAE           string     `json:"vae_repo,omitempty"`
	Access        AccessMode `json:"access_mode,omitempty"`
	CommercialUse *bool      `json:"commercial_use_allowed,omitempty"`
}

func (m PortableMedia) ContentType(plugin string) (string, error) {
	if m.Size <= 0 || m.Size > PortableMediaLimit || !digestHex.MatchString(m.SHA256) || !(m.Duration > 0 && m.Duration <= 500) {
		return "", ErrInvalidConfig
	}
	if m.DurationMS < 0 || m.DurationMS > 500_000 {
		return "", ErrInvalidConfig
	}
	isYuE := m.Metadata != nil && m.Metadata.isYuE2()
	if m.ScoreStatus != "" {
		if !isYuE {
			return "", ErrInvalidConfig
		}
		switch m.ScoreStatus {
		case "ready", "truncated":
			if m.ABCScore == "" {
				return "", ErrInvalidConfig
			}
		case "disabled", "missing", "invalid":
			if m.ABCScore != "" {
				return "", ErrInvalidConfig
			}
		default:
			return "", ErrInvalidConfig
		}
	}
	if m.ABCScore != "" && (!isYuE || len(m.ABCScore) > 32000 || strings.ContainsRune(m.ABCScore, 0)) {
		return "", ErrInvalidConfig
	}
	if m.COT != "" {
		if !isYuE || (m.COT != "full" && m.COT != "melody" && m.COT != "off") {
			return "", ErrInvalidConfig
		}
	}
	if plugin == "managed-video" {
		if m.SampleRate != 0 || m.Channels != 0 || m.SeedUsed != nil {
			return "", ErrInvalidConfig
		}
		if m.Format == "mp4" && m.Width > 0 && m.Width <= 2560 && m.Height > 0 && m.Height <= 2560 && m.Duration <= 65 &&
			(m.Mode == "turbo" || m.Mode == "base" || m.Mode == "lite" || m.Mode == "highspeed" || m.Mode == "pro") && m.Metadata == nil {
			return "video/mp4", nil
		}
		return "", ErrInvalidConfig
	}
	if m.SampleRate != 0 && (m.SampleRate < 8000 || m.SampleRate > 192000) {
		return "", ErrInvalidConfig
	}
	if m.Channels != 0 && (m.Channels < 1 || m.Channels > 8) {
		return "", ErrInvalidConfig
	}
	if m.SeedUsed != nil && *m.SeedUsed < 0 {
		return "", ErrInvalidConfig
	}
	if plugin == "managed-music" {
		d := m.Metadata
		if d == nil || !d.Generated || (!d.isMiniMaxMusic() && !d.isYuE2()) {
			return "", ErrInvalidConfig
		}
	} else if plugin != "ace-step-music" || m.Metadata != nil {
		return "", ErrInvalidConfig
	}
	if mime, ok := map[string]string{"mp3": "audio/mpeg", "wav": "audio/wav", "flac": "audio/flac"}[m.Format]; ok {
		return mime, nil
	}
	return "", ErrInvalidConfig
}

func (m PortableMedia) MatchesMusicModel(model string) bool {
	return m.Metadata != nil && ((model == "yue2" && m.Metadata.isYuE2()) ||
		(model == "minimax-music-3" && m.Metadata.isMiniMaxMusic()))
}

func (d PortableMediaDisclosure) isMiniMaxMusic() bool {
	return d.Name == "MiniMax-Music3" && d.Repository == "MiniMaxAI/MiniMax-Music3" && d.VAE == "" && d.Access == "" && d.CommercialUse == nil &&
		d.License == "MiniMax-Music3 Community License (free commercial use <= $20M annual revenue)" &&
		d.Disclosure == "AI-generated audio created with MiniMax-Music3 (MiniMaxAI/MiniMax-Music3)"
}

func (d PortableMediaDisclosure) isYuE2() bool {
	return d.Name == "YuE2-3B" && d.Repository == "m-a-p/YuE2-3B" && d.VAE == "m-a-p/YuE2-Vae" &&
		d.Generated && d.CommercialUse != nil && *d.CommercialUse &&
		(d.Access == AccessPublic || d.Access == AccessWhitelistOnly) &&
		d.License != "" && strings.Contains(d.Disclosure, "YuE2-3B")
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
