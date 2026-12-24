package compute

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed adapters/modal_app.py
var modalSource []byte

//go:embed workloads/activation.py
var activationSource []byte

// Deploy exactly the hashed source on both Windows and Linux.
var portableModal = bytes.ReplaceAll(bytes.Join([][]byte{modalSource, activationSource}, []byte("\n")), []byte("\r\n"), []byte("\n"))

// A display name is not evidence of ownership. Reconciliation and stop must use
// the same revision-specific name as deploy. Keep legacy Modal names unchanged.
func modalRemoteName(dep domain.ComputeDeployment) string {
	if strings.HasPrefix(dep.ArtifactID, "build-") {
		if dep.ResourceNamespace != "" {
			return dep.ResourceNamespace + "-" + sourceHash([]byte(dep.ID))[:20]
		}
		return "rm-" + sourceHash([]byte(dep.ID))[:24]
	}
	return dep.AppName
}

func (m *ModalDriver) Target(mode domain.ComputeMode, region string) (domain.DeploymentTarget, error) {
	return m.TargetGPU(mode, region, "L4")
}

func (m *ModalDriver) TargetGPU(mode domain.ComputeMode, region, gpu string) (domain.DeploymentTarget, error) {
	if mode != domain.Serverless || region != "" && region != "auto" {
		return domain.DeploymentTarget{}, domain.ErrUnsupportedAction
	}
	return gpuTarget(domain.DeploymentTarget{AdapterDigest: sourceHash(portableModal), Mode: mode, Region: "auto", GPU: "L4", Capabilities: []string{"https", "private-inference", "sse", "memory-snapshot", "image-runtime"}}, "modal", gpu)
}

func (m *ModalDriver) Preflight(ctx context.Context, dc DriverContext, b domain.WorkloadBuild) error {
	t := b.Target
	expected, err := m.TargetGPU(t.Mode, t.Region, t.GPU)
	if err != nil || !t.Durable() || !verifiedGPU(t, expected, requiredVRAM(b)) || t.AdapterDigest != expected.AdapterDigest || t.Region != expected.Region || !imagePin.MatchString(t.Image) {
		return domain.ErrUnsupportedAction
	}
	if t.Prepared.ImageRuntime != "" && !modalBaked(b.Runtime.Engine) {
		return domain.ErrUnsupportedAction
	}
	cred, err := parseModalCreds(dc.Connection.CredentialJSON)
	if err != nil || t.Prepared.Account != accountDigest(dc.Connection.ID, cred.TokenID) {
		return domain.ErrInvalidConfig
	}
	if strings.TrimSpace(m.cfg.RunnerPath) != "" {
		if strings.TrimSpace(m.cfg.ExpectedRunnerSHA256) == "" {
			return fmt.Errorf("%w: pin the verified runner SHA256", domain.ErrInvalidConfig)
		}
		if _, err := os.Stat(m.cfg.RunnerPath); err != nil {
			return domain.ErrUnsupportedAction
		}
	} else {
		if expected := strings.ToLower(strings.TrimSpace(m.cfg.ExpectedRunnerSHA256)); expected != "" && EmbeddedModalRunnerSHA256() != expected {
			return fmt.Errorf("%w: modal runner sha256 verification failed", domain.ErrInvalidConfig)
		}
		if !m.runnerAvailable() {
			return domain.ErrUnsupportedAction
		}
	}
	_, err = m.verifyAssets(ctx, dc, t.Prepared)
	return err
}

func portableModalBundle(b domain.WorkloadBuild) (modalBundle, error) {
	if !b.Target.Durable() {
		return modalBundle{}, domain.ErrInvalidConfig
	}
	encoded, err := workerConfig(b)
	if err != nil {
		return modalBundle{}, err
	}
	env := map[string]string{"RM_IMAGE": b.Target.Image, "RM_PLAN": encoded}
	p := b.Target.Prepared
	env["RM_VOLUME"] = p.Volume
	env["RM_MANIFEST"] = p.Manifest
	env["RM_ENGINE"] = p.Engine
	if b.Target.GPU != "L4" {
		env["RM_GPU"] = b.Target.GPU
	}
	if p.ImageRuntime != "" {
		if !modalBaked(p.Engine) {
			return modalBundle{}, domain.ErrUnsupportedAction
		}
		env["RM_IMAGE_RUNTIME"] = p.ImageRuntime
	} else {
		env["RM_ARCHIVE"] = p.Archive
	}
	return modalBundle{source: portableModal, spec: modalArtifactRuntimeSpec{ArtifactFile: "relaymux_asgi.py", DeployEnv: env}}, nil
}

func modalBaked(engine string) bool {
	_, portable := portableCatalog.Models[engine]
	return engine == "comfyui" || portable
}

func sourceHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
