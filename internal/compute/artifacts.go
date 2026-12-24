package compute

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed artifacts/modal/catalog.json artifacts/modal/*/*.py
var embeddedArtifactsFS embed.FS

const modalRoot = "artifacts/modal/"

type modalArtifactRuntimeSpec struct {
	domain.PublicationPolicy
	ArtifactFile   string            `json:"artifact_file"`
	GPU            string            `json:"gpu"`
	Snapshot       bool              `json:"gpu_snapshot"`
	Scaledown      int               `json:"scaledown_window_sec"`
	PrewarmWeights bool              `json:"prewarm_weights"`
	DeployEnv      map[string]string `json:"deploy_env"`
}

type modalBundle struct {
	artifact domain.ComputeArtifact
	spec     modalArtifactRuntimeSpec
	source   []byte
}

var modalBundles = loadModalBundles()

func readEmbedded(name string) []byte {
	src, err := embeddedArtifactsFS.ReadFile(modalRoot + name)
	if err != nil {
		panic(err)
	}
	return bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
}

// Modal imports one module. Assemble numbered sections in lexical order, with
// the same digest on Windows and Unix. Only the embedded catalog selects files.
func assembleModalSource(filename string, modality domain.Modality) []byte {
	dir := strings.TrimSuffix(filename, ".py")
	entries, err := embeddedArtifactsFS.ReadDir(modalRoot + dir)
	if err != nil {
		panic(err)
	}
	var parts [][]byte
	for _, entry := range entries {
		parts = append(parts, readEmbedded(path.Join(dir, entry.Name())))
	}
	if modality == domain.ModalityImage {
		parts = append(parts, readEmbedded("shared/image_tasks.py"))
	}
	return bytes.Join(parts, []byte("\n\n"))
}

func loadModalBundles() []modalBundle {
	var catalog []struct {
		Slug, Name, Version, Plugin string
		ArtifactID                  string `json:"artifact_id"`
		Modality                    domain.Modality
		Runtime                     json.RawMessage
	}
	if err := json.Unmarshal(readEmbedded("catalog.json"), &catalog); err != nil {
		panic(err)
	}
	var bundles []modalBundle
	for _, entry := range catalog {
		var spec modalArtifactRuntimeSpec
		if err := json.Unmarshal(entry.Runtime, &spec); err != nil {
			panic(err)
		}
		if spec.DeployEnv == nil {
			spec.DeployEnv = map[string]string{}
		}
		spec.DeployEnv["RELAYMUX_GPU"] = spec.GPU
		spec.DeployEnv["RELAYMUX_GPU_SNAPSHOT"] = strconv.FormatBool(spec.Snapshot)
		spec.DeployEnv["RELAYMUX_SCALEDOWN_WINDOW"] = strconv.Itoa(spec.Scaledown)
		source := assembleModalSource(spec.ArtifactFile, entry.Modality)
		sum := sha256.Sum256(source)
		compact, err := json.Marshal(entry.Runtime)
		if err != nil {
			panic(err)
		}
		// Released ids are immutable; entries without an explicit id are the original M8 v1 releases.
		id := entry.ArtifactID
		if id == "" {
			id = "art-modal-" + entry.Slug + "-v1"
		}
		artifact := domain.ComputeArtifact{
			ID: id, Name: entry.Name, Version: entry.Version,
			Driver: domain.ComputeDriverModal, Modality: entry.Modality, ProtocolPluginID: entry.Plugin,
			ArtifactSHA256: hex.EncodeToString(sum[:]), RuntimeSpecJSON: string(compact), Enabled: true,
		}
		bundles = append(bundles, modalBundle{artifact, spec, source})
	}
	return bundles
}

// ModalArtifactDigests is the build-time execution allowlist baked into the Compute image.
func ModalArtifactDigests() map[string]string {
	pins := map[string]string{"relaymux_asgi.py": sourceHash(portableModal)}
	for _, b := range modalBundles {
		pins[b.spec.ArtifactFile] = b.artifact.ArtifactSHA256
	}
	return pins
}

func BuiltinArtifacts() []domain.ComputeArtifact {
	items := make([]domain.ComputeArtifact, 0, len(modalBundles))
	for _, bundle := range modalBundles {
		items = append(items, bundle.artifact)
	}
	return items
}

// A stored row must match the release, including the profile. Several tiers
// deliberately share a source digest but differ in deployment environment.
func trustedModalBundle(a domain.ComputeArtifact) (modalBundle, error) {
	for _, b := range modalBundles {
		ref := b.artifact
		if a.ID == ref.ID && a.Version == ref.Version && a.Driver == ref.Driver &&
			a.Modality == ref.Modality && a.ProtocolPluginID == ref.ProtocolPluginID &&
			a.RuntimeSpecJSON == ref.RuntimeSpecJSON && a.ArtifactSHA256 == ref.ArtifactSHA256 && a.Enabled {
			return b, nil
		}
	}
	return modalBundle{}, fmt.Errorf("%w: unrecognized or modified Modal artifact %q", domain.ErrInvalidConfig, a.ID)
}

// Only exact release-pinned legacy artifacts may bypass the portable build manifest.
func legacyPolicy(a domain.ComputeArtifact) (domain.PublicationPolicy, error) {
	if a.Driver == domain.ComputeDriverFake && strings.HasPrefix(a.ID, "art-fake-") {
		return domain.PublicationPolicy{}, nil
	}
	b, err := trustedModalBundle(a)
	return b.spec.PublicationPolicy, err
}
