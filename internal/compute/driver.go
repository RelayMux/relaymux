package compute

import (
	"context"
	"errors"
	"sync"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

// ErrUncertainOutcome indicates a remote mutation timed out or crashed without confirmation.
// Callers must reconcile remote state before deciding whether a retry is safe.
var ErrUncertainOutcome = errors.New("remote compute operation outcome is unconfirmed")

type RemoteState string

const (
	RemoteStateUnknown  RemoteState = "unknown"
	RemoteStateRunning  RemoteState = "running"
	RemoteStateStopped  RemoteState = "stopped"
	RemoteStateNotFound RemoteState = "not_found"
)

// DriverContext carries decrypted operator-only credentials and egress configuration for a single call.
type DriverContext struct {
	JobID        string
	RecoverJobID string
	restore      bool
	Build        *domain.WorkloadBuild
	Lease        *domain.ResourceLease
	Pool         *egress.Pool
	workerKey    []byte
	Connection   domain.ComputeConnection
	ProxyRecord  *domain.EgressProxy
	ProxyURL     string
	Secrets      []string
}

// VerifyResult captures a platform connection credential and egress probe outcome.
type VerifyResult struct {
	Summary  string         `json:"summary"`
	Details  map[string]any `json:"details,omitempty"`
	Logs     string         `json:"logs,omitempty"`
	EgressIP string         `json:"egress_ip,omitempty"`
}

// DeploySpec describes an immutable trusted artifact deployment request.
type DeploySpec struct {
	JobID      string
	Deployment domain.ComputeDeployment
	Artifact   domain.ComputeArtifact
	Build      *domain.WorkloadBuild
	Lease      *domain.ResourceLease
}

// DeployResult captures a confirmed remote deployment endpoint and inference credential.
type DeployResult struct {
	RemoteAppID     string `json:"remote_app_id"`
	BaseURL         string `json:"base_url"`
	InferenceSecret string `json:"-"`
	Logs            string `json:"logs,omitempty"`
}

// ObserveResult captures actual remote platform state during reconciliation.
type ObserveResult struct {
	State           RemoteState `json:"state"`
	RemoteAppID     string      `json:"remote_app_id,omitempty"`
	BaseURL         string      `json:"base_url,omitempty"`
	InferenceSecret string      `json:"-"`
	Logs            string      `json:"logs,omitempty"`
}

// StopResult captures the outcome of stopping a remote target.
type StopResult struct {
	Stopped bool   `json:"stopped"`
	Logs    string `json:"logs,omitempty"`
}

// Driver defines the provider-neutral GPU compute deployment contract.
// Unsupported actions must return domain.ErrUnsupportedAction.
type Driver interface {
	Type() domain.ComputeDriverType
	Capabilities() domain.ComputeCapabilities
	VerifyConnection(ctx context.Context, dctx DriverContext) (VerifyResult, error)
	Deploy(ctx context.Context, dctx DriverContext, spec DeploySpec) (DeployResult, error)
	Observe(ctx context.Context, dctx DriverContext, dep domain.ComputeDeployment) (ObserveResult, error)
	Stop(ctx context.Context, dctx DriverContext, dep domain.ComputeDeployment) (StopResult, error)
}

// DriverRegistry holds registered platform drivers keyed by driver type.
type DriverRegistry struct {
	mu      sync.RWMutex
	drivers map[domain.ComputeDriverType]Driver
}

func NewDriverRegistry(drivers ...Driver) *DriverRegistry {
	reg := &DriverRegistry{drivers: make(map[domain.ComputeDriverType]Driver, len(drivers))}
	for _, d := range drivers {
		if d != nil {
			reg.drivers[d.Type()] = d
		}
	}
	return reg
}

func (r *DriverRegistry) Register(d Driver) {
	if d == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.drivers[d.Type()] = d
}

func (r *DriverRegistry) Get(t domain.ComputeDriverType) (Driver, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.drivers[t]
	return d, ok
}

func (r *DriverRegistry) Capabilities() []domain.ComputeCapabilities {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.ComputeCapabilities, 0, len(r.drivers))
	for _, d := range r.drivers {
		out = append(out, d.Capabilities())
	}
	return out
}

func scrubLog(raw string, secrets ...string) string {
	return egress.ScrubCredentials(raw, secrets...)
}
