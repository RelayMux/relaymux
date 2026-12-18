package compute

import (
	"context"
	"fmt"
	"sync"

	"github.com/RelayMux/relaymux/internal/domain"
)

// FakeRemoteApp tracks simulated remote cloud state inside FakeDriver.
type FakeRemoteApp struct {
	RemoteAppID     string
	BaseURL         string
	InferenceSecret string
	State           RemoteState
}

// FakeDriver is a deterministic CPU-only platform driver for contract, reconciliation, and drain tests.
type FakeDriver struct {
	mu               sync.Mutex
	caps             domain.ComputeCapabilities
	apps             map[string]*FakeRemoteApp
	VerifyCalls      int
	DeployCalls      int
	ObserveCalls     int
	StopCalls        int
	DefaultBaseURL   string
	DefaultSecret    string
	VerifyErr        error
	DeployErr        error
	DeployUncertain  bool
	DeployCreateOnly bool // Simulates remote creation succeeded before crash/timeout returned ErrUncertainOutcome.
	ObserveErr       error
	StopErr          error
	StopUnsupported  bool
	OnStop           func(dep domain.ComputeDeployment)
}

func NewFakeDriver(defaultBaseURL, defaultSecret string) *FakeDriver {
	if defaultSecret == "" {
		defaultSecret = "wk-fake.ws-secret"
	}
	return &FakeDriver{
		caps: domain.ComputeCapabilities{
			Driver:                domain.ComputeDriverFake,
			VerifyConnection:      true,
			Deploy:                true,
			Observe:               true,
			HealthCheck:           true,
			Stop:                  true,
			SupportsRollingUpdate: false,
			RequiresRunner:        false,
			RunnerAvailable:       true,
		},
		apps:           make(map[string]*FakeRemoteApp),
		DefaultBaseURL: defaultBaseURL,
		DefaultSecret:  defaultSecret,
	}
}

func (f *FakeDriver) Type() domain.ComputeDriverType { return domain.ComputeDriverFake }

func (f *FakeDriver) Capabilities() domain.ComputeCapabilities {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.caps
	if f.StopUnsupported {
		c.Stop = false
	}
	return c
}

func (f *FakeDriver) VerifyConnection(_ context.Context, dctx DriverContext) (VerifyResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.VerifyCalls++
	if f.VerifyErr != nil {
		return VerifyResult{Logs: fmt.Sprintf("verify failed with token %s", dctx.Connection.CredentialJSON)}, f.VerifyErr
	}
	return VerifyResult{
		Summary:  "fake connection verified",
		EgressIP: "198.51.100.10",
		Logs:     fmt.Sprintf("verified connection %s with secret %s", dctx.Connection.Name, dctx.Connection.CredentialJSON),
	}, nil
}

func (f *FakeDriver) Deploy(_ context.Context, dctx DriverContext, spec DeploySpec) (DeployResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DeployCalls++
	remoteID := "fake-app-" + spec.Deployment.AppName
	baseURL := f.DefaultBaseURL
	if baseURL == "" {
		baseURL = "https://" + spec.Deployment.AppName + ".fake.test"
	}

	if f.DeployUncertain {
		if f.DeployCreateOnly {
			f.apps[spec.Deployment.AppName] = &FakeRemoteApp{
				RemoteAppID:     remoteID,
				BaseURL:         baseURL,
				InferenceSecret: f.DefaultSecret,
				State:           RemoteStateRunning,
			}
		}
		return DeployResult{
			RemoteAppID: remoteID,
			Logs:        fmt.Sprintf("deploy timed out holding cred %s", dctx.Connection.CredentialJSON),
		}, fmt.Errorf("%w: simulated network timeout during deploy", ErrUncertainOutcome)
	}
	if f.DeployErr != nil {
		return DeployResult{Logs: "deploy failed"}, f.DeployErr
	}
	f.apps[spec.Deployment.AppName] = &FakeRemoteApp{
		RemoteAppID:     remoteID,
		BaseURL:         baseURL,
		InferenceSecret: f.DefaultSecret,
		State:           RemoteStateRunning,
	}
	return DeployResult{
		RemoteAppID:     remoteID,
		BaseURL:         baseURL,
		InferenceSecret: f.DefaultSecret,
		Logs:            fmt.Sprintf("deployed %s using secret %s and bearer %s", remoteID, dctx.Connection.CredentialJSON, f.DefaultSecret),
	}, nil
}

func (f *FakeDriver) Observe(_ context.Context, _ DriverContext, dep domain.ComputeDeployment) (ObserveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ObserveCalls++
	if f.ObserveErr != nil {
		return ObserveResult{State: RemoteStateUnknown}, f.ObserveErr
	}
	app, ok := f.apps[dep.AppName]
	if !ok {
		return ObserveResult{State: RemoteStateNotFound, Logs: "remote app not found"}, nil
	}
	return ObserveResult{
		State:           app.State,
		RemoteAppID:     app.RemoteAppID,
		BaseURL:         app.BaseURL,
		InferenceSecret: app.InferenceSecret,
		Logs:            fmt.Sprintf("observed %s state=%s", app.RemoteAppID, app.State),
	}, nil
}

func (f *FakeDriver) Stop(_ context.Context, _ DriverContext, dep domain.ComputeDeployment) (StopResult, error) {
	f.mu.Lock()
	f.StopCalls++
	unsupported := f.StopUnsupported
	stopErr := f.StopErr
	onStop := f.OnStop
	app := f.apps[dep.AppName]
	if !unsupported && stopErr == nil && app != nil {
		app.State = RemoteStateStopped
	}
	f.mu.Unlock()

	if onStop != nil {
		onStop(dep)
	}
	if unsupported {
		return StopResult{}, fmt.Errorf("%w: stop is not supported by this fake driver profile", domain.ErrUnsupportedAction)
	}
	if stopErr != nil {
		return StopResult{Logs: "stop error"}, stopErr
	}
	return StopResult{Stopped: true, Logs: "stopped " + dep.AppName}, nil
}
