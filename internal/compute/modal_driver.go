package compute

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// Allow for a one-hour weight merge plus image preparation and deployment.
// Leave additional time on the deployment lease for saving the final outcome.
const modalDeployTimeout = 95 * time.Minute

//go:embed adapters/relaymux_modal_runner.py
var embeddedModalRunnerRaw []byte

var embeddedModalRunner = bytes.ReplaceAll(embeddedModalRunnerRaw, []byte("\r\n"), []byte("\n"))

// EmbeddedModalRunnerSHA256 returns the LF-normalized SHA-256 of the built-in Modal runner.
func EmbeddedModalRunnerSHA256() string { return sourceHash(embeddedModalRunner) }

// ModalDriverConfig configures the optional versioned Modal CLI Runner subprocess boundary.
type ModalDriverConfig struct {
	PythonBin            string
	RunnerPath           string
	ModalBin             string
	ExpectedRunnerSHA256 string
	CommandTimeout       time.Duration
	ProxyProbeHost       string
	ProxyProbePort       int
	EgressIPProbeURL     string
}

type modalCredPayload struct {
	TokenID        string `json:"token_id"`
	TokenSecret    string `json:"token_secret"`
	HFToken        string `json:"hf_token,omitempty"`
	RegistrySecret string `json:"registry_secret,omitempty"`
}

type runnerResponse struct {
	Uncertain        bool   `json:"uncertain"`
	OK               bool   `json:"ok"`
	RunnerVersion    string `json:"runner_version"`
	AppCount         int    `json:"app_count"`
	VolumeVerified   bool   `json:"volume_verified"`
	RegistryVerified bool   `json:"registry_verified"`
	State            string `json:"state"`
	RemoteAppID      string `json:"remote_app_id"`
	BaseURL          string `json:"base_url"`
	InferenceBearer  string `json:"inference_bearer"`
	Stopped          bool   `json:"stopped"`
	EgressIP         string `json:"egress_ip"`
	EgressIPError    string `json:"egress_ip_error"`
	HostIsolation    string `json:"host_isolation"`
	Logs             string `json:"logs"`
	Error            string `json:"error"`
}

// ModalDriver executes allowlisted Modal deployment operations through the versioned Runner.
type ModalDriver struct {
	cfg ModalDriverConfig
}

func NewModalDriver(cfg ModalDriverConfig) *ModalDriver {
	if strings.TrimSpace(cfg.PythonBin) == "" {
		if p, err := exec.LookPath("python3"); err == nil {
			cfg.PythonBin = p
		} else {
			cfg.PythonBin = "python"
		}
	}
	return &ModalDriver{cfg: cfg}
}

func (m *ModalDriver) Type() domain.ComputeDriverType { return domain.ComputeDriverModal }

func (m *ModalDriver) Capabilities() domain.ComputeCapabilities {
	return domain.ComputeCapabilities{
		Driver:                domain.ComputeDriverModal,
		VerifyConnection:      true,
		Deploy:                true,
		Observe:               true,
		HealthCheck:           true,
		Stop:                  true,
		SupportsRollingUpdate: false,
		RequiresRunner:        true,
		RunnerAvailable:       m.runnerAvailable(),
	}
}

func (m *ModalDriver) runnerAvailable() bool {
	if path := strings.TrimSpace(m.cfg.RunnerPath); path != "" {
		info, err := os.Stat(path)
		return err == nil && !info.IsDir()
	}
	if len(embeddedModalRunner) == 0 {
		return false
	}
	_, err := exec.LookPath(m.cfg.PythonBin)
	return err == nil
}

func (m *ModalDriver) prepareRunner() (string, func(), error) {
	expected := strings.ToLower(strings.TrimSpace(m.cfg.ExpectedRunnerSHA256))
	if path := strings.TrimSpace(m.cfg.RunnerPath); path != "" {
		if expected != "" {
			rawScript, err := os.ReadFile(path)
			if err != nil {
				return "", nil, fmt.Errorf("read modal runner: %w", err)
			}
			sum := sha256.Sum256(rawScript)
			if hex.EncodeToString(sum[:]) != expected {
				return "", nil, fmt.Errorf("%w: modal runner sha256 verification failed", domain.ErrInvalidConfig)
			}
		}
		runnerAbs, err := filepath.Abs(path)
		if err != nil {
			return "", nil, err
		}
		return runnerAbs, func() {}, nil
	}
	if expected != "" && EmbeddedModalRunnerSHA256() != expected {
		return "", nil, fmt.Errorf("%w: modal runner sha256 verification failed", domain.ErrInvalidConfig)
	}
	dir, err := os.MkdirTemp("", "py_*")
	if err != nil {
		return "", nil, err
	}
	scriptPath := filepath.Join(dir, "runner.py")
	if err := os.WriteFile(scriptPath, embeddedModalRunner, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", nil, err
	}
	return scriptPath, func() { _ = os.RemoveAll(dir) }, nil
}

func (m *ModalDriver) VerifyConnection(ctx context.Context, dctx DriverContext) (VerifyResult, error) {
	return m.verifyAssets(ctx, dctx, nil)
}

func (m *ModalDriver) verifyAssets(ctx context.Context, dctx DriverContext, p *domain.PreparedAssets) (VerifyResult, error) {
	creds, err := parseModalCreds(dctx.Connection.CredentialJSON)
	if err != nil {
		return VerifyResult{}, err
	}
	req := m.baseRequest("verify_connection", creds, dctx)
	if creds.RegistrySecret != "" {
		req["registry_secret"] = creds.RegistrySecret
	}
	if p != nil {
		req["prepared_volume"] = p.Volume
	}
	resp, err := m.invokeRunner(ctx, req, dctx.Secrets, false)
	if err != nil {
		return VerifyResult{Logs: resp.Logs}, err
	}
	if p != nil && !resp.VolumeVerified {
		return VerifyResult{}, fmt.Errorf("%w: prepared volume not verified by runner", domain.ErrInvalidConfig)
	}
	if creds.RegistrySecret != "" && !resp.RegistryVerified {
		return VerifyResult{}, fmt.Errorf("%w: private registry was not verified by runner", domain.ErrInvalidConfig)
	}
	return VerifyResult{
		Summary:  fmt.Sprintf("Modal connection verified (%d apps visible)", resp.AppCount),
		Details:  map[string]any{"app_count": resp.AppCount, "runner_version": resp.RunnerVersion, "host_isolation": resp.HostIsolation, "egress_ip_error": resp.EgressIPError},
		Logs:     resp.Logs,
		EgressIP: resp.EgressIP,
	}, nil
}

func (m *ModalDriver) Deploy(ctx context.Context, dctx DriverContext, spec DeploySpec) (DeployResult, error) {
	creds, err := parseModalCreds(dctx.Connection.CredentialJSON)
	if err != nil {
		return DeployResult{}, err
	}
	var bundle modalBundle
	if spec.Build != nil {
		// A new revision must not replace a same-named app from outside this gateway.
		obs, e := m.Observe(ctx, dctx, spec.Deployment)
		if e != nil {
			return DeployResult{}, e
		}
		if obs.State != RemoteStateNotFound {
			return DeployResult{}, fmt.Errorf("%w: remote application name is occupied", domain.ErrConflict)
		}
		bundle, err = portableModalBundle(*spec.Build)
	} else {
		bundle, err = trustedModalBundle(spec.Artifact)
	}
	if err != nil {
		return DeployResult{}, err
	}
	rtSpec := bundle.spec
	if spec.Build != nil {
		creds.HFToken = ""
		if creds.RegistrySecret != "" {
			rtSpec.DeployEnv["RM_PULL_SECRET"] = creds.RegistrySecret
		}
	}
	req := m.baseRequest("deploy", creds, dctx)
	names := modalResourceNames(spec.Deployment)
	req["app_name"] = names.App
	req["namespace"] = spec.Deployment.ResourceNamespace
	req["secret_name"] = names.Secret
	req["volume_name"] = names.Volume
	req["flashvsr_app_name"] = names.FlashVSR
	req["proxy_token_name"] = names.ProxyToken
	dir, err := os.MkdirTemp("", "py_*")
	if err != nil {
		return DeployResult{}, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, rtSpec.ArtifactFile), bundle.source, 0600); err != nil {
		return DeployResult{}, err
	}
	req["artifact_dir"] = dir
	req["artifact_file"] = rtSpec.ArtifactFile
	req["expected_sha256"] = sourceHash(bundle.source)
	req["prewarm_weights"] = rtSpec.PrewarmWeights
	if len(rtSpec.DeployEnv) > 0 {
		req["deploy_env"] = rtSpec.DeployEnv
	}
	if strings.TrimSpace(spec.Deployment.InferenceSecret) != "" {
		req["inference_bearer"] = spec.Deployment.InferenceSecret
	}

	resp, err := m.invokeRunner(ctx, req, dctx.Secrets, true)
	if err != nil {
		return DeployResult{RemoteAppID: resp.RemoteAppID, Logs: resp.Logs}, err
	}
	return DeployResult{
		RemoteAppID:     resp.RemoteAppID,
		BaseURL:         resp.BaseURL,
		InferenceSecret: resp.InferenceBearer,
		Logs:            resp.Logs,
	}, nil
}

func (m *ModalDriver) Observe(ctx context.Context, dctx DriverContext, dep domain.ComputeDeployment) (ObserveResult, error) {
	creds, err := parseModalCreds(dctx.Connection.CredentialJSON)
	if err != nil {
		return ObserveResult{State: RemoteStateUnknown}, err
	}
	req := m.baseRequest("inspect", creds, dctx)
	req["app_name"] = modalRemoteName(dep)
	resp, err := m.invokeRunner(ctx, req, dctx.Secrets, false)
	if err != nil {
		return ObserveResult{State: RemoteStateUnknown, Logs: resp.Logs}, err
	}
	state := RemoteState(strings.ToLower(strings.TrimSpace(resp.State)))
	switch state {
	case RemoteStateRunning, RemoteStateStopped, RemoteStateNotFound:
	default:
		state = RemoteStateUnknown
	}
	return ObserveResult{
		State:       state,
		RemoteAppID: resp.RemoteAppID,
		BaseURL:     dep.BaseURL,
		Logs:        resp.Logs,
	}, nil
}

func (m *ModalDriver) Stop(ctx context.Context, dctx DriverContext, dep domain.ComputeDeployment) (StopResult, error) {
	creds, err := parseModalCreds(dctx.Connection.CredentialJSON)
	if err != nil {
		return StopResult{}, err
	}
	req := m.baseRequest("stop", creds, dctx)
	req["app_name"] = modalRemoteName(dep)
	resp, err := m.invokeRunner(ctx, req, dctx.Secrets, true)
	if err != nil {
		return StopResult{Logs: resp.Logs}, err
	}
	return StopResult{Stopped: resp.Stopped, Logs: resp.Logs}, nil
}

func (m *ModalDriver) baseRequest(action string, creds modalCredPayload, dctx DriverContext) map[string]any {
	req := map[string]any{
		"action":             action,
		"modal_bin":          m.cfg.ModalBin,
		"modal_token_id":     creds.TokenID,
		"modal_token_secret": creds.TokenSecret,
		"hf_token":           creds.HFToken,
		"egress_mode":        string(dctx.Connection.EgressMode),
		"proxy_url":          dctx.ProxyURL,
		"synthetic_hostname": dctx.Connection.SyntheticHostname,
	}
	if strings.TrimSpace(m.cfg.EgressIPProbeURL) != "" {
		req["egress_ip_probe_url"] = m.cfg.EgressIPProbeURL
	}
	if strings.TrimSpace(m.cfg.ProxyProbeHost) != "" {
		req["proxy_probe_host"] = m.cfg.ProxyProbeHost
	}
	if m.cfg.ProxyProbePort > 0 {
		req["proxy_probe_port"] = m.cfg.ProxyProbePort
	}
	return req
}

func (m *ModalDriver) invokeRunner(ctx context.Context, payload map[string]any, secrets []string, mutating bool) (runnerResponse, error) {
	if !m.runnerAvailable() {
		return runnerResponse{}, fmt.Errorf("%w: modal runner script not configured or missing", domain.ErrInvalidConfig)
	}
	runnerAbs, cleanupRunner, err := m.prepareRunner()
	if err != nil {
		return runnerResponse{}, err
	}
	defer cleanupRunner()

	reqBytes, err := json.Marshal(payload)
	if err != nil {
		return runnerResponse{}, err
	}
	timeout := m.cfg.CommandTimeout
	if timeout <= 0 {
		timeout = 20 * time.Minute
		if payload["action"] == "deploy" {
			timeout = modalDeployTimeout
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, m.cfg.PythonBin, runnerAbs)
	cmd.Stdin = bytes.NewReader(reqBytes)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	var resp runnerResponse
	outStr := strings.TrimSpace(stdout.String())
	decodeErr := json.Unmarshal([]byte(outStr), &resp)
	if resp.InferenceBearer != "" {
		secrets = append(secrets, resp.InferenceBearer)
	}
	resp.Logs = scrubLog(resp.Logs, secrets...)
	resp.Error = scrubLog(resp.Error, secrets...)

	if runCtx.Err() != nil && mutating {
		return resp, fmt.Errorf("%w: modal runner timed out: %v", ErrUncertainOutcome, runCtx.Err())
	}
	if decodeErr != nil {
		err := fmt.Errorf("invalid runner response: %w (process error: %v)", decodeErr, runErr)
		if mutating {
			return runnerResponse{}, errors.Join(ErrUncertainOutcome, err)
		}
		return runnerResponse{}, err
	}
	if mutating && resp.Uncertain {
		return resp, fmt.Errorf("%w: %s", ErrUncertainOutcome, resp.Error)
	}
	if runErr != nil {
		if resp.Error != "" {
			return resp, errors.New(resp.Error)
		}
		if mutating {
			return resp, fmt.Errorf("%w: modal runner exited without structured status: %s", ErrUncertainOutcome, scrubLog(stderr.String(), secrets...))
		}
		return resp, fmt.Errorf("modal runner failed: %s", scrubLog(stderr.String(), secrets...))
	}
	if !resp.OK {
		if resp.Error != "" {
			return resp, errors.New(resp.Error)
		}
		return resp, errors.New("modal runner returned ok=false")
	}
	return resp, nil
}

func parseModalCreds(raw string) (modalCredPayload, error) {
	var c modalCredPayload
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &c); err != nil {
		return c, fmt.Errorf("%w: invalid modal connection credentials JSON", domain.ErrInvalidConfig)
	}
	c.TokenID = strings.TrimSpace(c.TokenID)
	c.TokenSecret = strings.TrimSpace(c.TokenSecret)
	c.HFToken = strings.TrimSpace(c.HFToken)
	if c.TokenID == "" || c.TokenSecret == "" {
		return c, fmt.Errorf("%w: modal token_id and token_secret are required", domain.ErrInvalidConfig)
	}
	return c, nil
}

func (m *ModalDriver) DeploymentTimeout() time.Duration {
	return max(m.cfg.CommandTimeout, modalDeployTimeout)
}
