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
		return "rm-" + sourceHash([]byte(dep.ID))[:24]
	}
	return dep.AppName
}

func (m *ModalDriver) Target(mode domain.ComputeMode, region string) (domain.DeploymentTarget, error) {
	if mode != domain.Serverless || region != "" && region != "auto" {
		return domain.DeploymentTarget{}, domain.ErrUnsupportedAction
	}
	return domain.DeploymentTarget{AdapterDigest: sourceHash(portableModal), Mode: mode, Region: "auto", GPU: "L4", VRAMMiB: 24576, Capabilities: []string{"https", "private-inference", "sse", "memory-snapshot", "image-runtime"}}, nil
}

func (m *ModalDriver) Preflight(ctx context.Context, dc DriverContext, b domain.WorkloadBuild) error {
	t := b.Target
	if !t.Durable() || !t.Supports("memory-snapshot") || t.AdapterDigest != sourceHash(portableModal) || t.Mode != domain.Serverless || t.GPU != "L4" || t.Region != "auto" || !imagePin.MatchString(t.Image) {
		return domain.ErrUnsupportedAction
	}
	if t.Prepared.ImageRuntime != "" && b.Runtime.Engine != "comfyui" {
		return domain.ErrUnsupportedAction
	}
	cred, err := parseModalCreds(dc.Connection.CredentialJSON)
	if err != nil || t.Prepared.Account != accountDigest(dc.Connection.ID, cred.TokenID) {
		return domain.ErrInvalidConfig
	}
	if strings.TrimSpace(m.cfg.ExpectedRunnerSHA256) == "" {
		return fmt.Errorf("%w: pin the verified runner SHA256", domain.ErrInvalidConfig)
	}
	if _, err := os.Stat(m.cfg.RunnerPath); err != nil {
		return domain.ErrUnsupportedAction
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
	if p.ImageRuntime != "" {
		if p.Engine != "comfyui" {
			return modalBundle{}, domain.ErrUnsupportedAction
		}
		env["RM_IMAGE_RUNTIME"] = p.ImageRuntime
	} else {
		env["RM_ARCHIVE"] = p.Archive
	}
	return modalBundle{source: portableModal, spec: modalArtifactRuntimeSpec{ArtifactFile: "relaymux_asgi.py", DeployEnv: env}}, nil
}

func sourceHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
