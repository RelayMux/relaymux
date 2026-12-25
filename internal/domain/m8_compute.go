package domain

import "time"

type ComputeDriverType string

const (
	ComputeDriverModal ComputeDriverType = "modal"
	ComputeDriverFake  ComputeDriverType = "fake"
)

type ComputeDeploymentState string

const (
	ComputeStateDraft     ComputeDeploymentState = "draft"
	ComputeStateDeploying ComputeDeploymentState = "deploying"
	ComputeStateDeployed  ComputeDeploymentState = "deployed"
	ComputeStateHealthy   ComputeDeploymentState = "healthy"
	ComputeStatePublished ComputeDeploymentState = "published"
	ComputeStateDraining  ComputeDeploymentState = "draining"
	ComputeStateStopped   ComputeDeploymentState = "stopped"
	ComputeStateFailed    ComputeDeploymentState = "failed"
)

type ComputeJobAction string

const (
	ComputeActionVerifyConnection ComputeJobAction = "verify_connection"
	ComputeActionDeploy           ComputeJobAction = "deploy"
	ComputeActionReconcile        ComputeJobAction = "reconcile"
	ComputeActionHealthCheck      ComputeJobAction = "health_check"
	ComputeActionDrain            ComputeJobAction = "drain"
	ComputeActionStop             ComputeJobAction = "stop"
)

type ComputeJobStatus string

const (
	ComputeJobQueued         ComputeJobStatus = "queued"
	ComputeJobRunning        ComputeJobStatus = "running"
	ComputeJobNeedsReconcile ComputeJobStatus = "needs_reconcile"
	ComputeJobSucceeded      ComputeJobStatus = "succeeded"
	ComputeJobFailed         ComputeJobStatus = "failed"
)

func (s ComputeJobStatus) IsTerminal() bool {
	return s == ComputeJobSucceeded || s == ComputeJobFailed
}

// ComputeCapabilities reports what operations a platform driver supports.
type ComputeCapabilities struct {
	Driver                ComputeDriverType `json:"driver"`
	VerifyConnection      bool              `json:"verify_connection"`
	Deploy                bool              `json:"deploy"`
	Observe               bool              `json:"observe"`
	HealthCheck           bool              `json:"health_check"`
	Stop                  bool              `json:"stop"`
	SupportsRollingUpdate bool              `json:"supports_rolling_update"`
	RequiresRunner        bool              `json:"requires_runner"`
	RunnerAvailable       bool              `json:"runner_available"`
}

// ComputeConnection stores an operator-only GPU platform connection.
// Credentials are encrypted at rest and never serialized to JSON.
type ComputeConnection struct {
	WorkspaceID     string            `json:"workspace_id,omitempty"`
	EnvironmentName string            `json:"environment_name,omitempty"`
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Driver          ComputeDriverType `json:"driver"`
	CredentialJSON  string            `json:"-"`
	HasCredentials  bool              `json:"has_credentials"`
	EgressMode      EgressMode        `json:"egress_mode"`
	ProxyID         *string           `json:"proxy_id"`
	MetadataJSON    string            `json:"metadata_json"`
	Status          string            `json:"status"`
	LastVerifiedAt  *time.Time        `json:"last_verified_at"`
	LastError       string            `json:"last_error"`
	Enabled         bool              `json:"enabled"`
	NamespacePrefix string            `json:"namespace_prefix"`
	LastEgressIP    string            `json:"last_egress_ip"`
	CreatedAt       time.Time         `json:"created_at"`
	UpdatedAt       time.Time         `json:"updated_at"`
}

// ComputeArtifact describes a versioned, trusted deployment template/artifact.
type ComputeArtifact struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Version          string            `json:"version"`
	Driver           ComputeDriverType `json:"driver"`
	Modality         Modality          `json:"modality"`
	ProtocolPluginID string            `json:"protocol_plugin_id"`
	RuntimeSpecJSON  string            `json:"runtime_spec_json"`
	ArtifactSHA256   string            `json:"artifact_sha256"`
	Enabled          bool              `json:"enabled"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

type ScaledownSyncStatus string

const (
	ScaledownInherited ScaledownSyncStatus = "inherited"
	ScaledownPending   ScaledownSyncStatus = "pending"
	ScaledownSynced    ScaledownSyncStatus = "synced"
	ScaledownMismatch  ScaledownSyncStatus = "mismatch"
	ScaledownFailed    ScaledownSyncStatus = "failed"
)

func ValidScaledownWindow(seconds int) bool { return seconds >= 2 && seconds <= 3600 }

// ComputeDeployment represents a managed model deployment with stable identity and revisioning.
type ComputeDeployment struct {
	PreviousDeploymentID    string                 `json:"-"`
	ScaledownWindowOverride *int                   `json:"scaledown_window_override"`
	ScaledownWindowObserved *int                   `json:"scaledown_window_observed"`
	ScaledownSyncStatus     ScaledownSyncStatus    `json:"scaledown_sync_status"`
	ScaledownSyncError      string                 `json:"scaledown_sync_error"`
	ScaledownSyncedAt       *time.Time             `json:"scaledown_synced_at"`
	Series                  string                 `json:"series,omitempty"`
	LeaseID                 string                 `json:"lease_id,omitempty"`
	ID                      string                 `json:"id"`
	Slug                    string                 `json:"slug"`
	ConnectionID            string                 `json:"connection_id"`
	ArtifactID              string                 `json:"artifact_id"`
	Driver                  ComputeDriverType      `json:"driver"`
	Revision                int                    `json:"revision"`
	AppName                 string                 `json:"app_name"`
	RemoteAppID             string                 `json:"remote_app_id"`
	BaseURL                 string                 `json:"base_url"`
	InferenceSecret         string                 `json:"-"`
	HasInferenceSecret      bool                   `json:"has_inference_secret"`
	LifecycleState          ComputeDeploymentState `json:"lifecycle_state"`
	DrainDeadlineAt         *time.Time             `json:"drain_deadline_at"`
	HealthStatus            string                 `json:"health_status"`
	LastHealthAt            *time.Time             `json:"last_health_at"`
	PublishedProviderID     *string                `json:"published_provider_id"`
	PublishedModelID        *string                `json:"published_model_id"`
	PublishedRouteID        *string                `json:"published_route_id"`
	LastError               string                 `json:"last_error"`
	// ResourceNamespace snapshots the connection namespace at creation; empty means legacy remote names.
	ResourceNamespace string    `json:"resource_namespace"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ComputeRevision captures an immutable revision record so draining tasks retain provider/route bindings.
type ComputeRevision struct {
	ID           string     `json:"id"`
	DeploymentID string     `json:"deployment_id"`
	Revision     int        `json:"revision"`
	ArtifactID   string     `json:"artifact_id"`
	AppName      string     `json:"app_name"`
	RemoteAppID  string     `json:"remote_app_id"`
	BaseURL      string     `json:"base_url"`
	ProviderID   *string    `json:"provider_id"`
	RouteID      *string    `json:"route_id"`
	State        string     `json:"state"`
	CreatedAt    time.Time  `json:"created_at"`
	StoppedAt    *time.Time `json:"stopped_at"`
}

// ComputeJob tracks an idempotent control-plane lifecycle operation isolated from customer async_tasks.
type ComputeJob struct {
	ID             string           `json:"id"`
	DeploymentID   *string          `json:"deployment_id"`
	ConnectionID   string           `json:"connection_id"`
	Revision       int              `json:"revision"`
	Action         ComputeJobAction `json:"action"`
	IdempotencyKey string           `json:"idempotency_key"`
	Status         ComputeJobStatus `json:"status"`
	Attempts       int              `json:"attempts"`
	RemoteRef      string           `json:"remote_ref"`
	SanitizedLog   string           `json:"sanitized_log"`
	ResultJSON     string           `json:"result_json"`
	ErrorMessage   string           `json:"error_message"`
	LeaseUntil     *time.Time       `json:"lease_until"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	CompletedAt    *time.Time       `json:"completed_at"`
}

// RouteDrainSnapshot reports the transactional fence outcome when initiating a route drain.
type RouteDrainSnapshot struct {
	RouteID        string
	ActiveTasks    int
	MaxTaskTimeout *time.Time
}
